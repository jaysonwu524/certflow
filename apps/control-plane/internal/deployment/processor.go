// Package deployment applies issued certificates to configured targets.
package deployment

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/alb"
	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
	"github.com/regenbio/certflow/apps/control-plane/internal/cloudprovider"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/job"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

type Processor struct {
	store *store.Store
	box   *cryptobox.Box
}

func New(s *store.Store, box *cryptobox.Box) *Processor { return &Processor{store: s, box: box} }

func (p *Processor) Handle(ctx context.Context, claimed store.ClaimedJob, reporter *job.Reporter) error {
	if claimed.CertificateID == "" || claimed.DeploymentTargetID == "" {
		return job.Permanent("invalid_deployment_job", "deployment job is missing its certificate or target")
	}
	var configuration store.DeploymentConfiguration
	if err := reporter.Step(ctx, "load_deployment_configuration", map[string]string{"certificate_id": claimed.CertificateID, "target_id": claimed.DeploymentTargetID}, func(ctx context.Context) error {
		var err error
		configuration, err = p.store.LoadDeploymentConfiguration(ctx, claimed.AutomationTaskID, claimed.CertificateID, claimed.DeploymentTargetID)
		if errors.Is(err, pgx.ErrNoRows) {
			return job.Permanent("deployment_configuration_missing", "certificate version or deployment target is unavailable")
		}
		if err != nil {
			return job.Retryable("deployment_configuration_load_failed", "could not load deployment configuration", 0)
		}
		return nil
	}); err != nil {
		return err
	}

	if configuration.VersionInvalid {
		return job.Permanent("version_invalid", "certificate expired, revoked or not valid yet")
	}
	if configuration.ListenerConflict {
		return job.Permanent("listener_conflict", "multiple certificates are bound to this listener; unlink the conflicting site before retrying")
	}
	if claimed.CertificateVersionID != "" && configuration.CertificateVersionID != claimed.CertificateVersionID {
		return job.Permanent("version_superseded", "a newer certificate version is already current")
	}

	providerName := configuration.CloudCredential.Provider
	if providerName == "" {
		providerName = "aliyun"
	}

	// Get provider instance
	provider, err := cloudprovider.Get(providerName)
	if err != nil {
		return job.Permanent("unsupported_provider", fmt.Sprintf("provider %s not supported", providerName))
	}
	uploader, supportsUpload := provider.(cloudprovider.CertificateUploadProvider)
	loadBalancer, supportsLoadBalancer := provider.(cloudprovider.LoadBalancerProvider)
	if !supportsUpload || !supportsLoadBalancer {
		return job.Permanent("provider_capability_missing", "provider does not support certificate upload and load balancer operations")
	}

	var credentials cloudprovider.Credentials
	var certificatePEM, privateKeyPEM, chainPEM []byte
	if err := reporter.Step(ctx, "decrypt_deployment_material", nil, func(ctx context.Context) error {
		if configuration.CloudCredential.Status != "active" {
			return job.Permanent("deployment_credential_inactive", "deployment cloud credential is inactive")
		}
		var err error
		certificatePEM, err = p.box.Open("certificate_version", configuration.CertificateVersionID, configuration.CertificateCiphertext)
		if err != nil {
			return job.Permanent("certificate_material_unavailable", "could not decrypt certificate material")
		}
		privateKeyPEM, err = p.box.Open("certificate_version", configuration.CertificateVersionID, configuration.PrivateKeyCiphertext)
		if err != nil {
			return job.Permanent("certificate_material_unavailable", "could not decrypt certificate private key")
		}
		chainPEM, err = p.box.Open("certificate_version", configuration.CertificateVersionID, configuration.ChainCiphertext)
		if err != nil {
			return job.Permanent("certificate_material_unavailable", "could not decrypt certificate chain")
		}
		payload, err := p.box.Open("cloud_credential_version", configuration.CloudCredential.VersionID, configuration.CloudCredential.CredentialsCiphertext)
		if err != nil {
			return job.Permanent("deployment_credential_unavailable", "could not decrypt deployment cloud credential")
		}

		// Unmarshal credentials based on provider
		credentials, err = cloudprovider.UnmarshalCredentials(providerName, payload)
		if err != nil {
			return job.Permanent("invalid_deployment_credential", fmt.Sprintf("deployment cloud credential is invalid: %v", err))
		}
		if err := provider.VerifyCredentials(ctx, credentials); err != nil {
			return classify(err)
		}

		return nil
	}); err != nil {
		return p.fail(claimed, err)
	}

	var leaf *x509.Certificate
	if configuration.Hostname != "" && configuration.Protocol == "HTTPS" {
		leaf, err = siteLeaf(configuration.Hostname, certificatePEM)
		if err != nil {
			return p.fail(claimed, job.Permanent("site_hostname_uncovered", "certificate does not cover the configured HTTPS hostname"))
		}
	}

	guard, err := p.store.FirstSwitch(ctx, configuration.TargetID)
	if err != nil {
		return job.Retryable("takeover_guard_failed", "Unable to load the original binding", 0)
	}
	if guard.Plan != "" {
		if guard.Blocked {
			return p.fail(claimed, classify(alb.ErrBindingChanged))
		}
		if guard.Version != configuration.CloudCredential.VersionID || leaf == nil {
			return job.Permanent("takeover_changed", "Cloud configuration changed. Review the takeover.")
		}
		for _, name := range guard.Domains {
			if leaf.VerifyHostname(name) != nil {
				return job.Permanent("takeover_coverage", "New certificate does not cover the confirmed domains")
			}
		}
	}
	remoteCertificateID := ""
	if err := reporter.Step(ctx, "upload_certificate", map[string]string{"target": configuration.TargetName}, func(ctx context.Context) error {
		if err := p.store.WithCertificateCloudAssetLock(ctx, configuration.CertificateVersionID, configuration.CloudCredential.ID, func(ctx context.Context) error {
			latest, err := p.store.LoadDeploymentConfiguration(ctx, claimed.AutomationTaskID, claimed.CertificateID, claimed.DeploymentTargetID)
			if errors.Is(err, pgx.ErrNoRows) {
				return job.Permanent("deployment_configuration_missing", "deployment target or certificate version is unavailable")
			}
			if err != nil {
				return job.Retryable("deployment_configuration_load_failed", "could not reload deployment configuration", 0)
			}
			if latest.CertificateVersionID != configuration.CertificateVersionID || latest.CloudCredential.ID != configuration.CloudCredential.ID || latest.CloudCredential.VersionID != configuration.CloudCredential.VersionID || latest.ListenerConflict || latest.VersionInvalid {
				return job.Permanent("version_superseded", "certificate or credential changed before upload")
			}
			if latest.RemoteCertificateID != "" && latest.LastUploadedVersionID == configuration.CertificateVersionID {
				if lookup, ok := provider.(cloudprovider.CertificateLookupProvider); ok {
					exists, lookupErr := lookup.CertificateExists(ctx, credentials, latest.RemoteCertificateID)
					if lookupErr != nil {
						return classify(lookupErr)
					}
					if exists {
						remoteCertificateID = latest.RemoteCertificateID
						return nil
					}
				} else {
					remoteCertificateID = latest.RemoteCertificateID
					return nil
				}
			}

			// CAS names are immutable. Include the certificate version so a
			// renewal creates a replacement resource, while retries for the same
			// version still reuse the persisted remote ID above.
			taskSuffix := "legacy"
			if len(claimed.AutomationTaskID) >= 8 {
				taskSuffix = claimed.AutomationTaskID[:8]
			}
			versionSuffix := configuration.CertificateVersionID
			if len(versionSuffix) > 8 {
				versionSuffix = versionSuffix[:8]
			}
			name := "certflow-" + configuration.CertificateID[:8] + "-" + taskSuffix + "-" + versionSuffix
			remoteCertificateID, err = uploader.UploadCertificate(ctx, credentials, cloudprovider.UploadCertificateRequest{
				Name:           name,
				CertificatePEM: string(certificatePEM),
				PrivateKeyPEM:  string(privateKeyPEM),
				ChainPEM:       string(chainPEM),
			})
			if err != nil {
				return classify(err)
			}
			if remoteCertificateID == "" {
				return job.Permanent("certificate_upload_failed", "Certificate Management did not return a certificate ID")
			}
			if err := p.store.MarkCertificateCloudAsset(ctx, configuration.CertificateID, configuration.CertificateVersionID, configuration.CloudCredential.ID, remoteCertificateID); err != nil {
				return job.Retryable("deployment_asset_state_save_failed", "certificate synchronized but cloud asset state could not be saved", 0)
			}
			return nil
		}); err != nil {
			return err
		}
		if claimed.AutomationTaskID != "" {
			if err := p.store.MarkAutomationRemoteCertificate(ctx, claimed.AutomationTaskID, claimed.DeploymentTargetID, configuration.CertificateVersionID, remoteCertificateID); err != nil {
				return job.Retryable("deployment_state_save_failed", "certificate synchronized but task state could not be saved", 0)
			}
		}
		return nil
	}); err != nil {
		return p.fail(claimed, err)
	}

	verification := ""
	// Keep the observed result ordered with the corresponding listener write.
	err = p.store.WithListenerLock(ctx, configuration.ListenerID, func(ctx context.Context) error {
		if err := reporter.Step(ctx, "update_load_balancer_certificate", map[string]string{"region_id": configuration.RegionID, "listener_id": configuration.ListenerID}, func(ctx context.Context) error {
			latest, err := p.store.LoadDeploymentConfiguration(ctx, claimed.AutomationTaskID, claimed.CertificateID, claimed.DeploymentTargetID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return job.Retryable("deployment_configuration_load_failed", "could not confirm deployment binding", 0)
			}
			if err != nil || latest.VersionInvalid || latest.ListenerConflict || latest.CertificateVersionID != configuration.CertificateVersionID ||
				latest.ListenerID != configuration.ListenerID || latest.Hostname != configuration.Hostname ||
				latest.CloudCredential.VersionID != configuration.CloudCredential.VersionID {
				return job.Permanent("deployment_superseded", "deployment binding or certificate changed")
			}
			if guard.Plan != "" {
				current, err := p.store.FirstSwitch(ctx, configuration.TargetID)
				if err != nil {
					return job.Retryable("takeover_guard_failed", "Unable to confirm the original binding", 0)
				}
				if current.Plan != guard.Plan || current.Blocked {
					return classify(alb.ErrBindingChanged)
				}
			}
			return classify(loadBalancer.UpdateListenerCertificate(ctx, credentials, cloudprovider.UpdateCertificateRequest{
				ExpectedDefault: guard.Expected, RecordDefault: func(observed string) error {
					return p.store.RecordSwitch(ctx, configuration.TargetID, remoteCertificateID, observed)
				},
				RegionID: configuration.RegionID, LoadBalancerID: configuration.LoadBalancerID, ListenerID: configuration.ListenerID, CertificateID: remoteCertificateID,
			}))
		}); err != nil {
			return err
		}
		verification = verifySite(ctx, configuration.Hostname, leaf)
		if err := p.store.MarkDeploymentSucceeded(ctx, configuration, remoteCertificateID, verification); err != nil {
			return job.Retryable("deployment_state_save_failed", "load balancer was updated but deployment state could not be saved", 0)
		}
		return nil
	})
	if err != nil {
		return p.fail(claimed, err)
	}
	if verification != "unconfigured" && verification != "verified" {
		return job.Retryable("site_verification_"+verification, "ALB updated, public HTTPS verification: "+verification, time.Minute)
	}
	return nil
}

func (p *Processor) fail(claimed store.ClaimedJob, err error) error {
	var classified *job.Error
	if errors.As(err, &classified) {
		_ = p.store.MarkDeploymentFailed(context.Background(), claimed.CertificateID, claimed.DeploymentTargetID, classified.Message)
	}
	return err
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, alb.ErrBindingChanged) {
		return job.Permanent("takeover_changed", "Listener certificate changed. Review the binding before deployment.")
	}
	var provider *aliyunrpc.Error
	if errors.As(err, &provider) {
		providerCode := strings.ToLower(provider.Code)
		providerMessage := strings.ToLower(provider.Message)
		if (strings.Contains(providerCode, "name") || strings.Contains(providerMessage, "name") || strings.Contains(providerMessage, "名称")) && (strings.Contains(providerMessage, "duplicate") || strings.Contains(providerMessage, "exist") || strings.Contains(providerMessage, "重复")) {
			return job.Permanent("aliyun_name_duplicate", "Aliyun certificate name already exists")
		}
		switch provider.Code {
		case "api_unavailable", "serviceunavailable", "internalerror", "throttling":
			return job.Retryable("aliyun_"+provider.Code, provider.Message, 0)
		}
		return job.Permanent("aliyun_"+provider.Code, provider.Message)
	}
	if fmt.Sprint(err) == "listener does not support certificates" {
		return job.Permanent("listener_protocol_unsupported", "only HTTPS or QUIC ALB listeners can use certificates")
	}
	return job.Retryable("deployment_operation_failed", "Aliyun deployment operation failed", 0)
}
