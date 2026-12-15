package store

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"testing"
)

func testSiteChecks(t *testing.T, s *Store, ctx context.Context, cert, target string) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string) { t.Helper(); _, err := s.pool.Exec(ctx, sql); check(err) }
	count := func(query string, want int) {
		t.Helper()
		var n int
		check(s.pool.QueryRow(ctx, "SELECT count(*) FROM "+query).Scan(&n))
		if n != want {
			t.Fatalf("%s: got %d want %d", query, n, want)
		}
	}
	if err := s.RequestSiteCheck(WithActor(ctx, Actor{ID: id.New(), Role: "user"}), cert, target, "direct"); err == nil {
		t.Fatal("wrong owner")
	}
	check(s.RequestSiteCheck(ctx, cert, target, "direct"))
	for range 10 {
		check(s.RequestSiteCheck(ctx, cert, target, ""))
	}
	count("site_checks", 1)
	type result struct {
		c   SiteCheck
		err error
	}
	done := make(chan result, 2)
	for range 2 {
		go func() { c, err := s.ClaimSiteCheck(ctx); done <- result{c, err} }()
	}
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	check(a.err)
	if !errors.Is(b.err, pgx.ErrNoRows) {
		t.Fatal("duplicate claim")
	}
	partial := SiteReport{Binding: "verified", Origin: Layer{Status: "partial", Matched: 6, Total: 7}, Public: Layer{Status: "verified", Matched: 1, Total: 1}}
	check(s.CompleteSiteCheck(ctx, a.c, partial))
	count("certificate_incidents", 0)
	snapshot, err := s.Workspace(ctx, WorkspaceQuery{Page: 1})
	check(err)
	found := false
	for _, site := range snapshot.Data[0].Sites {
		if site.ID == target && site.Verification == "partial" && site.Check.Report.Origin.Matched == 6 {
			found = true
		}
	}
	if !found {
		t.Fatal("missing partial result")
	}
	exec("UPDATE site_check_plans SET since=now()-interval '16 minutes',next_check=now()")
	check(s.ScheduleChecks(ctx))
	claim := func() SiteCheck { t.Helper(); c, err := s.ClaimSiteCheck(ctx); check(err); return c }
	check(s.CompleteSiteCheck(ctx, claim(), partial))
	check(s.RequestSiteCheck(ctx, cert, target, ""))
	check(s.CompleteSiteCheck(ctx, claim(), partial))
	count("realtime_events WHERE payload->>'kind'='verification' AND status='failed'", 1)
	full := partial
	full.Origin = Layer{Status: "verified", Total: 7, Matched: 7}
	check(s.RequestSiteCheck(ctx, cert, target, ""))
	check(s.CompleteSiteCheck(ctx, claim(), full))
	count("realtime_events WHERE payload->>'kind'='verification' AND status='recovered'", 1)
	check(s.RequestSiteCheck(ctx, cert, target, ""))
	old := claim()
	exec("UPDATE deployment_targets SET config_version=config_version+1")
	check(s.CompleteSiteCheck(ctx, old, partial))
	count("site_checks WHERE superseded", 1)
	current := claim()
	exec("UPDATE site_checks SET lease_until=now()-interval '1 minute' WHERE completed_at IS NULL")
	replacement := claim()
	if !errors.Is(s.CompleteSiteCheck(ctx, current, partial), pgx.ErrNoRows) {
		t.Fatal("expired lease accepted")
	}
	check(s.CompleteSiteCheck(ctx, replacement, full))
	check(s.RequestSiteCheck(ctx, cert, target, ""))
	prior := claim()
	exec("UPDATE certificates SET current_certificate_version_id=NULL")
	check(s.CompleteSiteCheck(ctx, prior, partial))
	count("site_checks WHERE superseded", 2)
	_, err = s.pool.Exec(ctx, "UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", prior.Version, cert)
	check(err)
	check(s.ScheduleChecks(ctx))
	check(s.CompleteSiteCheck(ctx, claim(), full))
	count("jobs WHERE status='queued'", 0)
	check(s.RequestSiteCheck(ctx, cert, target, "off"))
}
