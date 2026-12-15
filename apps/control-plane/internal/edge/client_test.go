package edge

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestProducts(t *testing.T) {
	for _, tc := range []struct{ product, version, read, write, field string }{
		{"cdn", "2018-05-10", "DescribeDomainCertificateInfo", "SetCdnDomainSSLCertificate", "ServerCertificateStatus"},
		{"dcdn", "2018-01-15", "DescribeDcdnDomainCertificateInfo", "SetDcdnDomainSSLCertificate", "SSLProtocol"},
	} {
		t.Run(tc.product, func(t *testing.T) {
			var body string
			tr := roundTrip(func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				get := r.Form.Get
				if r.Method != "POST" || r.URL.Host != tc.product+".aliyuncs.com" || get("Version") != tc.version || get("DomainName") != "cdn.example.org" {
					t.Fatal("unexpected target")
				}
				switch get("Action") {
				case tc.read:
				case tc.write:
					if get("CertId") != "900" || get("SSLProtocol") != "on" || get("CertType") != "cas" || get("CertRegion") != "cn-hangzhou" || r.Form.Has("SSLPri") || r.Form.Has("SSLPub") {
						t.Fatal("expected CAS reference only")
					}
				default:
					t.Fatal("unexpected operation")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			client := New(&http.Client{Transport: tr})
			keys := aliyunrpc.Credentials{AccessKeyID: "test", AccessKeySecret: "test"}
			target := Target{Product: tc.product, Host: "cdn.example.org"}
			read := func() (Binding, error) { return client.Read(context.Background(), keys, target) }
			body = fmt.Sprintf(`{"CertInfos":{"CertInfo":[{"DomainName":"cdn.example.org","%s":"on","CertId":800,"CertType":"cas","Status":"success"}]}}`, tc.field)
			got, err := read()
			if err != nil || got.ID != "800" || !got.Ready() {
				t.Fatalf("%+v %v", got, err)
			}
			valid := body
			for _, bad := range []string{"{}", strings.Replace(valid, "cdn.example.org", "wrong.example.org", 1), strings.Replace(valid, "on", "off", 1), strings.Replace(valid, "800", "null", 1)} {
				body = bad
				if _, err := read(); err == nil {
					t.Fatal("accepted uncertain binding")
				}
			}
			body = `{"RequestId":"test"}`
			if ref, err := client.Set(t.Context(), keys, target, got, "900"); err != nil || ref != "test" {
				t.Fatal("update failed")
			}
		})
	}
}
