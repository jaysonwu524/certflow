package deployment

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
)

// Only verify a concrete public HTTPS hostname covered by the issued leaf.
// Dial the resolved address directly, keeping the hostname for SNI and PKI.
func siteLeaf(host string, certificatePEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certificatePEM)
	if block == nil {
		return nil, errors.New("missing certificate")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	if net.ParseIP(host) != nil || strings.Contains(host, "*") {
		return nil, errors.New("expected a concrete DNS name")
	}
	return leaf, leaf.VerifyHostname(host)
}

func verifySite(ctx context.Context, host string, leaf *x509.Certificate) string {
	if leaf == nil {
		return "unconfigured"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return "unavailable"
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !publicAddress(ip) {
			continue
		}
		result := verifyEndpoint(ctx, net.JoinHostPort(ip.String(), "443"), host, leaf, nil)
		if result != "unavailable" {
			return result
		}
	}
	return "unavailable"
}

var excludedPrefixes = []netip.Prefix{}

func init() {
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"} {
		excludedPrefixes = append(excludedPrefixes, netip.MustParsePrefix(cidr))
	}
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, block := range excludedPrefixes {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

func verifyEndpoint(ctx context.Context, address, host string, leaf *x509.Certificate, roots *x509.CertPool) string {
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return "unavailable"
	}
	defer func() { _ = conn.Close() }()
	state := conn.(*tls.Conn).ConnectionState()
	if sha256.Sum256(state.PeerCertificates[0].Raw) == sha256.Sum256(leaf.Raw) {
		return "verified"
	}
	return "mismatch"
}
