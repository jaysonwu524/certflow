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

func TestCertificateLifecycle(t *testing.T) {
	dsn := testdb.Schema(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, account, dns, cloud, cred := id.New(), id.New(), id.New(), id.New(), id.New()
	ctx := WithActor(context.Background(), Actor{ID: owner, Role: "user"})
	s, err := New(ctx, dsn)
	check(err)
	defer s.Close()
	check(s.Migrate(ctx, dsn))
	exec := func(sql string, args ...any) { t.Helper(); _, err := s.pool.Exec(ctx, sql, args...); check(err) }
	exec(`INSERT INTO users(id,email,password_hash,role) VALUES($1,'qa@example.org','unused','user')`, owner)
	exec(`INSERT INTO acme_accounts(id,name,directory_url,email,private_key_ciphertext,private_key_algorithm,status,owner_user_id)
 VALUES($1,'issuer','','','x','ecdsa_p256','active',$2)`, account, owner)
	exec(`INSERT INTO cloud_credentials(id,name,provider,credential_hint,status,owner_user_id) VALUES($1,'cloud','aliyun','','active',$2)`, cloud, owner)
	exec(`INSERT INTO cloud_credential_versions(id,cloud_credential_id,credentials_ciphertext,credential_hint,version) VALUES($1,$2,'x','',1)`, cred, cloud)
	exec(`UPDATE cloud_credentials SET current_version_id=$1`, cred)
	exec(`INSERT INTO dns_accounts(id,name,provider,cloud_credential_id,status,allowed_zones,verified_credential_version_id,owner_user_id)
 VALUES($1,'dns','aliyun',$2,'active','{example.org}',$3,$4)`, dns, cloud, cred, owner)
	sites := []string{id.New(), id.New()}
	for _, site := range sites {
		check(s.CreateDeploymentTarget(ctx, site, domain.CreateDeploymentTargetInput{Name: site, CloudCredentialID: cloud, ListenerID: site, Hostname: "example.org"}, "HTTPS"))
	}
	input := domain.CreateCertificateInput{Name: "example.org", Domains: []string{"example.org"}, AcmeAccountID: account, DefaultDNSAccountID: dns, KeyAlgorithm: "ecdsa_p256", RenewBeforeDays: 30, ValidationMode: "auto", AutoRenew: true, DeploymentTargetIDs: []string{sites[0], id.New()}}
	input.RequestID = id.New()
	if _, err = s.CreateCertificate(ctx, input); !errors.Is(err, ErrSiteUnavailable) {
		t.Fatalf("invalid target: %v", err)
	}
	input.DeploymentTargetIDs = sites
	// The failed bind must release the key. Racing retries must share one order.
	type submitted struct {
		id  string
		err error
	}
	results := make(chan submitted, 2)
	for range 2 {
		go func() { cert, err := s.CreateCertificate(ctx, input); results <- submitted{cert, err} }()
	}
	first, second := <-results, <-results
	check(first.err)
	check(second.err)
	cert := first.id
	if cert == "" || cert != second.id {
		t.Fatal("concurrent submission created different orders")
	}
	relations, err := s.GetCertificateRelations(ctx, cert)
	check(err)
	if len(relations.Automations) != 1 || len(relations.Deployments) != 2 {
		t.Fatalf("incomplete setup: %+v", relations)
	}
	if _, err := s.QueueAutomationRun(ctx, relations.Automations[0].ID); !errors.Is(err, ErrAutomationRunInProgress) {
		t.Fatalf("manual renewal overlapped initial order: %v", err)
	}
	target, err := s.GetDeploymentTarget(ctx, sites[0])
	check(err)
	if !target.ListenerBound {
		t.Fatal("bound site still selectable")
	}
	conflict := domain.CreateAutomationTaskInput{Name: "conflict", CertificateID: cert, Enabled: true, IntervalMinutes: 60, ActionType: "deploy_alb", DeploymentTargetIDs: sites[:1]}
	if err := s.CreateAutomationTask(ctx, id.New(), conflict); !errors.Is(err, ErrSiteUnavailable) {
		t.Fatalf("legacy conflict: %v", err)
	}
	conflict.Enabled = false
	paused := id.New()
	check(s.CreateAutomationTask(ctx, paused, conflict))
	conflict.Enabled = true
	if err := s.UpdateAutomationTask(ctx, paused, conflict); !errors.Is(err, ErrSiteUnavailable) {
		t.Fatalf("reactivation conflict: %v", err)
	}
	check(s.DeleteAutomationTask(ctx, paused))
	if err := s.CreateCertificateDeployment(ctx, id.New(), domain.CreateCertificateDeploymentInput{CertificateID: cert, TargetID: sites[0]}); !errors.Is(err, ErrSiteUnavailable) {
		t.Fatalf("direct conflict: %v", err)
	}
	if err := s.UpdateDeploymentTarget(ctx, sites[0], domain.CreateDeploymentTargetInput{Name: "renamed", CloudCredentialID: cloud, ListenerID: sites[1]}, "HTTPS"); !errors.Is(err, ErrSiteUnavailable) {
		t.Fatalf("retarget conflict: %v", err)
	}
	claim := func(kind string) *ClaimedJob {
		t.Helper()
		job, err := s.ClaimJob(ctx, "test-worker", time.Minute)
		check(err)
		if job == nil || job.Kind != kind || job.CertificateID != cert {
			t.Fatalf("expected %s, got %+v", kind, job)
		}
		return job
	}
	complete := func(job *ClaimedJob) { t.Helper(); check(s.CompleteJob(ctx, *job, "test-worker")) }
	issue := func(job *ClaimedJob, days int) string {
		t.Helper()
		v := id.New()
		check(s.SaveCertificateVersion(ctx, CertificateVersionMaterial{ID: v, CertificateID: cert, ExecutionID: job.ExecutionID, CertificateCiphertext: []byte("x"), ChainCiphertext: []byte("x"), PrivateKeyCiphertext: []byte("x"), Fingerprint: v, NotBefore: time.Now(), NotAfter: time.Now().AddDate(0, 0, days)}))
		complete(job)
		if job.Kind == "renew" {
			site, err := s.GetDeploymentTarget(ctx, sites[0])
			check(err)
			if site.SyncStatus != "queued" || site.Verification != "" || site.CheckedAt != nil || site.InstalledUntil == nil {
				t.Fatalf("new version inherited previous check: %+v", site)
			}
		}
		seen := map[string]bool{}
		for range sites {
			d := claim("deploy")
			if d.CertificateVersionID != v || seen[d.DeploymentTargetID] {
				t.Fatalf("wrong delivery: %+v", d)
			}
			seen[d.DeploymentTargetID] = true
			cfg, err := s.LoadDeploymentConfiguration(ctx, "", cert, d.DeploymentTargetID)
			check(err)
			check(s.MarkDeploymentSucceeded(ctx, cfg, "cloud-id", "verified"))
			complete(d)
		}
		return v
	}
	v := issue(claim("issue"), 60)
	t.Run("read only verification", func(t *testing.T) { testSiteChecks(t, s, ctx, cert, sites[0]) })
	scan := func(want int) {
		t.Helper()
		exec("UPDATE automation_tasks SET next_run_at=now()")
		n, err := s.QueueDueAutomationTasks(ctx)
		check(err)
		if n != want {
			t.Fatalf("queued %d, want %d", n, want)
		}
	}
	scan(0)
	exec("UPDATE certificate_versions SET not_after=now()+interval '10 days'")
	scan(1)
	scan(0)
	renew := claim("renew")
	if renew.CertificateVersionID != v || renew.AutomationTaskID != relations.Automations[0].ID || renew.AutomationRunID == "" {
		t.Fatal("renewal lost its run or version")
	}
	newVersion := issue(renew, 90)
	relations, err = s.GetCertificateRelations(ctx, cert)
	check(err)
	for _, site := range relations.Deployments {
		if site.Fingerprint != newVersion || site.Verification != "verified" || site.VerifiedAt == nil {
			t.Fatalf("incorrect status: %+v", site)
		}
	}
	check(s.ChangeLifecycle(ctx, cert, "sync", sites[1]))
	if !errors.Is(s.ChangeLifecycle(ctx, cert, "sync", sites[1]), ErrAutomationRunInProgress) {
		t.Fatal("duplicate sync accepted")
	}
	complete(claim("deploy"))
	check(s.ChangeLifecycle(ctx, cert, "detach", sites[1]))
	check(s.ChangeLifecycle(ctx, cert, "attach", sites[1]))
	complete(claim("deploy"))
	check(s.ChangeLifecycle(ctx, cert, "disable", ""))
	check(s.ChangeLifecycle(ctx, cert, "enable", ""))
	relations, err = s.GetCertificateRelations(ctx, cert)
	check(err)
	if len(relations.Automations) != 1 || !relations.Automations[0].Enabled {
		t.Fatal("renewal was not reused")
	}

	// Simulate an existing multi-target policy with a standalone target.
	check(s.ChangeLifecycle(ctx, cert, "detach", sites[0]))
	legacy := id.New()
	check(s.CreateAutomationTask(ctx, legacy, domain.CreateAutomationTaskInput{
		Name: "legacy", CertificateID: cert, ActionType: "deploy_alb", DeploymentTargetIDs: sites[:1], Enabled: true, IntervalMinutes: 1440,
	}))
	list, err := s.ListCertificates(ctx)
	check(err)
	if len(list) != 1 || list[0].SiteCount != 2 || !list[0].AutoRenew {
		t.Fatalf("legacy bindings not visible: %+v", list)
	}
	exec("UPDATE certificate_versions SET not_after=now()+interval '1 day'")
	snapshot, err := s.Workspace(ctx, WorkspaceQuery{Search: sites[0], Filter: "expiring", Page: 1})
	check(err)
	if snapshot.Counts.Expiring != 1 || len(snapshot.Data) != 1 || snapshot.Data[0].NextCheck == nil ||
		len(snapshot.Data[0].Sites) != 2 || snapshot.Data[0].RenewBeforeDays != 30 ||
		snapshot.Data[0].Sites[0].Advanced == snapshot.Data[0].Sites[1].Advanced {
		t.Fatalf("incomplete workspace: %+v", snapshot)
	}
	exec("UPDATE automation_tasks SET next_run_at=now()")
	exec("ALTER TABLE jobs ADD CONSTRAINT force_renew_error CHECK(kind!='renew') NOT VALID")
	n, err := s.QueueDueAutomationTasks(ctx)
	if err == nil || n != 1 {
		t.Fatalf("failure must not suppress delivery: n=%d err=%v", n, err)
	}
	exec("ALTER TABLE jobs DROP CONSTRAINT force_renew_error")
	delivery := claim("deploy")
	if delivery.AutomationTaskID != legacy || delivery.CertificateVersionID != newVersion {
		t.Fatalf("incorrect legacy task: %+v", delivery)
	}
	complete(delivery)
	// Older installations may contain both direct and scheduled links to the same site.
	exec("INSERT INTO automation_task_targets(automation_task_id,deployment_target_id,position) VALUES($1,$2,2)", legacy, sites[1])
	check(s.ChangeLifecycle(ctx, cert, "pause", sites[1]))
	exec("UPDATE automation_tasks SET next_run_at=now() WHERE id=$1", legacy)
	n, err = s.queueDueDeliveryAutomationTasks(ctx)
	check(err)
	if n != 1 {
		t.Fatalf("paused site stopped its sibling: %d", n)
	}
	sibling := claim("deploy")
	if sibling.DeploymentTargetID != sites[0] {
		t.Fatal("queued paused site")
	}
	if !errors.Is(s.ChangeLifecycle(ctx, cert, "pause", sites[0]), ErrAutomationRunInProgress) {
		t.Fatal("paused during deployment")
	}
	complete(sibling)
	if n, err := s.QueuedJobCount(ctx); err != nil || n != 0 {
		t.Fatalf("extra jobs: %d %v", n, err)
	}
	check(s.ChangeLifecycle(ctx, cert, "resume", sites[1]))
	_, err = s.QueueAutomationRun(ctx, legacy)
	check(err)
	seen := map[string]bool{}
	for range sites {
		job := claim("deploy")
		seen[job.DeploymentTargetID] = true
		complete(job)
	}
	if len(seen) != 2 {
		t.Fatal("restored task did not deliver both sites")
	}
	exec("DELETE FROM automation_task_targets WHERE automation_task_id=$1 AND deployment_target_id=$2", legacy, sites[1])
	check(s.ChangeLifecycle(ctx, cert, "detach", sites[0]))
	scan(1)
	exec("UPDATE jobs SET status='waiting_user' WHERE kind='renew' AND status='queued'")
	scan(0)

	exec("UPDATE jobs SET status='cancelled' WHERE status='waiting_user'")
	scan(1)
	retry := claim("renew")
	delay := time.Minute
	_, err = s.FailJob(ctx, *retry, "test-worker", JobFailure{Code: "timeout", Message: "test"}, &delay)
	check(err)
	activity, err := s.WorkspaceActivity(ctx, cert, "", "")
	check(err)
	if len(activity) == 0 || activity[0].Status != "retry" {
		t.Fatalf("missing retry: %+v", activity)
	}
	foreign, err := s.WorkspaceActivity(WithActor(ctx, Actor{ID: id.New(), Role: "user"}), cert, "", activity[0].ID)
	check(err)
	if len(foreign) != 0 {
		t.Fatal("foreign job exposed")
	}
	check(s.ChangeLifecycle(ctx, cert, "disable", ""))
	current, err := s.GetCertificate(ctx, cert)
	check(err)
	if current.Status != "issued" || current.AutoRenew {
		t.Fatalf("cancelled retry left invalid certificate status: %+v", current)
	}
	if n, err := s.QueuedJobCount(ctx); err != nil || n != 0 {
		t.Fatalf("disabled renewal still queued: %d %v", n, err)
	}
	if err := s.DeleteCertificate(ctx, cert); !errors.Is(err, ErrResourceInUse) {
		t.Fatalf("deleted with linked site: %v", err)
	}
	manual := input
	manual.ValidationMode, manual.DefaultDNSAccountID, manual.AutoRenew = "manual", "", false
	check(s.ChangeLifecycle(ctx, cert, "enable", ""))
	check(s.UpdateCertificate(ctx, cert, manual))
	current, err = s.GetCertificate(ctx, cert)
	check(err)
	if current.AutoRenew || current.SiteCount != 1 || !errors.Is(s.ChangeLifecycle(ctx, cert, "enable", ""), ErrManualRenewal) {
		t.Fatal("switching to manual DNS lost the site or kept automatic renewal")
	}
	policy := domain.CreateAutomationTaskInput{Name: "manual-dns", CertificateID: cert, Enabled: true, IntervalMinutes: 60, ActionType: "renew_certificate"}
	if !errors.Is(s.CreateAutomationTask(ctx, id.New(), policy), ErrManualRenewal) || !errors.Is(s.UpdateAutomationTask(ctx, relations.Automations[0].ID, policy), ErrManualRenewal) {
		t.Fatal("advanced policy bypassed manual DNS restriction")
	}
	check(s.ChangeLifecycle(ctx, cert, "detach", sites[1]))
	check(s.DeleteCertificate(ctx, cert))
}

func TestMigrateV100Sites(t *testing.T) {
	ctx := context.Background()
	dsn := testdb.Schema(t)
	s, err := New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// v1.0.0 shipped migrations 001 through 023.
	files, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() >= "024" {
			break
		}
		sql, err := migrationsFS.ReadFile("migrations/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		exec(string(sql))
	}
	exec("CREATE TABLE schema_migrations(version bigint primary key,dirty boolean not null); INSERT INTO schema_migrations VALUES(23,false)")
	user, cert, cloud, task, manual, auto := id.New(), id.New(), id.New(), id.New(), id.New(), id.New()
	exec(`INSERT INTO users(id,email,password_hash,role) VALUES($1,'legacy@example.org','unused','user')`, user)
	exec(`INSERT INTO certificates(id,name,key_algorithm,challenge_type,status,owner_user_id) VALUES($1,'legacy','ecdsa_p256','dns_01','pending',$2)`, cert, user)
	exec(`INSERT INTO cloud_credentials(id,name,provider,credential_hint,status,owner_user_id) VALUES($1,'cloud','aliyun','','active',$2)`, cloud, user)
	for _, site := range []string{manual, auto} {
		exec(`INSERT INTO deployment_targets(id,name,type,cloud_credential_id,config,status,owner_user_id)
		 VALUES($1,$2,'aliyun_alb',$3,jsonb_build_object('listener_id',$2::text),'active',$4)`, site, site, cloud, user)
	}
	exec(`INSERT INTO certificate_deployments(id,certificate_id,deployment_target_id,auto_deploy,owner_user_id)
	 VALUES($1,$2,$3,false,$4)`, id.New(), cert, manual, user)
	exec(`INSERT INTO automation_tasks(id,name,certificate_id,action_type,interval_minutes,owner_user_id)
	 VALUES($1,'existing',$2,'deploy_alb',120,$3)`, task, cert, user)
	exec(`INSERT INTO automation_task_targets(automation_task_id,deployment_target_id) VALUES($1,$2)`, task, auto)
	inactive := id.New()
	exec(`INSERT INTO automation_tasks(id,name,certificate_id,action_type,interval_minutes,owner_user_id,enabled)
 VALUES($1,'paused',$2,'deploy_alb',360,$3,false)`, inactive, cert, user)
	exec(`INSERT INTO automation_task_targets(automation_task_id,deployment_target_id) VALUES($1,$2)`, inactive, manual)
	for range 2 {
		if err := s.Migrate(ctx, dsn); err != nil {
			t.Fatal(err)
		}
	}
	ctx = WithActor(ctx, Actor{ID: user, Role: "user"})
	report, err := s.CompatibilityReport(ctx)
	if err != nil || len(report) != 3 {
		t.Fatalf("legacy report: %+v %v", report, err)
	}
	expected := map[string]LegacyBinding{
		"":       {Cert: cert, Name: "legacy", Site: manual, Listener: manual, Enabled: true},
		task:     {Cert: cert, Name: "legacy", Site: auto, Listener: auto, Task: task, Minutes: 120, Enabled: true},
		inactive: {Cert: cert, Name: "legacy", Site: manual, Listener: manual, Task: inactive, Minutes: 360},
	}
	for _, link := range report {
		if link != expected[link.Task] {
			t.Fatalf("unexpected policy: %+v", link)
		}
		delete(expected, link.Task)
	}
	if len(expected) > 0 {
		t.Fatal(expected)
	}
	r, err := s.GetCertificateRelations(ctx, cert)
	if err != nil || len(r.Automations) != 2 || len(r.Deployments) != 2 {
		t.Fatalf("upgrade changed bindings: %+v %v", r, err)
	}
	for _, d := range r.Deployments {
		if d.AutoDeploy != (d.TargetID == auto) || d.Verification != "" {
			t.Fatalf("changed delivery policy: %+v", d)
		}
	}
	other := WithActor(ctx, Actor{ID: id.New(), Role: "user"})
	if foreign, err := s.CompatibilityReport(other); err != nil || len(foreign) > 0 {
		t.Fatal("foreign report visible", err)
	}
	if visible, err := s.ListCertificates(other); err != nil || len(visible) != 0 {
		t.Fatalf("owner isolation lost: %+v %v", visible, err)
	}
	exec(`INSERT INTO certificates(id,name,key_algorithm,challenge_type,status,owner_user_id)
 SELECT gen_random_uuid(),'extra-'||i,'ecdsa_p256','dns_01','failed',$1 FROM generate_series(1,21) i`, user)
	admin := WithActor(ctx, Actor{ID: id.New(), Role: "admin"})
	for _, scope := range []context.Context{other, WithOwnerScope(admin, actorID(admin))} {
		result, err := s.Workspace(scope, WorkspaceQuery{Page: 1, Selected: cert})
		if err != nil || result.Counts.All != 0 || len(result.Data) != 0 {
			t.Fatalf("workspace isolation: %+v %v", result, err)
		}
	}
	result, err := s.Workspace(admin, WorkspaceQuery{Page: 1, Selected: cert})
	if err != nil || result.Counts.All != 22 || result.Counts.Attention != 21 || result.Page != 2 || len(result.Data) != 2 || result.Data[1].ID != cert {
		t.Fatalf("selection across pages: %+v %v", result, err)
	}
	result, err = s.Workspace(ctx, WorkspaceQuery{Page: 1, Search: "LEGACY"})
	if err != nil || len(result.Data) != 1 || len(result.Data[0].Sites) != 2 {
		t.Fatalf("search: %+v %v", result, err)
	}
	if err := s.ChangeLifecycle(other, cert, "detach", auto); err == nil {
		t.Fatal("different owner detached site")
	}
}

func TestSiteCoverage(t *testing.T) {
	for host, want := range map[string]bool{"example.org": false, "api.EXAMPLE.org.": true, "x.api.example.org": false, "other.org": false} {
		if CoversSite([]string{"*.example.org"}, host) != want {
			t.Errorf("unexpected coverage for %s", host)
		}
	}
}
