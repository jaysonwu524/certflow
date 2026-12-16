package onepanel

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Model the relevant fields of 1Panel v2.6.1 WebsiteRes, WebsiteSSLDTO,
// WebsiteDomain and WebsiteHTTPS. GetWebsiteHTTPS fills the singular
// httpsPort string and can leave the plural httpsPorts array null.
func TestPanelReadContract(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	der := server.Certificate().Raw
	leaf := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	sites := `[{"id":1,"primaryDomain":"alpha.example.test","protocol":"https"},{"id":2,"primaryDomain":"beta.example.test","protocol":"https"}]`
	ssl := fmt.Sprintf(`{"id":7,"primaryDomain":"alpha.example.test","pem":%q,"privateKey":"omitted-marker","autoRenew":true,"websites":%s}`, leaf, sites)
	https := fmt.Sprintf(`{"enable":true,"SSL":%s,"httpConfig":"HTTPToHTTPS","httpsPort":"443","httpsPorts":null,"siteRedirectPort":443,"redirectPortManaged":true,"SSLProtocol":["TLSv1.3","TLSv1.2"],"algorithm":"HIGH","hsts":true,"hstsIncludeSubDomains":true,"http3":false}`, ssl)
	const (
		list    = "POST /api/v2/websites/search"
		certs   = "POST /api/v2/websites/ssl/search"
		first   = "GET /api/v2/websites/domains/1"
		second  = "GET /api/v2/websites/domains/2"
		version = "POST /api/v2/core/settings/search/base"
		config  = "GET /api/v2/websites/1/https"
	)
	responses := map[string]string{
		list:    `{"total":2,"items":` + sites + `}`,
		certs:   `{"total":1,"items":[` + ssl + `]}`,
		first:   `[{"websiteId":1,"domain":"alpha.example.test","port":443,"ssl":true}]`,
		second:  `[{"websiteId":2,"domain":"beta.example.test","port":443,"ssl":true}]`,
		version: `{"systemVersion":"v2.6.1"}`,
		config:  https,
	}
	for _, tc := range []struct {
		name, path, from, to, step string
	}{
		{"shared", "", "", "", ""},
		{"multiple ports", config, `"443"`, `"443,8443"`, "https"},
		{"unmanaged redirect", config, `"redirectPortManaged":true`, `"redirectPortManaged":false`, "https"},
		{"binding changed", config, `"id":7`, `"id":9`, "https"},
		{"unknown version", version, "v2.6.1", "v2.6.2", "version"},
		{"missing domains", second, responses[second], "null", "domains"},
		{"inconsistent binding", certs, "beta.example.test", "other.example.test", "bindings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := map[string]bool{}
			tr := panelTransport(func(r *http.Request) (*http.Response, error) {
				path := r.Method + " " + r.URL.Path
				data, ok := responses[path]
				if !ok || seen[path] || r.Header.Get("CurrentNode") != "local" {
					t.Fatalf("unexpected request %s", path)
				}
				seen[path] = true
				if path == tc.path {
					data = strings.Replace(data, tc.from, tc.to, 1)
				}
				return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader(`{"code":200,"data":` + data + `}`))}, nil
			})
			origin := "https://panel.example.test"
			key := []byte("synthetic")
			snap, step := Discover(t.Context(), tr, origin, key)
			if tc.step == "domains" || tc.step == "bindings" {
				if step != tc.step || len(snap.Sites) != 0 || len(snap.Certificates) != 0 {
					t.Fatalf("expected no inventory at %s, got step %q", tc.step, step)
				}
				return
			}
			if step != "" || len(snap.Sites) != 2 || len(snap.Certificates) != 1 {
				t.Fatalf("incomplete inventory at %q", step)
			}
			c := snap.Certificates[0]
			if len(c.Websites) != 2 || c.Fingerprint != fmt.Sprintf("%x", sha256.Sum256(der)) || c.AutoRenew == nil || !*c.AutoRenew {
				t.Fatal("missing certificate metadata")
			}
			raw, err := json.Marshal(snap)
			if err != nil || strings.Contains(string(raw), "omitted-marker") || strings.Contains(string(raw), "BEGIN CERTIFICATE") {
				t.Fatal("invalid inventory serialization")
			}
			cfg, v, err := ReadHTTPS(t.Context(), tr, origin, key, 1, c)
			if tc.step == "version" {
				if seen[config] || err == nil || v != "2.6.2" {
					t.Fatal("expected version check to stop before HTTPS lookup")
				}
				return
			}
			if v != "2.6.1" || !seen[config] || (tc.step == "") != (err == nil) {
				t.Fatalf("unexpected HTTPS result for version %q: %v", v, err)
			}
			if err == nil && (cfg.Redirect == nil || *cfg.Redirect != 443 || cfg.HSTS == nil || !*cfg.HSTS) {
				t.Fatal("missing HTTPS settings")
			}
		})
	}
}
