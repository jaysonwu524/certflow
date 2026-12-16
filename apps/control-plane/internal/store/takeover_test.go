package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

func TestTakeoverReservations(t *testing.T) {
	ctx := context.Background()
	dsn := testdb.Schema(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := New(ctx, dsn)
	check(err)
	defer db.Close()
	check(db.Migrate(ctx, dsn))
	exec := func(q string, args ...any) { t.Helper(); _, err := db.pool.Exec(ctx, q, args...); check(err) }
	type candidate struct {
		owner context.Context
		inv   Inventory
		plan  TakeoverPlan
	}
	var candidates []candidate
	for _, first := range []string{"a", "b"} {
		user, issuer, cloud, version, dns := id.New(), id.New(), id.New(), id.New(), id.New()
		owner := WithActor(ctx, Actor{ID: user, Role: "user"})
		exec(`INSERT INTO users(id,email,password_hash,role) VALUES($1,$2,'unused','user')`, user, first+"@example.org")
		exec(`INSERT INTO acme_accounts(id,name,directory_url,email,private_key_ciphertext,private_key_algorithm,status,owner_user_id)
 VALUES($1,gen_random_uuid()::text,'','','x','ecdsa_p256','active',$2)`, issuer, user)
		exec(`INSERT INTO cloud_credentials(id,name,provider,credential_hint,status,owner_user_id) VALUES($1,gen_random_uuid()::text,'aliyun','','active',$2)`, cloud, user)
		exec(`INSERT INTO cloud_credential_versions(id,cloud_credential_id,credentials_ciphertext,credential_hint,version) VALUES($1,$2,'x','',1)`, version, cloud)
		exec(`UPDATE cloud_credentials SET current_version_id=$1 WHERE id=$2`, version, cloud)
		exec(`INSERT INTO dns_accounts(id,name,provider,cloud_credential_id,status,allowed_zones,verified_credential_version_id,owner_user_id)
 VALUES($1,gen_random_uuid()::text,'aliyun',$2,'active','{example.org}',$3,$4)`, dns, cloud, version, user)
		inv := Inventory{Region: "test", Account: "shared", Version: version, Complete: true, Entries: []Listener{{ID: first}, {ID: "shared"}}}
		check(db.SaveInventory(owner, cloud, inv))
		start := time.Now().Add(24 * time.Hour)
		spec := TakeoverSpec{Host: "example.org", Account: inv.Account, Region: inv.Region, Version: version, Credential: cloud, Mode: "window", Start: &start,
			Input: domain.CreateCertificateInput{Name: "new", Domains: []string{"example.org"}, AcmeAccountID: issuer, DefaultDNSAccountID: dns, KeyAlgorithm: "ecdsa_p256", RenewBeforeDays: 30, ValidationMode: "auto", AutoRenew: true}}
		for _, l := range inv.Entries {
			spec.Sites = append(spec.Sites, Baseline{Listener: l, Default: "800"})
		}
		p, err := db.PreviewTakeover(owner, spec)
		check(err)
		candidates = append(candidates, candidate{owner, inv, p})
	}
	commit := func(c candidate) error {
		_, err := db.CommitTakeover(c.owner, c.plan.ID, c.plan.Digest, false)
		return err
	}
	a, b := candidates[0], candidates[1]
	if plans, err := db.Plans(b.owner, a.plan.ID); err != nil || len(plans) != 0 {
		t.Fatalf("foreign plan visible: %v", err)
	}
	missing := a.inv
	missing.Entries = missing.Entries[:1]
	for i := 1; i <= 2; i++ {
		check(db.SaveInventory(a.owner, a.plan.Spec.Credential, missing))
		snapshot, err := db.Inventory(a.owner, a.plan.Spec.Credential, "test")
		check(err)
		if snapshot.Entries[1].Missing != i || !errors.Is(commit(a), ErrRecheck) {
			t.Fatal("missing listener was available")
		}
	}
	check(db.SaveInventory(a.owner, a.plan.Spec.Credential, a.inv))
	ch := make(chan error, 2)
	for _, c := range candidates {
		go func() { ch <- commit(c) }()
	}
	first, second := <-ch, <-ch
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrSiteUnavailable) {
		t.Fatalf("reservation: %v %v", first, second)
	}
	winner, loser := a, b
	if plans, err := db.Plans(a.owner, ""); err != nil {
		t.Fatal(err)
	} else if len(plans) == 0 {
		winner, loser = b, a
	}
	var count int
	check(db.pool.QueryRow(ctx, "SELECT count(*) FROM takeover_claims").Scan(&count))
	if count != 2 {
		t.Fatal("losing batch was partially reserved")
	}
	check(db.CancelTakeover(winner.owner, winner.plan.ID))
	rotated := id.New()
	exec(`INSERT INTO cloud_credential_versions(id,cloud_credential_id,credentials_ciphertext,credential_hint,version) VALUES($1,$2,'x','',2)`, rotated, loser.plan.Spec.Credential)
	exec("UPDATE cloud_credentials SET current_version_id=$1 WHERE id=$2", rotated, loser.plan.Spec.Credential)
	if !errors.Is(commit(loser), ErrRecheck) {
		t.Fatal("rotated version was accepted")
	}
	exec("UPDATE takeover_plans SET created_at=now()-interval '25 hours',expires_at=now()-interval '24 hours'")
	check(db.ExpireTakeoverPreviews(ctx))
	check(db.pool.QueryRow(ctx, "SELECT count(*) FROM takeover_plans WHERE state='cancelled'").Scan(&count))
	if count != 1 {
		t.Fatal("cancelled plan was purged")
	}
	if plans, err := db.Plans(loser.owner, loser.plan.ID); err != nil || len(plans) > 0 {
		t.Fatal("stale preview not purged")
	}
}
