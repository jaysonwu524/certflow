// Package onepanel reads website and certificate metadata from 1Panel v2.
// Website delivery is isolated from inventory and never imports panel keys.
package onepanel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Snapshot struct {
	Inventory
	Nodes []Node `json:"nodes,omitempty"`
}

type Node struct {
	Name string `json:"name"`
	Inventory
}

type Inventory struct {
	Sites        []Site        `json:"sites"`
	Certificates []Certificate `json:"certificates"`
}

type Site struct {
	ID       int64    `json:"id"`
	Primary  string   `json:"primaryDomain"`
	Protocol string   `json:"protocol"`
	Status   string   `json:"status"`
	Children []string `json:"childSites"`
	Parent   string   `json:"parentSite"`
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
	Replicas    []string   `json:"replicas,omitempty"`
	ID          int64      `json:"id"`
	Primary     string     `json:"primaryDomain"`
	Domains     string     `json:"domains"`
	Provider    string     `json:"provider"`
	Status      string     `json:"status"`
	Expiry      *time.Time `json:"expireDate"`
	AutoRenew   *bool      `json:"autoRenew"`
	LeafExpiry  *time.Time `json:"leafExpiry,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
	PushNode    *bool      `json:"pushNode"`
	Nodes       string     `json:"nodes,omitempty"`
	Master      *int64     `json:"masterSslId"`
	PushDir     *bool      `json:"pushDir"`
	ExecShell   *bool      `json:"execShell"`
	Websites    []Binding  `json:"websites"`
}

// Decode the public leaf only long enough to derive its identity. Never
// accept a fingerprint supplied by the panel in place of the certificate.
type remoteCertificate struct {
	Certificate
	PEM string `json:"pem"`
}

func (r remoteCertificate) metadata() Certificate {
	c := r.Certificate
	c.Replicas = nil
	c.Fingerprint = ""
	c.LeafExpiry = nil
	if block, _ := pem.Decode([]byte(r.PEM)); block != nil && block.Type == "CERTIFICATE" {
		if leaf, err := x509.ParseCertificate(block.Bytes); err == nil {
			c.LeafExpiry = &leaf.NotAfter
			c.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(leaf.Raw))
		}
	}
	slices.SortFunc(c.Websites, func(a, b Binding) int { return strings.Compare(a.Primary, b.Primary) })
	return c
}

type Binding struct {
	ID      int64  `json:"id"`
	Primary string `json:"primaryDomain"`
}

type client struct {
	node      string
	origin    string
	key       []byte
	http      *http.Client
	remaining int64
}

var errResponse = errors.New("incomplete panel response")

func (c *client) request(ctx context.Context, path, body string, out any) error {
	method := http.MethodPost
	if body == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+"/api/v2/"+path, strings.NewReader(body))
	if err != nil {
		return errResponse
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, c.key)
	mac.Write([]byte("1panel:" + ts))
	req.Header.Set("1Panel-Timestamp", ts)
	req.Header.Set("1Panel-Token", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("1Panel-Signature-Version", "hmac-sha256")
	req.Header.Set("CurrentNode", url.QueryEscape(c.node))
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
	if out != nil {
		envelope.Data = out
	} else {
		// A mutation may echo the SSL object. Discard its fields.
		envelope.Data = &struct{}{}
	}
	// Limit the decompressed bytes per response and across the full snapshot.
	budget := min(c.remaining, 4<<20)
	limited := &io.LimitedReader{R: res.Body, N: budget}
	dec := json.NewDecoder(limited)
	if dec.Decode(&envelope) != nil || envelope.Code != 200 || (out != nil && envelope.Data == nil) || dec.Decode(&struct{}{}) != io.EOF || limited.N == 0 {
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
		if err := c.request(ctx, path, body, &data); err != nil || data.Total == nil {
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
func Discover(ctx context.Context, transport http.RoundTripper, origin string, key []byte, nodes ...string) (Snapshot, string) {
	httpClient := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer httpClient.CloseIdleConnections()
	c := &client{origin: origin, key: key, http: httpClient, remaining: 32 << 20, node: "local"}
	if !ValidNodes(nodes) {
		return Snapshot{}, "nodes"
	}
	// The time and response budgets cover all nodes together. Website IDs
	// and certificate IDs are local to a node and must never be merged.
	var snap Snapshot
	for _, name := range nodes {
		c.node = name
		inventory, step := c.inventory(ctx)
		if step != "" {
			return Snapshot{}, step + "@" + name
		}
		snap.Nodes = append(snap.Nodes, Node{Name: name, Inventory: inventory})
	}
	// Read the writable local node last, closest to the HTTPS recheck.
	c.node = "local"
	inventory, step := c.inventory(ctx)
	if step != "" {
		return Snapshot{}, step
	}
	snap.Inventory = inventory
	// A remote copy can outlive the local push switch. Only an explicit
	// masterSslId is a cross-node reference. Numeric IDs alone are unrelated.
	local := make(map[int64]*Certificate, len(snap.Certificates))
	for i := range snap.Certificates {
		cert := &snap.Certificates[i]
		local[cert.ID] = cert
	}
	for _, node := range snap.Nodes {
		for _, replica := range node.Certificates {
			if replica.Master == nil {
				return Snapshot{}, "bindings@" + node.Name
			}
			if source := local[*replica.Master]; source != nil && !slices.Contains(source.Replicas, node.Name) {
				source.Replicas = append(source.Replicas, node.Name)
			}
		}
	}
	return snap, ""
}

func ValidNodes(nodes []string) bool {
	if len(nodes) > 8 {
		return false
	}
	seen := map[string]bool{"local": true}
	for _, name := range nodes {
		if len(name) > 128 || name == "" || name != strings.TrimSpace(name) || strings.ContainsAny(name, ",@") || strings.IndexFunc(name, unicode.IsControl) >= 0 || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

func (c *client) inventory(ctx context.Context) (Inventory, string) {
	sites, err := pages(ctx, c, "websites/search", "primary_domain", func(s Site) (int64, string) { return s.ID, s.Primary })
	if err != nil {
		return Inventory{}, "sites"
	}
	remote, err := pages(ctx, c, "websites/ssl/search", "created_at", func(c remoteCertificate) (int64, string) { return c.ID, c.Primary })
	if err != nil {
		return Inventory{}, "certificates"
	}
	certs := make([]Certificate, len(remote))
	for i, r := range remote {
		certs[i] = r.metadata()
	}
	byID := map[int64]string{}
	for i := range sites {
		site := &sites[i]
		byID[site.ID] = site.Primary
		if site.Protocol == "" || len(site.Protocol) > 16 || len(site.Status) > 64 {
			return Inventory{}, "sites"
		}
		var names []Domain
		if c.request(ctx, "websites/domains/"+strconv.FormatInt(site.ID, 10), "", &names) != nil || names == nil || len(names) > 1024 {
			return Inventory{}, "domains"
		}
		for _, d := range names {
			if d.SiteID != site.ID || d.Name == "" || len(d.Name) > 253 || d.Port < 1 || d.Port > 65535 {
				return Inventory{}, "domains"
			}
		}
		slices.SortFunc(names, func(a, b Domain) int {
			if a.Name == b.Name {
				return a.Port - b.Port
			}
			return strings.Compare(a.Name, b.Name)
		})
		slices.Sort(site.Children)
		site.Domains = names
	}
	bound := map[int64]bool{}
	for i := range certs {
		cert := &certs[i]
		if len(cert.Nodes) > 4096 || len(cert.Domains) > 16384 || len(cert.Provider) > 64 || len(cert.Status) > 64 || cert.Websites == nil {
			return Inventory{}, "certificates"
		}
		if cert.Expiry != nil && cert.Expiry.IsZero() {
			cert.Expiry = nil
		}
		for _, ref := range cert.Websites {
			if bound[ref.ID] || ref.Primary == "" || byID[ref.ID] != ref.Primary {
				return Inventory{}, "bindings"
			}
			bound[ref.ID] = true
		}
	}
	return Inventory{Sites: sites, Certificates: certs}, ""
}
