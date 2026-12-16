package deployment

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/alb"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

type observations interface {
	ReadListener(context.Context, alb.Credentials, string, string) (alb.ListenerEvidence, error)
	GetLoadBalancer(context.Context, alb.Credentials, string, string) (alb.LoadBalancer, error)
}

func (p *Processor) RunChecks(ctx context.Context, logger *slog.Logger) {
	for range 2 {
		go p.checkLoop(ctx, logger)
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if err := p.store.ScheduleChecks(ctx); err != nil && ctx.Err() == nil {
			logger.Error("schedule site checks", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *Processor) checkLoop(ctx context.Context, logger *slog.Logger) {
	for ctx.Err() == nil {
		c, err := p.store.ClaimSiteCheck(ctx)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
				logger.Error("claim site check", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		sample, cancel := context.WithTimeout(ctx, 45*time.Second)
		report := p.observe(sample, c, alb.New(), measure)
		cancel()
		if err = p.store.CompleteSiteCheck(ctx, c, report); err != nil && ctx.Err() == nil {
			logger.Error("save site check", "error", err)
		}
	}
}

func (p *Processor) observe(ctx context.Context, c store.SiteCheck, cloud observations, readLayer func(context.Context, string, string, string, string) store.Layer) store.SiteReport {
	report := store.SiteReport{Binding: "unavailable", Origin: store.Layer{Status: "unavailable"}, Public: store.Layer{Status: "unavailable"}}
	if !c.Covered() || c.Host == "" || strings.Contains(c.Host, "*") || net.ParseIP(c.Host) != nil {
		report.Origin.Status = "unconfigured"
		report.Public.Status = "unconfigured"
		return report
	}
	leafPEM, err := p.box.Open("certificate_version", c.Version, c.Leaf)
	if err != nil {
		return report
	}
	if _, err = siteLeaf(c.Host, leafPEM); err != nil {
		return report
	}
	origin := ""
	if c.CredentialVersion != "" {
		data, err := p.box.Open("cloud_credential_version", c.CredentialVersion, c.Ciphertext)
		var credential alb.Credentials
		if err == nil && json.Unmarshal(data, &credential) == nil {
			listener, err := cloud.ReadListener(ctx, credential, c.Region, c.Listener)
			if err == nil && listener.LoadBalancerID == c.Balancer {
				for _, cert := range listener.Certificates {
					if cert.Default && c.RemoteID != "" {
						report.Binding = "mismatch"
						if cert.ID == c.RemoteID {
							report.Binding = "verified"
						}
					}
				}
				if listener.Protocol == "HTTPS" && listener.Port == 443 {
					lb, err := cloud.GetLoadBalancer(ctx, credential, c.Region, c.Balancer)
					if err == nil && lb.ID == c.Balancer {
						origin = lb.DNSName
					}
				} else {
					report.Origin.Status = "unsupported"
				}
			}
		}
	}
	if c.Protocol != "HTTPS" {
		report.Origin.Status = "unsupported"
		report.Public.Status = "unsupported"
		return report
	}
	if origin != "" {
		report.Origin = readLayer(ctx, origin, c.Host, c.Fingerprint, "direct")
	}
	report.Public = readLayer(ctx, c.Host, c.Host, c.Fingerprint, c.Mode)
	return report
}

func measure(ctx context.Context, dns, host, fingerprint, mode string) store.Layer {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", dns)
	if err != nil {
		return store.Layer{Status: "unavailable"}
	}
	return inspect(ctx, addresses, mode, func(ctx context.Context, addr netip.Addr) store.Evidence {
		result := store.Evidence{Status: "unreachable"}
		dialer := tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr.String(), "443"))
		if err != nil {
			var invalid *tls.CertificateVerificationError
			var timeout net.Error
			if errors.As(err, &invalid) {
				result.Status = "invalid"
			} else if errors.As(err, &timeout) && timeout.Timeout() {
				result.Status = "timeout"
			}
			return result
		}
		defer func() { _ = conn.Close() }()
		leaf := conn.(*tls.Conn).ConnectionState().PeerCertificates[0]
		result.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(leaf.Raw))
		result.Until = &leaf.NotAfter
		result.Status = "different"
		if strings.EqualFold(fingerprint, result.Fingerprint) {
			result.Status = "match"
		}
		return result
	})
}

func inspect(ctx context.Context, addresses []netip.Addr, mode string, probe func(context.Context, netip.Addr) store.Evidence) store.Layer {
	unique := map[netip.Addr]bool{}
	var ips []netip.Addr
	for _, ip := range addresses {
		ip = ip.Unmap()
		if !unique[ip] {
			ips = append(ips, ip)
			unique[ip] = true
		}
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	layer := store.Layer{Total: len(ips), Status: "unavailable"}
	ips = ips[:min(len(ips), 32)]
	layer.Addresses = make([]store.Evidence, len(ips))
	var tasks sync.WaitGroup
	slots := make(chan struct{}, 4)
	for index, ip := range ips {
		slots <- struct{}{}
		tasks.Go(func() {
			defer func() { <-slots }()
			e := store.Evidence{Status: "not_checked"}
			if publicAddress(ip) && ctx.Err() == nil {
				sample, cancel := context.WithTimeout(ctx, 5*time.Second)
				e = probe(sample, ip)
				cancel()
				e.Address = ip.String()
			}
			layer.Addresses[index] = e
		})
	}
	tasks.Wait()
	different, invalid := 0, 0
	for _, e := range layer.Addresses {
		switch e.Status {
		case "match":
			layer.Matched++
		case "different":
			different++
		case "invalid":
			invalid++
		}
	}
	switch {
	case layer.Total == 0:
	case invalid > 0:
		layer.Status = "invalid"
	case layer.Matched == layer.Total:
		layer.Status = "verified"
	case mode == "independent" && layer.Matched+different == layer.Total:
		layer.Status = "independent"
	case mode == "unknown" && different > 0 && different+layer.Matched == layer.Total:
		layer.Status = "different"
	case mode == "direct" && different > 0 && layer.Matched > 0:
		layer.Status = "partial"
	case mode == "direct" && different > 0:
		layer.Status = "mismatch"
	case layer.Matched+different > 0 || layer.Total > 32:
		layer.Status = "incomplete"
	}
	return layer
}

// EdgeSample uses the same fixed HTTPS port, public-address policy, SNI
// and bounded DNS sample as the public layer of a site check.
func EdgeSample(ctx context.Context, host, fingerprint string) store.Layer {
	return measure(ctx, host, host, fingerprint, "direct")
}

// PanelOrigin checks the panel host's HTTPS listener with the website's SNI.
// The caller must explicitly confirm that the panel host is the site origin.
func PanelOrigin(ctx context.Context, origin, host, fingerprint string) bool {
	return measure(ctx, origin, host, fingerprint, "direct").Status == "verified"
}

// PanelSample uses the same bounded public DNS and HTTPS checks as site inspections.
func PanelSample(ctx context.Context, address, host, fingerprint string) store.Layer {
	return measure(ctx, address, host, fingerprint, "direct")
}
