package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func TestAdminOperations(t *testing.T) {
	f := newLifecycleFixture(t)
	ctx, check := f.ctx, f.check
	sql := func(query string, args ...any) { t.Helper(); _, err := f.conn.Exec(ctx, query, args...); check(err) }
	admin, err := f.db.CreateUser(ctx, "admin@example.test", "test")
	check(err)
	sql("UPDATE users SET role='admin' WHERE id=$1", admin.ID)
	sql("UPDATE users SET last_login_at=now()-interval '60 days' WHERE id=$1", f.user)
	adminSession, err := f.db.CreateSession(ctx, admin, time.Hour)
	check(err)
	report := func(period string, want int) store.Operations {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/admin/operations?period="+period, nil)
		r.AddCookie(&http.Cookie{Name: accessCookieName, Value: adminSession.Token})
		w := httptest.NewRecorder()
		f.server.Router().ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("status %d, expected %d", w.Code, want)
		}
		var out store.Operations
		if want == 200 {
			if bytes.Contains(w.Body.Bytes(), []byte("example.org")) || bytes.Contains(w.Body.Bytes(), []byte(f.user)) {
				t.Fatal("owner leak")
			}
			check(json.Unmarshal(w.Body.Bytes(), &out))
		}
		return out
	}
	f.request("GET", "/admin/operations", nil, 403, nil)
	report("5", 400)
	empty, err := f.db.AdminOperations(ctx, "7")
	check(err)
	if empty.Managed != 0 || empty.FirstDay != nil || len(empty.Days) != 8 || empty.Days[1].Managed != nil {
		t.Fatal("missing day must not imply zero")
	}
	cert, version := id.New(), id.New()
	sql("INSERT INTO certificates(id,owner_user_id,name,key_algorithm,challenge_type,status) VALUES($1,$2,'example.org','ecdsa_p256','dns_01','issued')", cert, f.user)
	sql(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
 VALUES($1,$2,'1','test','test','test','test',now()-interval '1 day',now()+interval '3 days')`, version, cert)
	sql("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", version, cert)
	sql("INSERT INTO automation_tasks(id,owner_user_id,name,certificate_id,action_type,interval_minutes,enabled,lifecycle_managed) VALUES(gen_random_uuid(),$1,'renew',$2,'renew_certificate',1440,true,true)", f.user, cert)
	sql(`INSERT INTO edge_plans(owner_id,certificate_id,version_id,credential_id,credential_version,account,product,hostname,follow,baseline,state)
 SELECT $1,$2,$3,id,current_version_id,'test',p,'app.example.org',true,'{}','active'
 FROM cloud_credentials CROSS JOIN unnest(ARRAY['cdn','dcdn']) p WHERE id=$4`, f.user, cert, version, f.cloud)
	sql("INSERT INTO certificate_incidents(certificate_id,operation) VALUES($1,'renew')", cert)
	check(f.db.SampleOperations(ctx))
	check(f.db.SampleOperations(ctx))
	var rows int
	check(f.conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM operations_due)+(SELECT count(*) FROM operations_daily)").Scan(&rows))
	if rows != 2 {
		t.Fatal("duplicated sample", rows)
	}
	sql(`INSERT INTO operations_days(day,sampled_at)
 SELECT d,(d+time '23:57') AT TIME ZONE 'Asia/Shanghai' FROM (SELECT (now() AT TIME ZONE 'Asia/Shanghai')::date-1 AS d) x`)
	out := report("7", 200)
	if out.Enabled != 1 || out.Excluded != 1 || out.Managed != 1 || out.LoggedIn != 0 || out.Sites != 1 || out.Targets != 2 || out.AtRisk != 1 || out.Urgent != 1 || out.Unresolved != 1 || len(out.Products) != 2 || out.Days[7].Managed == nil || *out.Days[7].Managed != 0 || out.FirstDay == nil {
		t.Fatalf("wrong totals %+v", out)
	}
	sql("UPDATE edge_plans SET follow=false")
	if r := report("90", 200); r.Managed != 0 || r.RenewalOnly != 1 {
		t.Fatal("manual counted")
	}
	sql("UPDATE automation_tasks SET enabled=false WHERE certificate_id=$1", cert)
	if r := report("30", 200); r.RenewalOnly != 0 || r.Unscheduled != 1 || r.Unresolved != 0 {
		t.Fatal("disabled renewal counted")
	}

	// One automatic retry completed before expiry. A manual renewal and a
	// window with no scheduler run must not inflate the success rate.
	sql(`UPDATE operations_due SET observed_at=now()-interval '5 days',due_at=now()-interval '1 day'`)
	sql(`INSERT INTO operations_due SELECT gen_random_uuid(),$1,$2,now()-interval '5 days',now()-interval '1 day'`, cert, f.user)
	sql(`WITH runs AS (
 INSERT INTO automation_runs(id,automation_task_id,certificate_id,certificate_version_id,trigger_type,status,total_jobs)
 SELECT gen_random_uuid(),a.id,$1,$2,src,'succeeded',1 FROM automation_tasks a
 CROSS JOIN unnest(ARRAY['scheduler','manual']) src WHERE a.certificate_id=$1
 RETURNING id,trigger_type
 ), jobs_created AS (
 INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,next_run_at,automation_run_id)
 SELECT gen_random_uuid(),'renew','succeeded','ops',trigger_type,'{}',now(),id FROM runs
 RETURNING id,idempotency_key
 ), executions AS (
 INSERT INTO workflow_executions(id,job_id,kind,certificate_id,trigger_type,status)
 SELECT gen_random_uuid(),id,'renew',$1,CASE WHEN idempotency_key='scheduler' THEN 'retry' ELSE 'manual' END,'succeeded' FROM jobs_created
 RETURNING id
 )
 INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after,created_at,issued_by_execution_id)
 SELECT gen_random_uuid(),$1,id::text,id::text,'test','test','test',now()-interval '3 days',now()+interval '80 days',now()-interval '2 days',id FROM executions`, cert, version)
	if r := report("7", 200); r.Renewed != 1 || r.Owners != 1 || r.Due != 2 || r.OnTime != 1 {
		t.Fatalf("renewal attribution %+v", r)
	}
	sql("UPDATE operations_due SET due_at=now()-interval '3 days'")
	if r := report("7", 200); r.OnTime != 0 {
		t.Fatal("late renewal counted as on time")
	}
	// Same version on two targets, one exactly at the deadline and one
	// just after it. A third target lacks a receipt. The prior week stays separate.
	sql(`WITH t AS (SELECT ((now() AT TIME ZONE 'Asia/Shanghai')::date-3+time '12:00') AT TIME ZONE 'Asia/Shanghai' AS d)
    INSERT INTO operations_delivery (owner_id,version_id,product,target_id,issued_at,delivered_at)
    SELECT $1,$2,'cdn',gen_random_uuid(),d,d+delay FROM t CROSS JOIN
      unnest(ARRAY[interval '24 hours',interval '24 hours 1 second',NULL]) delay`, f.user, version)
	sql(`INSERT INTO operations_delivery (owner_id,version_id,product,target_id,issued_at,delivered_at)
    VALUES ($1,gen_random_uuid(),'cdn',gen_random_uuid(),now()-interval '10 days',now()-interval '10 days')`, f.user)
	if r := report("7", 200); len(r.Delivery) != 2 || r.Delivery[0] != (store.DeliveryStats{Product: "all", Mature: 3, Automatic: 1, Late: 1, Versions: 1, Previous: 1, PreviousAutomatic: 1}) {
		t.Fatalf("window boundaries %+v", r.Delivery)
	}
	// An open window may have a success receipt but must stay out of
	// both rates until 24h have elapsed. Align yesterday with the report clock.
	sql(`INSERT INTO operations_delivery (owner_id,version_id,product,target_id,issued_at,delivered_at)
    SELECT $1,gen_random_uuid(),'oss',gen_random_uuid(),t,t
    FROM (SELECT date_trunc('day', now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai' - interval '1 microsecond' AS t) a`, f.user)
	if r := report("7", 200); r.Delivery[0].Pending != 1 || r.Delivery[0].Mature != 3 {
		t.Fatalf("immature sample %+v", r.Delivery)
	}
	sql("INSERT INTO operations_exclusions(owner_id) VALUES($1)", f.user)
	if r := report("month", 200); r.Enabled != 0 || r.Excluded != 2 || len(r.Delivery) != 0 {
		t.Fatal("excluded user counted")
	}
	sql("UPDATE users SET role='user' WHERE id=$1", admin.ID)
	report("30", 403)
}
