package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
	"github.com/regenbio/certflow/apps/control-plane/internal/cas"
	"github.com/regenbio/certflow/apps/control-plane/internal/deployment"
	"github.com/regenbio/certflow/apps/control-plane/internal/edge"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func (s *Server) listEdges(w http.ResponseWriter, r *http.Request) {
	plans, certs, err := s.store.EdgePlans(r.Context())
	if err != nil {
		writeError(w, 500, "edge_unavailable", "Could not load edge plans.")
		return
	}
	writeJSON(w, 200, map[string]any{"plans": plans, "certificates": certs})
}

func (s *Server) edgeAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action, ID, Certificate, Credential, Product, Host string
		Follow                                             bool
	}
	if !decodeBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var plan store.EdgePlan
	var err error
	if in.Action == "preview" {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in.Host)), ".")
		if !looksLikeUUID(in.Certificate) || !looksLikeUUID(in.Credential) || !validSiteHostname(host) || (in.Product != "cdn" && in.Product != "dcdn") {
			writeError(w, 422, "edge_input", "Choose an issued certificate, an Aliyun account and a concrete acceleration domain.")
			return
		}
		plan = store.EdgePlan{Owner: actor(r).ID, Certificate: in.Certificate, Credential: in.Credential, Product: in.Product, Host: host, Follow: in.Follow}
		err = s.edgePreview(ctx, &plan)
		if err == nil {
			plan, err = s.store.PreviewEdge(ctx, plan)
		}
	} else if looksLikeUUID(in.ID) {
		plan, err = s.store.EdgePlan(ctx, in.ID)
		if err == nil {
			switch in.Action {
			case "confirm":
				if plan.State != "preview" && plan.State != "cancelled" {
					writeJSON(w, 200, plan)
					return
				}
				if plan.State == "cancelled" {
					err = store.ErrRecheck
				} else {
					err = s.edgePreview(ctx, &plan)
				}
			case "cancel", "check":
			default:
				err = store.ErrRecheck
			}
			if err == nil {
				err = s.store.ChangeEdge(ctx, plan.ID, in.Action)
			}
			if err == nil {
				plan, err = s.store.EdgePlan(ctx, plan.ID)
			}
		}
	} else {
		err = store.ErrRecheck
	}
	switch {
	case err == nil:
		writeJSON(w, 200, plan)
	case errors.Is(err, edge.ErrBinding):
		writeError(w, 422, "edge_read", "Check read permissions, the active HTTPS certificate and the CAS region.")
	case errors.Is(err, store.ErrSiteUnavailable):
		writeError(w, 422, "edge_coverage", "The current certificate must cover the acceleration domain.")
	case errors.Is(err, store.ErrConfigurationUnavailable):
		writeError(w, 422, "edge_account", "Check the cloud credential and STS access.")
	default:
		writeError(w, 409, "edge_conflict", "The plan is busy, expired, changed or reserved. Refresh and review the binding.")
	}
}

func (s *Server) edgePreview(ctx context.Context, p *store.EdgePlan) error {
	keys, revision, account, err := s.cloudRead(ctx, p.Owner, p.Credential)
	if err != nil {
		return err
	}
	if p.ID != "" && (p.Account != account || p.CredentialVersion != revision) {
		return store.ErrRecheck
	}
	p.Account, p.CredentialVersion = account, revision
	material, err := s.edgeLeaf(ctx, *p)
	if err != nil {
		return err
	}
	p.Version = material.Version
	live, err := edge.New(nil).Read(ctx, keys, p.Product, p.Host)
	if err != nil || !live.Ready() {
		return edge.ErrBinding
	}
	if p.ID != "" && !live.Same(p.Baseline) {
		return store.ErrRecheck
	}
	p.Baseline = live
	return nil
}

func (s *Server) edgeLeaf(ctx context.Context, p store.EdgePlan) (store.EdgeMaterial, error) {
	m, err := s.store.EdgeMaterial(ctx, p)
	if err != nil || (p.Version != "" && m.Version != p.Version) {
		return m, store.ErrRecheck
	}
	if !store.CoversSite(m.Domains, p.Host) {
		return m, store.ErrSiteUnavailable
	}
	m.Leaf, err = s.box.Open("certificate_version", m.Version, m.Leaf)
	block, _ := pem.Decode(m.Leaf)
	if err != nil || block == nil {
		return m, store.ErrSiteUnavailable
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || leaf.VerifyHostname(p.Host) != nil || !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(block.Bytes)), m.Fingerprint) {
		return m, store.ErrSiteUnavailable
	}
	return m, nil
}

func (s *Server) edgeAsset(ctx context.Context, p store.EdgePlan, keys aliyunrpc.Credentials) (string, error) {
	var asset string
	err := s.store.WithCertificateCloudAssetLock(ctx, p.Version, p.Credential, func(ctx context.Context) error {
		m, err := s.edgeLeaf(ctx, p)
		if err != nil {
			return err
		}
		client := cas.New()
		if m.Remote != "" {
			exists, err := client.UserCertificateExists(ctx, keys, m.Remote)
			if err != nil {
				return err
			}
			if exists {
				asset = m.Remote
				return nil
			}
		}
		key, err := s.box.Open("certificate_version", p.Version, m.Key)
		if err != nil {
			return err
		}
		chain, err := s.box.Open("certificate_version", p.Version, m.Chain)
		if err != nil {
			return err
		}
		asset, err = client.UploadUserCertificate(ctx, keys, "certflow-edge-"+p.Version, string(m.Leaf)+string(chain), string(key))
		if err != nil || asset == "" {
			return store.ErrConfigurationUnavailable
		}
		return s.store.MarkCertificateCloudAsset(ctx, p.Certificate, p.Version, p.Credential, asset)
	})
	return asset, err
}

type edgeSample func(context.Context, string, string) store.Layer

func (s *Server) processEdge(ctx context.Context, p *store.EdgePlan, sample edgeSample) {
	keys, revision, account, err := s.cloudRead(ctx, p.Owner, p.Credential)
	if err != nil || p.Account != account || p.CredentialVersion != revision {
		p.State, p.Reason = "review", "account"
		return
	}
	if _, err = s.edgeLeaf(ctx, *p); err != nil {
		p.State, p.Reason = "review", "certificate"
		return
	}
	client := edge.New(nil)
	read := func() (edge.Binding, error) {
		live, err := client.Read(ctx, keys, p.Product, p.Host)
		if err == nil {
			p.Observed = &live
		}
		return live, err
	}
	if p.State == "queued" {
		live, err := read()
		if err != nil {
			p.State, p.Reason = "review", "read"
			return
		}
		if !live.Same(p.Baseline) || !live.Ready() {
			p.State, p.Reason = "review", "changed"
			return
		}
		asset, err := s.edgeAsset(ctx, *p, keys)
		if err != nil {
			p.State, p.Reason = "review", "asset"
			return
		}
		// The CAS operation may have taken time. Re-read before the mutation.
		live, err = read()
		if err != nil || !live.Same(p.Baseline) || !live.Ready() {
			p.State, p.Reason = "review", "changed"
			return
		}
		if err = s.store.BeginEdgeSwitch(ctx, *p, asset); err != nil {
			p.State, p.Reason = "review", "certificate"
			return
		}
		p.State, p.Desired = "checking", asset
		if live.Kind != "cas" || live.ID != asset {
			p.Request, err = client.Set(ctx, keys, p.Product, p.Host, asset)
			if err != nil {
				p.Reason = "uncertain"
			}
		}
	}
	// This path is also used after a crash or a lost response. Never replay Set.
	live, err := read()
	if err != nil {
		p.Reason = "read"
		return
	}
	if live.ID != p.Desired || live.Kind != "cas" {
		if !live.Same(p.Baseline) {
			p.State, p.Reason = "review", "changed"
		}
		return
	}
	if !live.Ready() {
		if live.Status != "checking" && live.Status != "applying" {
			p.State, p.Reason = "review", "provider"
		}
		return
	}
	p.State, p.Reason = "active", ""
	deadline, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	evidence := sample(deadline, p.Host, p.Fingerprint)
	p.Sample = &evidence
}

func (s *Server) RunEdges(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.store.ScheduleEdges(ctx); err != nil {
			logger.Warn("schedule edge plans", "error", err)
		}
		for range 12 {
			p, err := s.store.ClaimEdge(ctx)
			if err != nil {
				if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
					logger.Warn("claim edge plan", "error", err)
				}
				break
			}
			work, cancel := context.WithTimeout(ctx, 95*time.Second)
			s.processEdge(work, &p, deployment.EdgeSample)
			cancel()
			if err = s.store.FinishEdge(ctx, p); err != nil {
				logger.Warn("record edge plan", "plan", p.ID, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
