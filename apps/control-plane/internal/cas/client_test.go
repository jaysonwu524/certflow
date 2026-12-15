package cas

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUserCertificateExists(t *testing.T) {
	for _, test := range []struct {
		name      string
		status    int
		body      string
		exists    bool
		errorCode string
	}{
		{"found", 200, `{"Id":123}`, true, ""},
		{"string ID", 200, `{"Id":"123"}`, true, ""},
		{"deleted", 400, `{"Code":"NotFound"}`, false, ""},
		{"invalid operation", 400, `{"Code":"InvalidAction.NotFound"}`, false, "invalidaction.notfound"},
		{"other resource", 404, `{"Code":"NotFound.ResourceGroup"}`, false, "notfound.resourcegroup"},
		{"denied", 403, `{"Code":"Forbidden"}`, false, "forbidden"},
		{"empty", 200, `{}`, false, "invalid_provider_response"},
		{"mismatch", 200, `{"Id":456}`, false, "invalid_provider_response"},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := transportFunc(func(req *http.Request) (*http.Response, error) {
				defer func() { _ = req.Body.Close() }()
				if err := req.ParseForm(); err != nil {
					return nil, err
				}
				if req.Form.Get("Action") != "GetUserCertificateDetail" || req.Form.Get("CertId") != "123" || req.Form.Get("CertFilter") != "true" {
					t.Error("expected metadata lookup for certificate 123")
				}
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			client := &Client{rpc: aliyunrpc.New(&http.Client{Transport: transport})}
			exists, err := client.UserCertificateExists(t.Context(), Credentials{AccessKeyID: "test", AccessKeySecret: "test"}, "123")
			var provider *aliyunrpc.Error
			if exists != test.exists || (test.errorCode == "" && err != nil) ||
				(test.errorCode != "" && (!errors.As(err, &provider) || provider.Code != test.errorCode)) {
				t.Fatalf("exists=%v, err=%#v", exists, err)
			}
		})
	}
}

func TestUploadUserCertificateIDSupportsStringAndNumber(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want string
	}{
		{name: "string", body: `"cert-123"`, want: "cert-123"},
		{name: "number", body: `12345`, want: "12345"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var raw json.RawMessage = []byte(test.body)
			got, err := parseCertificateID(raw)
			if err != nil {
				t.Fatalf("decode certificate id: %v", err)
			}
			if got != test.want {
				t.Fatalf("certificate id = %q, want %q", got, test.want)
			}
		})
	}
}
