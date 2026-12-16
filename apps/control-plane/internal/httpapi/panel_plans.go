package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/deployment"
	"github.com/regenbio/certflow/apps/control-plane/internal/onepanel"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func (s *Server) listPanelPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.store.PanelPlans(r.Context())
	if err != nil {
		writeError(w, 500, "panel_unavailable", "Could not read panel plans.")
		return
	}
	choices, err := s.store.IssuedChoices(r.Context())
	if err != nil {
		writeError(w, 500, "panel_unavailable", "Could not load certificates.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	for i := range plans {
		plans[i].Writable = s.panelWriteIDs[plans[i].Panel] && plans[i].Scope.HTTPS != nil
	}
	writeJSON(w, 200, map[string]any{"plans": plans, "certificates": choices})
}

func panelHosts(site onepanel.Site) []string {
	if !strings.EqualFold(site.Protocol, "https") || !strings.EqualFold(site.Status, "running") || len(site.Children) > 0 || site.Parent != "" {
		return nil
	}
	var hosts []string
	for _, d := range site.Domains {
		// 1Panel also adds the default HTTPS listener for port 80.
		// Include all aliases in coverage, even when only HTTP is listed.
		if !d.SSL && d.Port != 80 {
			return nil
		}
		host := strings.TrimSuffix(strings.ToLower(d.Name), ".")
		if (d.SSL && d.Port != 443) || !validSiteHostname(host) {
			return nil
		}
		hosts = append(hosts, host)
	}
	slices.Sort(hosts)
	return slices.Compact(hosts)
}

func panelSourceIssue(c *onepanel.Certificate) string {
	if c == nil || c.Fingerprint == "" || c.Provider == "" || c.AutoRenew == nil || !strings.EqualFold(c.Status, "ready") ||
		c.PushNode == nil || c.PushDir == nil || c.ExecShell == nil || c.Master == nil {
		return "source"
	}
	if len(c.Replicas) > 0 || *c.PushNode || c.Nodes != "" || *c.PushDir || *c.ExecShell || *c.Master != 0 || strings.EqualFold(c.Provider, "fromMaster") {
		return "external"
	}
	return ""
}

func (s *Server) panelTarget(ctx context.Context, p *store.PanelPlan) string {
	hosts := panelHosts(p.Scope.Site)
	if len(hosts) == 0 {
		return "site"
	}
	if reason := panelSourceIssue(p.Scope.Source); reason != "" {
		return reason
	}
	t, m, err := s.store.PanelLeaf(ctx, p.Certificate)
	if err != nil {
		return "coverage"
	}
	if p.Mode == "follow" && !t.Renew {
		return "renew"
	}
	raw, err := s.box.Open("certificate_version", m.Version, m.Leaf)
	if err != nil {
		return "coverage"
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(block.Bytes)), t.Fingerprint) {
		return "coverage"
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	now := time.Now()
	if err != nil || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return "coverage"
	}
	for _, host := range hosts {
		if !store.CoversSite(m.Domains, host) || leaf.VerifyHostname(host) != nil {
			return "coverage"
		}
	}
	p.Version, p.Scope.Target = m.Version, &t
	return ""
}

// No deployment is inferred from a matching ID or from a public CDN.
// Reuse requires an independent manual binding, one renewal authority and
// successful TLS on every concrete HTTPS name, both at check and handoff.
func panelBlocker(p store.PanelPlan) string {
	if p.Mode == "observe" {
		return ""
	}
	src := p.Scope.Source
	if len(src.Websites) != 1 {
		return "shared"
	}
	if *src.AutoRenew || !strings.EqualFold(src.Provider, "manual") {
		return "authority"
	}
	if !strings.EqualFold(src.Fingerprint, p.Scope.Target.Fingerprint) || p.Scope.Site.Mismatch {
		return "version"
	}
	return ""
}

func (s *Server) verifyPanelOrigin(ctx context.Context, p store.PanelPlan) string {
	u, err := url.Parse(p.Origin)
	if err != nil {
		return "origin"
	}
	probe := s.panelProbe
	if probe == nil {
		probe = deployment.PanelOrigin
	}
	for _, host := range panelHosts(p.Scope.Site) {
		if !probe(ctx, u.Hostname(), host, p.Scope.Target.Fingerprint) {
			return "origin"
		}
	}
	return ""
}

type panelPlanRequest struct {
	Action, Panel, Mode, Certificate string
	SiteID, Revision                 int64
	Acknowledge, SameOrigin          bool
}

func (s *Server) panelPlanAction(w http.ResponseWriter, r *http.Request) {
	var in panelPlanRequest
	if !decodeBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	invalid := func() { writeError(w, 422, "panel_plan_input", "Choose a valid website, mode and certificate.") }
	conflict := func() {
		writeError(w, 409, "panel_plan_conflict", "Expired, reserved or changed plan. Refresh and review the current binding.")
	}
	id := chi.URLParam(r, "planID")
	var p store.PanelPlan
	var err error
	if in.Action == "preview" {
		if id != "" || !looksLikeUUID(in.Panel) || in.SiteID <= 0 ||
			(in.Mode != "observe" && in.Mode != "manual" && in.Mode != "follow") ||
			(in.Mode == "observe" && in.Certificate != "") || (in.Mode != "observe" && !looksLikeUUID(in.Certificate)) {
			invalid()
			return
		}
		p = store.PanelPlan{Panel: strings.ToLower(in.Panel), SiteID: in.SiteID, Mode: in.Mode, Certificate: strings.ToLower(in.Certificate)}
	} else {
		if !looksLikeUUID(id) || in.Panel != "" || in.SiteID != 0 || in.Mode != "" || in.Certificate != "" {
			invalid()
			return
		}
		p, err = s.store.PanelPlan(ctx, id)
		if err != nil || p.Revision != in.Revision || p.State == "stopped" {
			conflict()
			return
		}
	}
	transition := func(state, reason string) {
		if err := s.store.TransitionPanel(ctx, p, state, reason); err != nil {
			conflict()
			return
		}
		result, err := s.store.PanelPlan(ctx, p.ID)
		if err != nil {
			conflict()
			return
		}
		result.Writable = s.panelWriteIDs[result.Panel] && result.Scope.HTTPS != nil
		writeJSON(w, 200, result)
	}
	switch in.Action {
	case "deploy", "restore", "enableFollow", "readback":
		if !in.SameOrigin || (in.Action != "readback" && !in.Acknowledge) {
			invalid()
			return
		}
		s.panelDeliveryAction(w, r, p, in.Action)
		return
	case "preview":
	case "confirm":
		if p.State != "preview" {
			conflict()
			return
		}
	case "pause", "stop":
		if p.State == "preview" || (in.Action == "pause" && (p.State == "paused" || p.State == "review")) {
			conflict()
			return
		}
		if in.Action == "pause" {
			transition("paused", panelBlocker(p))
		} else {
			transition("stopped", "")
		}
		return
	case "check", "handoff":
		if p.State == "preview" || p.State == "review" || p.Reason == "restored" || (in.Action == "handoff" && (p.State != "verified" || p.Mode != "follow")) {
			conflict()
			return
		}
		if p.Mode != "observe" && panelBlocker(p) == "" && !in.SameOrigin {
			invalid()
			return
		}
	default:
		invalid()
		return
	}
	if p.Mode != "observe" && (in.Action == "confirm" || in.Action == "handoff") && !in.Acknowledge {
		writeError(w, 422, "panel_plan_ack", "Confirm the affected sites and renewal responsibility first.")
		return
	}
	changed := func() {
		if p.ID != "" && p.State != "preview" {
			transition("review", "changed")
		} else {
			conflict()
		}
	}
	access, err := s.store.PanelAccess(ctx, p.Panel, 0)
	origin, keyVersion := access.Origin, access.Generation
	if err != nil {
		conflict()
		return
	}
	if p.ID != "" && (p.KeyVersion != keyVersion || p.Origin != origin) {
		changed()
		return
	}
	p.Origin, p.KeyVersion = origin, keyVersion
	key, err := s.box.Open("panel", actor(r).ID+":"+p.Panel+":"+origin, access.Ciphertext)
	if err != nil {
		conflict()
		return
	}
	defer clear(key)
	readCtx, finish := context.WithTimeout(ctx, 45*time.Second)
	snap, failed := s.readPanel(readCtx, origin, key, access.Nodes)
	finish()
	if failed != "" {
		if p.ID != "" && p.State != "preview" {
			transition("review", "read")
			return
		}
		panelReadError(w, failed)
		return
	}
	current := p
	current.Scope = store.ScopeForSite(snap, p.SiteID)
	if current.Scope.Site.ID == 0 {
		changed()
		return
	}
	if p.Mode != "observe" {
		if issue := s.panelTarget(ctx, &current); issue != "" {
			if p.ID != "" {
				changed()
				return
			}
			messages := map[string]string{
				"site":     "Only independent, running HTTPS sites on port 443 with concrete names are supported.",
				"source":   "Check the original certificate, sharing, issuance and renewal settings. Observation is still available.",
				"external": "Node sync, directory distribution or scripts require observation only.",
				"coverage": "Choose a valid certificate covering all HTTPS names after issuance or renewal finishes.",
				"renew":    "Enable automatic CertFlow renewal before requesting managed mode.",
			}
			writeError(w, 422, "panel_plan_"+issue, messages[issue])
			return
		}
	}
	current.Scope.PanelVersion = p.Scope.PanelVersion
	if p.Mode != "observe" && (p.Scope.HTTPS != nil || (in.Action == "preview" && s.panelWriteIDs[p.Panel])) {
		cfg, version, err := onepanel.ReadHTTPS(ctx, s.panelClientTransport(), origin, key, p.SiteID, *current.Scope.Source)
		current.Scope.PanelVersion = version
		if err == nil {
			current.Scope.HTTPS = &cfg
		}
	}
	if in.Action == "preview" {
		preview, err := s.store.PreviewPanel(ctx, current)
		if err != nil {
			conflict()
			return
		}
		preview.Writable = preview.Scope.HTTPS != nil
		preview.Reason = panelBlocker(preview)
		writeJSON(w, 200, preview)
		return
	}
	if p.Version != current.Version || !reflect.DeepEqual(p.Scope, current.Scope) {
		changed()
		return
	}
	if p.Mode == "observe" {
		transition("observing", "")
		return
	}
	if blocker := panelBlocker(p); in.Action == "confirm" || blocker != "" {
		transition("pending", blocker)
		return
	}
	probeCtx, done := context.WithTimeout(ctx, 12*time.Second)
	reason := ""
	if p.Delivery != nil && p.Delivery.Result == "applied" {
		if !s.samplePanel(probeCtx, &p, p.Scope.Target.Fingerprint) {
			reason = "origin"
		}
	} else {
		reason = s.verifyPanelOrigin(probeCtx, p)
	}
	done()
	if reason != "" {
		transition("pending", reason)
		return
	}
	if in.Action == "handoff" || p.State == "acknowledged" {
		transition("acknowledged", "")
		return
	}
	transition("verified", "")
}
