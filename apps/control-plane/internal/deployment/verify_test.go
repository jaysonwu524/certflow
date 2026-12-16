package deployment

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/alb"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func TestSiteLeaf(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	leaf := server.Certificate()
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
	if _, err := siteLeaf(leaf.DNSNames[0], data); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"other.invalid", "127.0.0.1", "*.example.com"} {
		if _, err := siteLeaf(host, data); err == nil {
			t.Fatalf("accepted %q", host)
		}
	}
	for _, addr := range []string{"127.0.0.1", "::1", "10.0.0.1", "169.254.1.2", "fc00::1", "100.64.0.1"} {
		if publicAddress(netip.MustParseAddr(addr)) {
			t.Fatalf("accepted %s", addr)
		}
	}
}

func TestVerifyTLSEndpoint(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	leaf := server.Certificate()
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	addr := server.Listener.Addr().String()
	if got := verifyEndpoint(t.Context(), addr, leaf.DNSNames[0], leaf, roots); got != "verified" {
		t.Fatalf("expected valid TLS endpoint, got %s", got)
	}
	if got := verifyEndpoint(t.Context(), addr, leaf.DNSNames[0], &x509.Certificate{Raw: []byte("previous version")}, roots); got != "mismatch" {
		t.Fatalf("accepted stale site certificate: %s", got)
	}
	if got := verifyEndpoint(t.Context(), addr, leaf.DNSNames[0], leaf, x509.NewCertPool()); got != "unavailable" {
		t.Fatalf("accepted untrusted endpoint: %s", got)
	}
}

func TestAddressEvidence(t *testing.T) {
	var ips []netip.Addr
	for i := 1; i <= 33; i++ {
		ips = append(ips, netip.AddrFrom4([4]byte{8, 8, 8, byte(i)}))
	}
	for _, test := range []struct {
		n                int
		mode, last, want string
	}{
		{0, "direct", "", "unavailable"}, {7, "direct", "different", "partial"}, {7, "direct", "match", "verified"},
		{7, "direct", "timeout", "incomplete"}, {1, "direct", "unreachable", "unavailable"},
		{33, "direct", "match", "incomplete"}, {1, "independent", "different", "independent"},
		{1, "independent", "invalid", "invalid"}, {1, "unknown", "different", "different"},
	} {
		sample := slices.Clone(ips[:test.n])
		for range 2 {
			r := inspect(t.Context(), sample, test.mode, func(_ context.Context, addr netip.Addr) store.Evidence {
				if addr == ips[0] {
					return store.Evidence{Status: test.last}
				}
				return store.Evidence{Status: "match"}
			})
			if r.Status != test.want || r.Total != test.n || len(r.Addresses) > 32 {
				t.Fatalf("unexpected %+v", r)
			}
			slices.Reverse(sample)
		}
	}
}

type readOnlyALB struct{ protocol, certificates string }

func (a readOnlyALB) ReadListener(context.Context, alb.Credentials, string, string) (alb.ListenerEvidence, error) {
	var result alb.ListenerEvidence
	result.LoadBalancerID, result.Port = "origin", 443
	err := json.Unmarshal([]byte(a.certificates), &result.Certificates)
	result.Protocol = a.protocol
	return result, err
}
func (a readOnlyALB) GetLoadBalancer(context.Context, alb.Credentials, string, string) (alb.LoadBalancer, error) {
	return alb.LoadBalancer{ID: "origin", DNSName: "origin.example.test"}, nil
}

func TestReadOnlyVerification(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	leaf := server.Certificate()
	host := leaf.DNSNames[0]
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := box.Seal("certificate_version", "version", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}))
	if err != nil {
		t.Fatal(err)
	}
	material, err := box.Seal("cloud_credential_version", "credential", []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	c := store.SiteCheck{Host: host, Domains: []string{host}, Leaf: enc, Version: "version", Balancer: "origin", Mode: "independent", Protocol: "HTTPS", RemoteID: "managed", CredentialVersion: "credential", Ciphertext: material}
	p := New(nil, box)
	calls := 0
	observe := func(_ context.Context, dns, sni, fp, mode string) store.Layer {
		calls++
		if sni != host {
			t.Fatal("wrong SNI")
		}
		if dns == "origin.example.test" && mode == "direct" {
			return store.Layer{Status: "partial", Matched: 6, Total: 7}
		}
		if dns == host && mode == "independent" {
			return store.Layer{Status: "independent", Total: 1}
		}
		t.Fatal("unexpected endpoint")
		return store.Layer{}
	}
	const managed = `{"CertificateId":"managed","IsDefault":true}`
	const other = `{"CertificateId":"other","IsDefault":true}`
	cloud := readOnlyALB{"HTTPS", "[" + managed + "]"}
	r := p.observe(t.Context(), c, cloud, observe)
	if r.Binding != "verified" || r.Origin.Status != "partial" || r.Public.Status != "independent" || calls != 2 {
		t.Fatalf("unexpected observation: %+v", r)
	}
	for certs, want := range map[string]string{
		"[]":                                   "unavailable",
		"[" + other + "," + managed + "]":      "unavailable",
		"[" + managed + "," + other + "]":      "unavailable",
		`[{"IsDefault":true},` + managed + "]": "unavailable",
		"[" + other + "]":                      "mismatch",
	} {
		cloud.certificates = certs
		r = p.observe(t.Context(), c, cloud, observe)
		if r.Binding != want || r.Origin.Status != "partial" || r.Public.Status != "independent" {
			t.Fatalf("defaults %s: %+v", certs, r)
		}
	}
	calls = 0
	c.Protocol, cloud.protocol = "QUIC", "QUIC"
	r = p.observe(t.Context(), c, cloud, observe)
	if calls != 0 || r.Origin.Status != "unsupported" || r.Public.Status != "unsupported" {
		t.Fatal("unexpected QUIC probe")
	}
}
