// Package onepanel reads website and certificate metadata from 1Panel v2.
// No operations in this adapter modify a panel or import its keys.
package onepanel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Snapshot struct {
	Sites        []Site        `json:"sites"`
	Certificates []Certificate `json:"certificates"`
}

type Site struct {
	ID       int64    `json:"id"`
	Primary  string   `json:"primaryDomain"`
	Protocol string   `json:"protocol"`
	Status   string   `json:"status"`
	Mismatch bool     `json:"sslDomainMismatch"`
	Domains  []Domain `json:"domains"`
}

type Domain struct {
	SiteID int64  `json:"websiteId"`
	Name   string `json:"domain"`
	Port   int    `json:"port"`
	SSL    bool   `json:"ssl"`
}

// Only these fields are decoded. The upstream SSL response can also include
// private keys, ACME and DNS configuration, paths and scripts.
type Certificate struct {
	ID        int64      `json:"id"`
	Primary   string     `json:"primaryDomain"`
	Domains   string     `json:"domains"`
	Provider  string     `json:"provider"`
	Status    string     `json:"status"`
	Expiry    *time.Time `json:"expireDate"`
	AutoRenew *bool      `json:"autoRenew"`
	Websites  []Binding  `json:"websites"`
}

type Binding struct {
	ID      int64  `json:"id"`
	Primary string `json:"primaryDomain"`
}

type client struct {
	origin    string
	key       []byte
	http      *http.Client
	remaining int64
}

var errResponse = errors.New("incomplete panel response")

func (c *client) read(ctx context.Context, path, body string, out any) error {
	method := http.MethodPost
	if body == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+"/api/v2/websites/"+path, strings.NewReader(body))
	if err != nil {
		return errResponse
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, c.key)
	mac.Write([]byte("1panel:" + ts))
	req.Header.Set("1Panel-Timestamp", ts)
	req.Header.Set("1Panel-Token", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("CurrentNode", "local")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return errResponse
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return errResponse
	}
	var envelope struct {
		Code int `json:"code"`
		Data any `json:"data"`
	}
	envelope.Data = out
	// Limit the decompressed bytes per response and across the full snapshot.
	budget := min(c.remaining, 4<<20)
	limited := &io.LimitedReader{R: res.Body, N: budget}
	dec := json.NewDecoder(limited)
	if dec.Decode(&envelope) != nil || envelope.Code != 200 || envelope.Data == nil || dec.Decode(&struct{}{}) != io.EOF || limited.N == 0 {
		return errResponse
	}
	c.remaining -= budget - limited.N
	return nil
}

func pages[T any](ctx context.Context, c *client, path, order string, identity func(T) (int64, string)) ([]T, error) {
	const size = 50
	results := make([]T, 0)
	seen := map[int64]bool{}
	total := -1
	for page := 1; ; page++ {
		var data struct {
			Total *int `json:"total"`
			Items []T  `json:"items"`
		}
		body := fmt.Sprintf(`{"page":%d,"pageSize":%d,"orderBy":%q,"order":"ascending"}`, page, size, order)
		if err := c.read(ctx, path, body, &data); err != nil || data.Total == nil {
			return nil, errResponse
		}
		if page == 1 {
			total = *data.Total
		}
		if total < 0 || total > 1000 || *data.Total != total || len(data.Items) != min(size, total-len(results)) {
			return nil, errResponse
		}
		for _, item := range data.Items {
			id, name := identity(item)
			if id <= 0 || seen[id] || len(name) > 253 || name == "" {
				return nil, errResponse
			}
			seen[id] = true
			results = append(results, item)
		}
		if len(results) == total {
			return results, nil
		}
	}
}

// Discover returns a complete snapshot or the failed step, never a partial
// set that could make a previously shared certificate appear unbound.
func Discover(ctx context.Context, transport http.RoundTripper, origin string, key []byte) (Snapshot, string) {
	httpClient := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer httpClient.CloseIdleConnections()
	c := &client{origin: origin, key: key, http: httpClient, remaining: 32 << 20}
	sites, err := pages(ctx, c, "search", "primary_domain", func(s Site) (int64, string) { return s.ID, s.Primary })
	if err != nil {
		return Snapshot{}, "sites"
	}
	certs, err := pages(ctx, c, "ssl/search", "created_at", func(c Certificate) (int64, string) { return c.ID, c.Primary })
	if err != nil {
		return Snapshot{}, "certificates"
	}
	byID := map[int64]string{}
	for i := range sites {
		site := &sites[i]
		byID[site.ID] = site.Primary
		if site.Protocol == "" || len(site.Protocol) > 16 || len(site.Status) > 64 {
			return Snapshot{}, "sites"
		}
		var names []Domain
		if c.read(ctx, "domains/"+strconv.FormatInt(site.ID, 10), "", &names) != nil || names == nil || len(names) > 1024 {
			return Snapshot{}, "domains"
		}
		for _, d := range names {
			if d.SiteID != site.ID || d.Name == "" || len(d.Name) > 253 || d.Port < 1 || d.Port > 65535 {
				return Snapshot{}, "domains"
			}
		}
		site.Domains = names
	}
	bound := map[int64]bool{}
	for i := range certs {
		cert := &certs[i]
		if len(cert.Domains) > 16384 || len(cert.Provider) > 64 || len(cert.Status) > 64 || cert.Websites == nil {
			return Snapshot{}, "certificates"
		}
		if cert.Expiry != nil && cert.Expiry.IsZero() {
			cert.Expiry = nil
		}
		for _, ref := range cert.Websites {
			if bound[ref.ID] || ref.Primary == "" || byID[ref.ID] != ref.Primary {
				return Snapshot{}, "bindings"
			}
			bound[ref.ID] = true
		}
	}
	return Snapshot{Sites: sites, Certificates: certs}, ""
}
