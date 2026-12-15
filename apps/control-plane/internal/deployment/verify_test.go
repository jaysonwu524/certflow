package deployment

import (
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"net/netip"
	"testing"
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
