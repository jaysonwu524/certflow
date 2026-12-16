package store

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

// v1.1.2 shipped 001..027. Use a disposable schema so CI needs no CREATEDB.
func TestUpgradeV112(t *testing.T) {
	dsn := testdb.Schema(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, cert, version, cloud, cred := id.New(), id.New(), id.New(), id.New(), id.New()
	ctx := WithActor(t.Context(), Actor{ID: owner, Role: "user"})
	s, err := New(ctx, dsn)
	check(err)
	defer s.Close()
	run := func(query string, args ...any) { t.Helper(); _, err := s.pool.Exec(ctx, query, args...); check(err) }
	files, err := migrationsFS.ReadDir("migrations")
	check(err)
	for _, file := range files {
		if file.Name() >= "028" {
			break
		}
		raw, err := migrationsFS.ReadFile("migrations/" + file.Name())
		check(err)
		run(string(raw))
	}
	run("CREATE TABLE schema_migrations(version bigint primary key,dirty boolean not null); INSERT INTO schema_migrations VALUES(27,false)")
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	seal := func(kind, key, value string) []byte {
		data, err := box.Seal(kind, key, []byte(value))
		check(err)
		return data
	}
	run("INSERT INTO users(id,email,password_hash,role) VALUES($1,'upgrade@example.test','unused','user')", owner)
	run("INSERT INTO cloud_credentials(id,name,provider,credential_hint,status,owner_user_id) VALUES($1,'cloud','aliyun','','active',$2)", cloud, owner)
	run("INSERT INTO cloud_credential_versions(id,cloud_credential_id,credentials_ciphertext,credential_hint,version) VALUES($1,$2,$3,'',1)", cred, cloud, seal("cloud_credential_version", cred, "cloud"))
	run("UPDATE cloud_credentials SET current_version_id=$1", cred)
	run("INSERT INTO certificates(id,name,key_algorithm,challenge_type,status,owner_user_id) VALUES($1,'upgrade','ecdsa_p256','dns_01','issued',$2)", cert, owner)
	run(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
 VALUES($1,$2,'1','fingerprint',$3,$4,$5,now()-interval '1 day',now()+interval '30 days')`, version, cert, seal("certificate_version", version, "leaf"), seal("certificate_version", version, "key"), seal("certificate_version", version, "chain"))
	run("UPDATE certificates SET current_certificate_version_id=$1", version)
	for _, name := range []string{"auto", "manual", "legacy", "paused"} {
		target := id.New()
		run(`INSERT INTO deployment_targets(id,name,type,cloud_credential_id,config,status,owner_user_id)
    VALUES($1,$2,'aliyun_alb',$3,jsonb_build_object('listener_id',$2::text),'active',$4)`, target, name, cloud, owner)
		if name == "auto" || name == "manual" {
			run("INSERT INTO certificate_deployments(id,certificate_id,deployment_target_id,auto_deploy,owner_user_id) VALUES(gen_random_uuid(),$1,$2,$3,$4)", cert, target, name == "auto", owner)
			continue
		}
		task := id.New()
		run("INSERT INTO automation_tasks(id,name,certificate_id,action_type,interval_minutes,owner_user_id,enabled) VALUES($1,$2,$3,'deploy_alb',360,$4,$5)", task, name, cert, owner, name != "paused")
		run("INSERT INTO automation_task_targets(automation_task_id,deployment_target_id) VALUES($1,$2)", task, target)
	}
	verify := func(want int) {
		t.Helper()
		var valid bool
		check(s.pool.QueryRow(ctx, `SELECT version=$1 AND NOT dirty AND NOT EXISTS(SELECT FROM jobs)
    AND (SELECT count(*) FROM certificate_site_links)=3
    AND (SELECT count(*) FROM certificate_site_links l JOIN deployment_targets t ON t.id=l.deployment_target_id
    WHERE l.auto_deploy AND t.name IN ('auto','legacy'))=2
    AND EXISTS(SELECT FROM certificate_site_links WHERE NOT auto_deploy)
    AND EXISTS(SELECT FROM automation_tasks WHERE name='paused' AND NOT enabled AND interval_minutes=360)
    FROM schema_migrations`, want).Scan(&valid))
		if !valid {
			t.Fatal("unexpected migration state or deployment policy", want)
		}
		var leaf, key, chain, secret []byte
		check(s.pool.QueryRow(ctx, `SELECT v.certificate_ciphertext,v.private_key_ciphertext,v.chain_ciphertext,k.credentials_ciphertext
    FROM certificates c JOIN certificate_versions v ON c.current_certificate_version_id=v.id
    JOIN cloud_credentials a ON a.owner_user_id=c.owner_user_id
    JOIN cloud_credential_versions k ON k.id=a.current_version_id
    WHERE c.id=$1 AND c.owner_user_id=$2 AND v.id=$3 AND k.id=$4`, cert, owner, version, cred).Scan(&leaf, &key, &chain, &secret))
		for value, data := range map[string][]byte{"leaf": leaf, "key": key, "chain": chain, "cloud": secret} {
			kind, resource := "certificate_version", version
			if value == "cloud" {
				kind, resource = "cloud_credential_version", cred
			}
			plain, err := box.Open(kind, resource, data)
			check(err)
			if string(plain) != value {
				t.Fatal("changed encrypted material")
			}
		}
	}
	verify(27)
	var restore func()
	if os.Getenv("CERTFLOW_TEST_PG_BACKUP") == "1" {
		restore = backupSchema(t, dsn)
	}
	for range 2 {
		check(s.Migrate(ctx, dsn))
		verify(46)
		links, err := s.CompatibilityReport(ctx)
		check(err)
		if len(links) != 4 {
			t.Fatal("missing legacy bindings", links)
		}
		for _, link := range links {
			if link.Conflict || link.Enabled != (link.Site != "paused") || link.Listener != link.Site || (link.Task != "" && link.Minutes != 360) {
				t.Fatal("unexpected legacy binding", link)
			}
		}
		report, err := s.AdminOperations(ctx, "7")
		check(err)
		if report.FirstDay != nil || len(report.Membership) != 0 {
			t.Fatal("upgrade fabricated historical observations")
		}
	}
	if restore != nil {
		s.Close()
		restore()
		s, err = New(ctx, dsn)
		check(err)
		defer s.Close()
		verify(27)
		t.Log("verified v1.1.2 backup after upgrade and restore")
	}
}

// Only the random schema allocated by testdb.Schema is archived and restored.
// Leave the upgraded schema intact under another name until cleanup.
func backupSchema(t *testing.T, dsn string) func() {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	schema := q.Get("search_path")
	if len(schema) != 37 || schema[:5] != "test_" {
		t.Fatal("expected disposable test schema")
	}
	q.Del("search_path")
	u.RawQuery = q.Encode()
	env := os.Environ()
	if password, ok := u.User.Password(); ok {
		env = append(env, "PGPASSWORD="+password)
		u.User = url.User(u.User.Username())
	}
	database := "--dbname=" + u.String()
	archive := filepath.Join(t.TempDir(), "v112.dump")
	command := func(name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Env = env
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, output)
		}
	}
	command("pg_dump", database, "--format=custom", "--schema="+schema, "--file="+archive)
	return func() {
		upgraded := schema + "_upgraded"
		command("psql", database, "-X", "-v", "ON_ERROR_STOP=1", "-c", "ALTER SCHEMA "+schema+" RENAME TO "+upgraded)
		t.Cleanup(func() {
			cmd := exec.Command("psql", database, "-X", "-v", "ON_ERROR_STOP=1", "-c", "DROP SCHEMA "+upgraded+" CASCADE")
			cmd.Env = env
			if err := cmd.Run(); err != nil {
				t.Error(err)
			}
		})
		command("pg_restore", "--no-owner", "--no-privileges", "--file="+archive+".sql", archive)
		// PostgreSQL 17+ clients emit a session option unknown to 16.
		// Keep ON_ERROR_STOP enabled for all schema and data statements.
		script, err := os.ReadFile(archive + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		script = bytes.Replace(script, []byte("\nSET transaction_timeout = 0;\n"), []byte("\n"), 1)
		if err := os.WriteFile(archive+".sql", script, 0600); err != nil {
			t.Fatal(err)
		}
		command("psql", database, "-X", "-1", "-v", "ON_ERROR_STOP=1", "-f", archive+".sql")
	}
}

// RC1 predates source tracking. Existing amounts and review snapshots must
// stay readable without attributing them to evidence that was never collected.
func TestUpgradeOperationsSources(t *testing.T) {
	dsn := testdb.Schema(t)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(ctx, dsn)
	check(err)
	defer s.Close()
	files, err := migrationsFS.ReadDir("migrations")
	check(err)
	for _, file := range files {
		if file.Name() >= "046" {
			break
		}
		raw, err := migrationsFS.ReadFile("migrations/" + file.Name())
		check(err)
		_, err = s.pool.Exec(ctx, string(raw))
		check(err)
	}
	_, err = s.pool.Exec(ctx, `CREATE TABLE schema_migrations(version bigint primary key,dirty boolean not null);
 INSERT INTO schema_migrations VALUES(45,false);
 UPDATE operations_activation_start SET started_at=now()-interval '30 days';
 INSERT INTO users(id,email,password_hash,role,created_at)
 VALUES(gen_random_uuid(),'old@example.test','unused','user',now()-interval '10 days');
 INSERT INTO operations_costs(month,fixed,variable,minutes,hourly)
 VALUES((date_trunc('month',now() AT TIME ZONE 'Asia/Shanghai')-interval '1 month')::date,300,0,60,200);
 INSERT INTO operations_reviews(month,revision,snapshot)
 SELECT month,1,'{"cost":{"total":400}}' FROM operations_costs`)
	check(err)
	for range 2 {
		check(s.Migrate(ctx, dsn))
	}
	r, err := s.AdminOperations(ctx, "30")
	check(err)
	if len(r.Activation.Entries) != 1 || r.Activation.Entries[0].Entry != "history" || r.Activation.Entries[0].Eligible != 1 || r.Cost.Total == nil || *r.Cost.Total != 500 || r.Cost.Sources != (CostSources{}) {
		t.Fatalf("unexpected RC1 evidence %+v %+v", r.Activation, r.Cost)
	}
	h, err := s.ReviewHistory(ctx, 0)
	check(err)
	if len(h.Items) != 1 || h.Items[0].Cost.Total == nil || *h.Items[0].Cost.Total != 400 || h.Items[0].Cost.Sources != (CostSources{}) {
		t.Fatalf("historical review changed %+v", h)
	}
}
