package onepanel

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HTTPSSettings is the subset of WebsiteHTTPS that can be round-tripped
// through the v2.6.1 website endpoint. Never echo the upstream SSL object.
type HTTPSSettings struct {
	HTTP       string   `json:"httpConfig"`
	Protocols  []string `json:"SSLProtocol"`
	Algorithm  string   `json:"algorithm"`
	HSTS       *bool    `json:"hsts"`
	Subdomains *bool    `json:"hstsIncludeSubDomains"`
	HTTP3      *bool    `json:"http3"`
	Redirect   *int     `json:"httpsRedirectPort,omitempty"`
}

func (s HTTPSSettings) valid() bool {
	if s.HSTS == nil || s.Subdomains == nil || s.HTTP3 == nil || *s.HTTP3 || len(s.Protocols) == 0 || len(s.Algorithm) == 0 || len(s.Algorithm) > 4096 {
		return false
	}
	if s.HTTP != "HTTPToHTTPS" && s.HTTP != "HTTPSOnly" && s.HTTP != "HTTPAlso" {
		return false
	}
	for _, v := range s.Protocols {
		if v != "TLSv1.2" && v != "TLSv1.3" {
			return false
		}
	}
	return s.Redirect == nil || *s.Redirect == 443
}

func websiteClient(transport http.RoundTripper, origin string, key []byte) *client {
	return &client{node: "local", origin: origin, key: key, remaining: 4 << 20, http: &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Only retain the version. The base settings response also contains
// unrelated panel settings, including the login path.
var versionFormat = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[a-zA-Z0-9.-]{1,24})?$`)

const SupportedVersion = "2.6.1"

func ReadHTTPS(ctx context.Context, transport http.RoundTripper, origin string, key []byte, site int64, source Certificate) (HTTPSSettings, string, error) {
	c := websiteClient(transport, origin, key)
	defer c.http.CloseIdleConnections()
	var base struct {
		Version string `json:"systemVersion"`
	}
	if c.request(ctx, "core/settings/search/base", "{}", &base) != nil {
		return HTTPSSettings{}, "unknown", errResponse
	}
	version := strings.TrimPrefix(base.Version, "v")
	if !versionFormat.MatchString(version) {
		return HTTPSSettings{}, "unknown", errResponse
	}
	if version != SupportedVersion || source.ID <= 0 || source.Fingerprint == "" {
		return HTTPSSettings{}, version, errResponse
	}
	var cfg struct {
		HTTPSSettings
		Enabled  bool              `json:"enable"`
		SSL      remoteCertificate `json:"SSL"`
		Ports    string            `json:"httpsPort"`
		SitePort *int              `json:"siteRedirectPort"`
		Managed  bool              `json:"redirectPortManaged"`
	}
	if c.request(ctx, "websites/"+strconv.FormatInt(site, 10)+"/https", "", &cfg) != nil || !cfg.Enabled || cfg.Ports != "443" || cfg.SSL.ID != source.ID || cfg.SSL.metadata().Fingerprint != source.Fingerprint {
		return HTTPSSettings{}, version, errResponse
	}
	cfg.Redirect = cfg.SitePort
	if !cfg.valid() || (cfg.HTTP == "HTTPToHTTPS" && (!cfg.Managed || cfg.Redirect == nil)) {
		return HTTPSSettings{}, version, errResponse
	}
	return cfg.HTTPSSettings, version, nil
}

// Bind uses a single site-scoped operation. A manual import creates a new
// SSL row. Only an explicit restoration may refer to an existing row.
func Bind(ctx context.Context, transport http.RoundTripper, origin string, key []byte, site int64, settings HTTPSSettings, previous int64, chain, private []byte) error {
	if site <= 0 || !settings.valid() {
		return errResponse
	}
	req := struct {
		HTTPSSettings
		Site     int64  `json:"websiteId"`
		Enable   bool   `json:"enable"`
		Ports    []int  `json:"httpsPorts"`
		Type     string `json:"type"`
		Existing int64  `json:"websiteSSLId,omitempty"`
		Import   string `json:"importType,omitempty"`
		Chain    string `json:"certificate,omitempty"`
		Key      string `json:"privateKey,omitempty"`
	}{HTTPSSettings: settings, Site: site, Enable: true, Ports: []int{443}}
	switch {
	case previous > 0 && len(chain) == 0 && len(private) == 0:
		req.Type, req.Existing = "existed", previous
	case previous == 0 && len(chain) > 0 && len(private) > 0:
		req.Type, req.Import, req.Chain, req.Key = "manual", "paste", string(chain), string(private)
	default:
		return errResponse
	}
	data, err := json.Marshal(req)
	if err != nil {
		return errResponse
	}
	defer clear(data)
	c := websiteClient(transport, origin, key)
	defer c.http.CloseIdleConnections()
	return c.request(ctx, "websites/"+strconv.FormatInt(site, 10)+"/https", string(data), nil)
}
