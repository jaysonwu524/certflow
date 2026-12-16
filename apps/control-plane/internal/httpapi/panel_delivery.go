package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/deployment"
	"github.com/regenbio/certflow/apps/control-plane/internal/onepanel"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

// SetPanelWriteIDs is called once before serving. A new connection, even
// to the same origin, never inherits an operator's authorization.
func (s *Server) SetPanelWriteIDs(ids string) {
	s.panelWriteIDs = map[string]bool{}
	for _, id := range strings.Split(ids, ",") {
		id = strings.ToLower(strings.TrimSpace(id))
		if looksLikeUUID(id) {
			s.panelWriteIDs[id] = true
		}
	}
}

var errPanelRead = errors.New("panel inventory incomplete")
var errPanelChanged = errors.New("panel scope changed")
var errPanelPreflight = errors.New("panel preflight failed")

func (s *Server) panelDeliveryAction(w http.ResponseWriter, r *http.Request, p store.PanelPlan, action string) {
	if p.Mode == "observe" || p.Scope.HTTPS == nil || (!s.panelWriteIDs[p.Panel] && action != "readback") {
		writeError(w, 422, "panel_write_disabled", "Connection is read-only or its HTTPS settings could not be verified. Create a new preview after configuration.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 115*time.Second)
	defer cancel()
	err := s.deliverPanel(ctx, actor(r).ID, p, action)
	if errors.Is(err, errPanelChanged) || errors.Is(err, errPanelRead) {
		// Consume the reviewed revision even for the first manual deployment.
		// A concurrent stop, pause or delivery always takes priority.
		err = s.store.TransitionPanel(ctx, p, "review", panelReviewReason(err))
	}
	if errors.Is(err, errPanelPreflight) {
		writeError(w, 422, "panel_preflight", "Check the key pair, trusted chain, original certificate and direct HTTPS origin. Nothing was sent.")
		return
	}
	if err == nil {
		result, e := s.store.PanelPlan(ctx, p.ID)
		if e == nil {
			result.Writable = s.panelWriteIDs[p.Panel]
			writeJSON(w, 200, result)
			return
		}
	}
	writeError(w, 409, "panel_delivery_conflict", "The plan, binding or HTTPS settings changed or an operation is pending. Refresh and check the receipt before continuing.")
}

func panelReviewReason(err error) string {
	if errors.Is(err, errPanelRead) {
		return "read"
	}
	return "changed"
}

func (s *Server) panelKeyPair(ctx context.Context, p store.PanelPlan) ([]byte, []byte, error) {
	m, err := s.store.PanelMaterial(ctx, p)
	if err != nil {
		return nil, nil, errPanelPreflight
	}
	open := func(in []byte) ([]byte, error) { return s.box.Open("certificate_version", p.Version, in) }
	leaf, err := open(m.Leaf)
	if err != nil {
		return nil, nil, errPanelPreflight
	}
	chain, err := open(m.Chain)
	if err != nil {
		return nil, nil, errPanelPreflight
	}
	private, err := open(m.Key)
	if err != nil {
		return nil, nil, errPanelPreflight
	}
	full := append(append(leaf, '\n'), chain...)
	if !s.validPanelPair(p, full, private) {
		clear(private)
		return nil, nil, errPanelPreflight
	}
	return full, private, nil
}

func (s *Server) validPanelPair(p store.PanelPlan, chain, private []byte) bool {
	pair, err := tls.X509KeyPair(chain, private)
	if err != nil || !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(pair.Certificate[0])), p.Scope.Target.Fingerprint) {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.IsCA {
		return false
	}
	intermediates := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		cert, err := x509.ParseCertificate(der)
		if err != nil || !cert.IsCA {
			return false
		}
		intermediates.AddCert(cert)
	}
	hosts := panelHosts(p.Scope.Site)
	for _, host := range hosts {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: s.panelRoots, Intermediates: intermediates}); err != nil {
			return false
		}
	}
	return len(hosts) > 0
}

func (s *Server) samplePanel(ctx context.Context, p *store.PanelPlan, fp string) bool {
	u, err := url.Parse(p.Origin)
	if err != nil {
		return false
	}
	sample := s.panelSample
	if sample == nil {
		sample = deployment.PanelSample
	}
	hosts := panelHosts(p.Scope.Site)
	samples := make([]store.PanelSample, len(hosts))
	// During a graceful reload, old and new workers may accept TLS
	// connections simultaneously. Require two complete, separated passes.
	// Only the known old leaf can be retried. Never repeat the panel write.
	previous := ""
	if p.Delivery.Result == "applied" {
		previous = p.Delivery.Before.Source.Fingerprint
	}
	if p.Delivery.Result == "restored" {
		previous = p.Scope.Target.Fingerprint
	}
	stable := 0
probeLoop:
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				break probeLoop
			case <-time.After(200 * time.Millisecond):
			}
		}
		ok, retry := len(hosts) > 0, previous != ""
		for i, host := range hosts {
			origin := sample(ctx, u.Hostname(), host, fp)
			samples[i] = store.PanelSample{Host: host, Origin: origin}
			if origin.Status != "verified" {
				ok = false
				retry = retry && panelReloading(origin, fp, previous)
			}
		}
		if ok {
			stable++
		} else {
			stable = 0
		}
		if stable == 2 || !retry {
			break
		}
	}
	for i, host := range hosts {
		samples[i].Public = sample(ctx, host, host, fp)
	}
	now := time.Now().UTC()
	p.Delivery.Samples, p.Delivery.Checked = samples, &now
	return stable == 2 || (previous == "" && stable == 1)
}

func panelReloading(layer store.Layer, desired, previous string) bool {
	if (layer.Status != "partial" && layer.Status != "mismatch") || layer.Total == 0 || len(layer.Addresses) != layer.Total {
		return false
	}
	for _, e := range layer.Addresses {
		if !strings.EqualFold(e.Fingerprint, desired) && !strings.EqualFold(e.Fingerprint, previous) {
			return false
		}
	}
	return true
}

func (s *Server) panelReadback(ctx context.Context, p store.PanelPlan, key []byte, nodes []string) (onepanel.Snapshot, store.PanelScope, error) {
	read, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	snap, failed := s.readPanel(read, p.Origin, key, nodes)
	scope := store.ScopeForSite(snap, p.SiteID)
	if failed != "" {
		return snap, scope, errPanelRead
	}
	if panelSourceIssue(scope.Source) != "" || len(panelHosts(scope.Site)) == 0 {
		return snap, scope, store.ErrRecheck
	}
	cfg, version, err := onepanel.ReadHTTPS(read, s.panelClientTransport(), p.Origin, key, p.SiteID, *scope.Source)
	if err != nil || !reflect.DeepEqual(&cfg, p.Scope.HTTPS) {
		return snap, scope, store.ErrRecheck
	}
	scope.PanelVersion = version
	scope.HTTPS = &cfg
	scope.Target = p.Scope.Target
	return snap, scope, nil
}

// The original asset must still exist unmodified. Its only allowed
// difference is that the selected website has moved off it.
func originalIntact(snap onepanel.Snapshot, old store.PanelScope) bool {
	c := *old.Source
	c.Websites = slices.DeleteFunc(slices.Clone(c.Websites), func(b onepanel.Binding) bool { return b.ID == old.Site.ID })
	for _, cert := range snap.Certificates {
		if cert.ID != c.ID {
			continue
		}
		if !reflect.DeepEqual(c, cert) {
			return false
		}
		for _, shared := range old.Shared {
			if !slices.ContainsFunc(snap.Sites, func(v onepanel.Site) bool { return reflect.DeepEqual(v, shared) }) {
				return false
			}
		}
		return true
	}
	return false
}

func (s *Server) deliverPanel(ctx context.Context, owner string, p store.PanelPlan, action string) error {
	if p.Mode == "observe" || p.Scope.HTTPS == nil || p.State == "stopped" || p.State == "preview" || p.State == "paused" || p.Reason == "sending" {
		return store.ErrRecheck
	}
	switch action {
	case "deploy":
		if p.State != "pending" || p.Delivery != nil || panelBlocker(p) == "" {
			return store.ErrRecheck
		}
	case "enableFollow":
		if p.State != "acknowledged" || p.Following || p.Mode != "follow" {
			return store.ErrRecheck
		}
	case "renew":
		if p.State != "acknowledged" || !p.Following {
			return store.ErrRecheck
		}
	case "restore":
		if p.State == "review" || p.Delivery == nil || p.Delivery.Result != "applied" {
			return store.ErrRecheck
		}
	case "readback":
		if p.State != "review" || p.Delivery == nil || (p.Delivery.Result != "unknown" && p.Reason != "restore_failed") {
			return store.ErrRecheck
		}
	default:
		return store.ErrRecheck
	}
	if action != "readback" && !s.panelWriteIDs[p.Panel] {
		return store.ErrRecheck
	}
	access, err := s.store.PanelAccess(ctx, p.Panel, 0)
	origin, generation := access.Origin, access.Generation
	if err != nil {
		return store.ErrRecheck
	}
	if generation != p.KeyVersion || origin != p.Origin {
		if action == "readback" {
			return store.ErrRecheck
		}
		return errPanelChanged
	}
	key, err := s.box.Open("panel", owner+":"+p.Panel+":"+origin, access.Ciphertext)
	if err != nil {
		return store.ErrRecheck
	}
	defer clear(key)
	if action == "readback" {
		return s.finishPanel(ctx, p, key, access.Nodes)
	}
	old := p.Scope
	if s.panelTarget(ctx, &p) != "" || (action != "renew" && !reflect.DeepEqual(old.Target, p.Scope.Target)) {
		return errPanelChanged
	}
	// A changed binding may also change the live leaf. Always compare
	// the panel snapshot before classifying a failed TLS probe as transient.
	probe, cancel := context.WithTimeout(ctx, 12*time.Second)
	baseline := p
	baseline.Scope.Target = &store.PanelTarget{Fingerprint: old.Source.Fingerprint}
	originOK := s.verifyPanelOrigin(probe, baseline) == ""
	if !originOK && action == "restore" {
		baseline.Scope.Target = &store.PanelTarget{Fingerprint: p.Delivery.Before.Source.Fingerprint}
		originOK = s.verifyPanelOrigin(probe, baseline) == ""
	}
	cancel()
	var chain, private []byte
	var previous int64
	if action == "restore" {
		old = p.Delivery.Before
		old.Target = p.Scope.Target
		previous = old.Source.ID
	} else if action != "enableFollow" && originOK {
		chain, private, err = s.panelKeyPair(ctx, p)
		if err != nil {
			return err
		}
		defer clear(private)
	}
	snap, scope, err := s.panelReadback(ctx, p, key, access.Nodes)
	if errors.Is(err, errPanelRead) {
		return err
	}
	if err != nil || !reflect.DeepEqual(p.Scope, scope) {
		return errPanelChanged
	}
	if !originOK {
		return errPanelPreflight
	}
	if action == "enableFollow" {
		return s.store.EnablePanelFollow(ctx, p)
	}
	if old.Source.Expiry == nil || !old.Source.Expiry.After(time.Now()) || old.Source.LeafExpiry == nil || !old.Source.LeafExpiry.After(time.Now()) {
		return errPanelPreflight
	}
	if action == "restore" && !originalIntact(snap, old) {
		return store.ErrRecheck
	}
	p.Delivery = &store.PanelDelivery{Attempt: p.Revision + 1, Action: action, Before: old, Result: "sending"}
	if err = s.store.BeginPanelDelivery(ctx, p); err != nil {
		return err
	}
	p.Revision++
	// Exactly one request after the durable revision change. A lost
	// acknowledgment is resolved using the binding and TLS, never a retry.
	p.Delivery.Accepted = onepanel.Bind(ctx, s.panelClientTransport(), p.Origin, key, p.SiteID, *p.Scope.HTTPS, previous, chain, private) == nil
	read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 55*time.Second)
	defer cancel()
	return s.finishPanel(read, p, key, access.Nodes)
}

func (s *Server) finishPanel(ctx context.Context, p store.PanelPlan, key []byte, nodes []string) error {
	resume := p.Reason != "unconfirmed"
	d := p.Delivery
	snap, current, err := s.panelReadback(ctx, p, key, nodes)
	p.State, p.Reason, p.Following = "review", "unconfirmed", false
	d.Result = "unknown"
	d.ObservedID = 0
	if current.Source != nil {
		d.ObservedID = current.Source.ID
	}
	if d.Action == "restore" {
		if err == nil && reflect.DeepEqual(current, d.Before) {
			p.Scope = current
			d.Result = "restored"
			p.State, p.Reason = "paused", "restored"
			if !s.samplePanel(ctx, &p, current.Source.Fingerprint) {
				p.State, p.Reason = "review", "restore_failed"
			}
		}
	} else if err == nil && reflect.DeepEqual(current.Site, d.Before.Site) && current.Source.ID != d.Before.Source.ID &&
		panelBlocker(store.PanelPlan{Mode: p.Mode, Scope: current}) == "" && originalIntact(snap, d.Before) {
		p.Scope = current
		d.Result = "applied"
		p.State, p.Reason = "pending", "origin"
		if s.samplePanel(ctx, &p, current.Target.Fingerprint) {
			p.State, p.Reason = "verified", ""
			if d.Action == "renew" && resume {
				p.State, p.Following = "acknowledged", true
			}
		}
	}
	if d.Result == "unknown" {
		// Even when a reload returns an error, report the actual TLS evidence
		// for the approved names, independent of the panel database.
		fp := p.Scope.Target.Fingerprint
		if d.Action == "restore" {
			fp = d.Before.Source.Fingerprint
		}
		s.samplePanel(ctx, &p, fp)
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.store.FinishPanelDelivery(save, p)
}

func (s *Server) RunPanelDeliveries(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.followPanels(ctx); err != nil {
			logger.Warn("panel delivery scan failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) followPanels(ctx context.Context) error {
	updates, err := s.store.PanelUpdates(ctx)
	if err != nil {
		return err
	}
	for _, u := range updates {
		scoped := store.WithActor(ctx, store.Actor{ID: u.Owner, Role: "user"})
		p, err := s.store.PanelPlan(scoped, u.ID)
		if err != nil || !p.Following || p.Version != u.Version {
			continue
		}
		work, cancel := context.WithTimeout(scoped, 115*time.Second)
		err = s.deliverPanel(work, u.Owner, p, "renew")
		cancel()
		if err != nil && ctx.Err() == nil {
			// CAS prevents a slow preflight from undoing a stop or another worker.
			if e := s.store.TransitionPanel(scoped, p, "review", panelReviewReason(err)); e != nil && !errors.Is(e, store.ErrRecheck) {
				return e
			}
		}
	}
	return nil
}
