package httpapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/alb"
	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
	"github.com/regenbio/certflow/apps/control-plane/internal/cas"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

type takeoverRequest struct {
	Action     string   `json:"action"`
	Credential string   `json:"credential"`
	Region     string   `json:"region"`
	Listeners  []string `json:"listeners"`
	Host       string   `json:"host"`
	Mode       string   `json:"mode"`
	Repair     bool     `json:"repair"`
	Acme       string   `json:"acme"`
	DNS        string   `json:"dns"`
	Name       string   `json:"name"`
	ID         string   `json:"id"`
	Digest     string   `json:"digest"`
}

var regionPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,49}$`)

func (s *Server) cloudRead(ctx context.Context, owner, credential string) (alb.Credentials, string, string, error) {
	var keys alb.Credentials
	m, err := s.store.LoadCloudCredentialMaterial(store.WithOwnerScope(ctx, owner), credential)
	if err != nil || m.Status != "active" || m.Provider != "aliyun" {
		return keys, "", "", store.ErrConfigurationUnavailable
	}
	payload, err := s.box.Open("cloud_credential_version", m.VersionID, m.CredentialsCiphertext)
	if err != nil || json.Unmarshal(payload, &keys) != nil {
		return keys, "", "", store.ErrConfigurationUnavailable
	}
	var caller struct {
		Account string `json:"AccountId"`
	}
	err = aliyunrpc.New(nil).Call(ctx, "https://sts.aliyuncs.com/", "2015-04-01", "GetCallerIdentity", keys, nil, &caller)
	if err != nil || caller.Account == "" {
		return keys, "", "", store.ErrConfigurationUnavailable
	}
	return keys, m.VersionID, caller.Account, nil
}

func (s *Server) discover(ctx context.Context, owner string, in takeoverRequest) (store.Inventory, error) {
	inv := store.Inventory{Region: in.Region}
	operation := "GetCallerIdentity"
	keys, version, account, err := s.cloudRead(ctx, owner, in.Credential)
	client := alb.New()
	if err == nil {
		operation = "ListLoadBalancers"
		var lbs []alb.LoadBalancer
		lbs, err = client.ListLoadBalancers(ctx, keys, in.Region)
		if err == nil {
			names := map[string]string{}
			for _, lb := range lbs {
				names[lb.ID] = lb.Name
			}
			operation = "ListListeners"
			var entries []alb.Listener
			entries, err = client.ListListeners(ctx, keys, in.Region, "")
			if err == nil {
				seen := map[string]bool{}
				for _, l := range entries {
					name, ok := names[l.LoadBalancerID]
					if !ok || l.ID == "" || seen[l.ID] {
						err = store.ErrRecheck
						break
					}
					seen[l.ID] = true
					if l.Protocol == "HTTPS" || l.Protocol == "QUIC" {
						inv.Entries = append(inv.Entries, store.Listener{ID: l.ID, Balancer: l.LoadBalancerID, Name: name, Port: l.Port, Status: l.Status, Protocol: l.Protocol})
					}
				}
			}
		}
	}
	inv.Complete = err == nil
	inv.Account = account
	inv.Version = version
	if persistErr := s.store.SaveInventory(ctx, in.Credential, inv); persistErr != nil {
		return inv, persistErr
	}
	saved, readErr := s.store.Inventory(ctx, in.Credential, in.Region)
	if err != nil {
		saved.Complete = false
		saved.FailedRead = operation
	}
	return saved, readErr
}

func readBaseline(ctx context.Context, keys alb.Credentials, region string, l store.Listener) (store.Baseline, error) {
	b := store.Baseline{Listener: l}
	live, err := alb.New().ReadListener(ctx, keys, region, l.ID)
	if err != nil || live.LoadBalancerID != l.Balancer || live.Protocol != l.Protocol || live.Port != l.Port {
		return b, store.ErrRecheck
	}
	b.Status = live.Status
	for _, item := range live.Certificates {
		if item.Default {
			if b.Default != "" {
				return b, store.ErrRecheck
			}
			b.Default = item.ID
		}
	}
	if b.Default == "" {
		return b, store.ErrRecheck
	}
	meta, err := cas.New().Metadata(ctx, keys, b.Default)
	if err != nil {
		return b, nil
	}
	for _, fp := range []string{meta.SHA256, meta.Fingerprint} {
		normalized := strings.ToLower(strings.ReplaceAll(fp, ":", ""))
		if _, err := hex.DecodeString(normalized); err == nil && len(normalized) == 64 {
			b.Fingerprint = normalized
			break
		}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if stamp, err := time.ParseInLocation(layout, meta.EndDate, time.FixedZone("CST", 8*3600)); err == nil {
			stamp = stamp.UTC()
			b.Until = &stamp
			break
		}
	}
	for _, raw := range strings.FieldsFunc(meta.Sans, func(c rune) bool { return c == ',' || c == ';' || c == ' ' || c == '\n' }) {
		name := strings.TrimSuffix(strings.ToLower(raw), ".")
		if !validSiteHostname(strings.TrimPrefix(name, "*.")) {
			b.Domains = nil
			return b, nil
		}
		b.Domains = append(b.Domains, name)
	}
	slices.Sort(b.Domains)
	b.Domains = slices.Compact(b.Domains)
	return b, nil
}

func (s *Server) preview(ctx context.Context, owner string, in takeoverRequest) (store.TakeoverPlan, error) {
	var empty store.TakeoverPlan
	inv, err := s.store.Inventory(ctx, in.Credential, in.Region)
	if err != nil || !inv.Complete || len(in.Listeners) == 0 {
		return empty, store.ErrRecheck
	}
	keys, version, account, err := s.cloudRead(ctx, owner, in.Credential)
	if err != nil || version != inv.Version || account != inv.Account {
		return empty, store.ErrRecheck
	}
	spec := store.TakeoverSpec{Credential: in.Credential, Version: version, Account: account, Region: in.Region, Mode: in.Mode, Host: strings.ToLower(strings.TrimSpace(in.Host)), Repair: in.Repair}
	slices.Sort(in.Listeners)
	var domains []string
	var earliest *time.Time
	for _, listener := range slices.Compact(in.Listeners) {
		i := slices.IndexFunc(inv.Entries, func(l store.Listener) bool { return l.ID == listener })
		if i < 0 || inv.Entries[i].Missing != 0 {
			return empty, store.ErrRecheck
		}
		l := inv.Entries[i]
		if l.Occupied && in.Mode != "observe" {
			return empty, store.ErrSiteUnavailable
		}
		b, err := readBaseline(ctx, keys, in.Region, l)
		if err != nil {
			return empty, err
		}
		if in.Mode != "observe" {
			if !strings.EqualFold(b.Status, "Running") && !strings.EqualFold(b.Status, "Active") || b.Protocol != "HTTPS" || b.Port != 443 || b.Fingerprint == "" || b.Until == nil || len(b.Domains) == 0 {
				return empty, store.ErrRecheck
			}
			if earliest == nil || earliest.After(*b.Until) {
				earliest = b.Until
			}
			if !store.CoversSite(b.Domains, spec.Host) {
				return empty, store.ErrSiteUnavailable
			}
		}
		spec.Sites = append(spec.Sites, b)
		domains = append(domains, b.Domains...)
	}
	slices.Sort(domains)
	domains = slices.Compact(domains)
	// Preserve the full union of SANs. Only omit names already covered by a
	// single-level wildcard. A wildcard never covers its parent domain.
	names := []string{}
	for _, d := range domains {
		_, parent, _ := strings.Cut(d, ".")
		if strings.HasPrefix(d, "*.") || !slices.Contains(domains, "*."+parent) {
			names = append(names, d)
		}
	}
	spec.Input.Domains = names
	if spec.Mode == "observe" {
		spec.Repair = false
		first := spec.Sites[0].Fingerprint
		if first != "" && !slices.ContainsFunc(spec.Sites, func(b store.Baseline) bool { return b.Fingerprint != first }) {
			spec.Reuse, err = s.store.Reusable(ctx, first)
			if err != nil {
				return empty, err
			}
		}
		return s.store.PreviewTakeover(ctx, spec)
	}
	if !validSiteHostname(spec.Host) {
		return empty, store.ErrRecheck
	}
	switch in.Mode {
	case "reuse":
		for _, b := range spec.Sites {
			if b.Fingerprint != spec.Sites[0].Fingerprint {
				return empty, store.ErrRecheck
			}
		}
		spec.Reuse, err = s.store.Reusable(ctx, spec.Sites[0].Fingerprint)
		if err != nil || spec.Reuse == "" {
			return empty, store.ErrRecheck
		}
	case "window", "now":
		if in.Mode == "window" {
			start := earliest.Add(-30 * 24 * time.Hour)
			if !start.After(time.Now()) {
				return empty, store.ErrRecheck
			}
			spec.Start = &start
		}
		spec.Input = domain.CreateCertificateInput{Name: strings.TrimSpace(in.Name), Domains: names, AcmeAccountID: in.Acme, DefaultDNSAccountID: in.DNS, KeyAlgorithm: "ecdsa_p256", RenewBeforeDays: 30, AutoRenew: true, ValidationMode: "auto"}
		if err = validateCertificate(spec.Input); err != nil {
			return empty, store.ErrRecheck
		}
	default:
		return empty, store.ErrRecheck
	}
	return s.store.PreviewTakeover(ctx, spec)
}

func (s *Server) recheck(ctx context.Context, p store.TakeoverPlan) error {
	spec := p.Spec
	keys, version, account, err := s.cloudRead(ctx, p.Owner, spec.Credential)
	if err != nil || version != spec.Version || account != spec.Account {
		return store.ErrRecheck
	}
	for _, before := range spec.Sites {
		now, err := readBaseline(ctx, keys, spec.Region, before.Listener)
		if err != nil || !before.Same(now) {
			return store.ErrRecheck
		}
	}
	return nil
}

func (s *Server) takeover(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	owner := actor(r).ID
	var in takeoverRequest
	if !decodeBody(w, r, &in) {
		return
	}
	var result any
	var err error
	switch in.Action {
	case "discover", "preview":
		if !regionPattern.MatchString(in.Region) || in.Credential == "" {
			err = store.ErrRecheck
			break
		}
		if in.Action == "discover" {
			var scan store.Inventory
			scan, err = s.discover(ctx, owner, in)
			if errors.Is(err, pgx.ErrNoRows) && scan.FailedRead != "" {
				writeError(w, 422, "takeover_discovery_"+scan.FailedRead, "Check cloud access and retry "+scan.FailedRead)
				return
			}
			result = scan
		} else {
			result, err = s.preview(ctx, owner, in)
		}
	case "confirm":
		var plans []store.TakeoverPlan
		plans, err = s.store.Plans(ctx, in.ID)
		if err != nil || in.ID == "" || len(plans) != 1 || plans[0].Digest != in.Digest {
			err = store.ErrRecheck
			break
		}
		p := plans[0]
		if p.State != "preview" {
			result = p
			break
		}
		if time.Now().After(p.Expires) {
			err = store.ErrRecheck
			break
		}
		if err = s.recheck(ctx, p); err == nil {
			result, err = s.store.CommitTakeover(ctx, p.ID, p.Digest, false)
		}
	case "cancel":
		err = s.store.CancelTakeover(ctx, in.ID)
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	default:
		err = store.ErrRecheck
	}
	switch {
	case err == nil:
		writeJSON(w, 200, result)
	case errors.Is(err, store.ErrSiteUnavailable):
		writeError(w, 409, "takeover_occupied", "Check listener occupancy and hostname coverage")
	case errors.Is(err, store.ErrDNSZoneNotAllowed):
		writeError(w, 422, "certificate_dns_zone_not_allowed", "DNS account does not cover every domain")
	case errors.Is(err, store.ErrCertificateNameExists):
		writeError(w, 409, "certificate_name_exists", "Choose a different certificate name")
	case errors.Is(err, store.ErrConfigurationUnavailable):
		writeError(w, 422, "certificate_configuration_unavailable", "Check verified accounts")
	case errors.Is(err, pgx.ErrNoRows) && in.Action == "discover":
		writeError(w, 422, "takeover_discovery", "Check read permissions for STS, ALB and certificate metadata")
	case errors.Is(err, pgx.ErrNoRows) || errors.Is(err, store.ErrRecheck):
		writeError(w, 409, "takeover_recheck", "Incomplete or changed evidence. Refresh and review the plan.")
	default:
		writeError(w, 500, "takeover_failed", "Could not process the plan")
	}
}

func (s *Server) takeoverPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.store.Plans(r.Context(), "")
	if err != nil {
		writeError(w, 500, "takeover_failed", "Unable to load plans")
		return
	}
	legacy, err := s.store.CompatibilityReport(r.Context())
	if err != nil {
		writeError(w, 500, "takeover_failed", "Unable to read bindings")
		return
	}
	writeJSON(w, 200, map[string]any{"data": plans, "legacy": legacy})
}

func (s *Server) RunTakeovers(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := s.store.ExpireTakeoverPreviews(ctx); err != nil && ctx.Err() == nil {
			logger.Error("expire takeover previews", "error", err)
		}
		for ctx.Err() == nil {
			p, err := s.store.DueTakeover(ctx)
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				logger.Error("load due takeovers", "error", err)
				break
			}
			if err = s.advance(ctx, p); err != nil && ctx.Err() == nil {
				logger.Error("advance takeover", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) advance(ctx context.Context, p store.TakeoverPlan) error {
	owned := store.WithActor(ctx, store.Actor{ID: p.Owner, Role: "user"})
	if err := s.recheck(owned, p); err == nil {
		if _, err = s.store.CommitTakeover(owned, p.ID, p.Digest, true); err == nil {
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.store.ReviewTakeover(owned, p.ID)
}
