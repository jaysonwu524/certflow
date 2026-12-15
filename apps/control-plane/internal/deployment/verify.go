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

func publicAddress(ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) &&
		!netip.MustParsePrefix("64:ff9b::/96").Contains(ip)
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
