// Package cas uploads user certificates to Aliyun Certificate Management Service.
package cas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

const endpoint = "https://cas.aliyuncs.com/"
const apiVersion = "2020-04-07"

type Client struct{ rpc *aliyunrpc.Client }
type Credentials = aliyunrpc.Credentials

func New() *Client { return &Client{rpc: aliyunrpc.New(nil)} }

func (c *Client) UploadUserCertificate(ctx context.Context, credentials Credentials, name string, certificatePEM, privateKeyPEM string) (string, error) {
	var response struct {
		CertID json.RawMessage `json:"CertId"`
	}
	err := c.rpc.Call(ctx, endpoint, apiVersion, "UploadUserCertificate", credentials, url.Values{"Name": {name}, "Cert": {certificatePEM}, "Key": {privateKeyPEM}}, &response)
	if err != nil {
		return "", err
	}
	return parseCertificateID(response.CertID)
}

// UserCertificateExists confirms that a CAS certificate ID can still be read.
// Only a missing resource permits a fresh upload. A lookup failure must stop it.
func (c *Client) UserCertificateExists(ctx context.Context, credentials Credentials, certificateID string) (bool, error) {
	certificateID = strings.TrimSpace(certificateID)
	if certificateID == "" {
		return false, nil
	}
	var response struct {
		ID json.RawMessage `json:"Id"`
	}
	// CertFilter suppresses certificate and private key material.
	err := c.rpc.Call(ctx, endpoint, apiVersion, "GetUserCertificateDetail", credentials, url.Values{
		"CertId": {certificateID}, "CertFilter": {"true"},
	}, &response)
	if err == nil {
		if id, parseErr := parseCertificateID(response.ID); parseErr != nil || id != certificateID {
			return false, &aliyunrpc.Error{Code: "invalid_provider_response", Message: "Aliyun certificate lookup did not return the requested ID"}
		}
		return true, nil
	}
	var providerError *aliyunrpc.Error
	if errors.As(err, &providerError) {
		// InvalidAction.NotFound describes the API operation, not the certificate.
		switch strings.ToLower(providerError.Code) {
		case "notfound", "notfound.certificate", "notfound.certid":
			return false, nil
		}
	}
	return false, err
}

func parseCertificateID(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var id string
	if err := json.Unmarshal(raw, &id); err == nil {
		return id, nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return "", fmt.Errorf("invalid Aliyun certificate id")
	}
	return number.String(), nil
}

// Metadata requests no key material. A partial response is useful for display
// but never sufficient proof that an existing binding may be replaced.
type Metadata struct {
	ID          json.RawMessage `json:"Id"`
	Sans        string          `json:"Sans"`
	EndDate     string          `json:"EndDate"`
	Fingerprint string          `json:"Fingerprint"`
	SHA256      string          `json:"Sha256Fingerprint"`
}

func (c *Client) Metadata(ctx context.Context, credentials Credentials, certificateID string) (Metadata, error) {
	var result Metadata
	err := c.rpc.Call(ctx, endpoint, apiVersion, "GetUserCertificateDetail", credentials, url.Values{"CertId": {certificateID}, "CertFilter": {"true"}}, &result)
	if err != nil {
		return Metadata{}, err
	}
	got, err := parseCertificateID(result.ID)
	if err != nil || got != certificateID {
		return Metadata{}, errors.New("certificate metadata unavailable")
	}
	return result, nil
}
