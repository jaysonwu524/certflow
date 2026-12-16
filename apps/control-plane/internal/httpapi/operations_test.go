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
	sql("INSERT INTO certificate_incidents(certificate_id,operation,opened_at) VALUES($1,'renew',now()-interval '49 hours 3 minutes')", cert)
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
	if out.OldestIncidentMinutes == nil || *out.OldestIncidentMinutes != 2943 || out.OpenIncidents != 1 {
		t.Fatal("wrong incident age")
	}
	if out.Enabled != 1 || out.Excluded != 1 || out.Managed != 1 || out.LoggedIn != 0 || out.Sites != 1 || out.Targets != 2 || out.AtRisk != 1 || out.Urgent != 1 || out.Unresolved != 1 || len(out.Products) != 2 || out.Days[7].Managed == nil || *out.Days[7].Managed != 0 || out.FirstDay == nil {
		t.Fatalf("wrong totals %+v", out)
	}
	if len(out.Membership) != 0 {
		t.Fatal("inferred history from old snapshots")
	}
	// The initial managed population is a baseline. Repeated sampling and
	// changes to one of two targets must not create extra transitions.
	sql("UPDATE edge_plans SET follow=false WHERE product='cdn'")
	check(f.db.SampleOperations(ctx))
	sql("UPDATE edge_plans SET follow=false")
	check(f.db.SampleOperations(ctx))
	check(f.db.SampleOperations(ctx))
	sql("UPDATE edge_plans SET follow=true")
	check(f.db.SampleOperations(ctx))
	check(f.db.SampleOperations(ctx))
	check(f.conn.QueryRow(ctx, "SELECT count(*) FROM operations_membership").Scan(&rows))
	if rows != 3 {
		t.Fatalf("unexpected transitions %d", rows)
	}
	// Move the observations together into yesterday, keeping the Beijing day.
	sql("UPDATE operations_membership SET observed_at=observed_at-interval '24 hours'")
	sql("UPDATE operations_sampling SET day=day-1,last_sample=last_sample-interval '24 hours'")
	r := report("7", 200)
	if len(r.Membership) != 1 || r.Membership[0] != (store.MembershipDay{Day: r.End, Left: 1, Returned: 1, SameDay: 1}) {
		t.Fatalf("intraday history %+v", r.Membership)
	}
	sql("UPDATE operations_sampling SET continuous=true")
	sql("UPDATE edge_plans SET follow=false")
	check(f.db.SampleOperations(ctx))
	sql("UPDATE operations_membership SET observed_at=observed_at-interval '24 hours' WHERE change='left' AND observed_at>(SELECT max(last_sample) FROM operations_sampling WHERE day<(now() AT TIME ZONE 'Asia/Shanghai')::date)")
	sql("UPDATE edge_plans SET follow=true")
	check(f.db.SampleOperations(ctx))
	check(f.conn.QueryRow(ctx, "SELECT count(*) FROM operations_membership WHERE change='returned' AND NOT same_day").Scan(&rows))
	if rows != 1 {
		t.Fatal("overnight return counted as same day")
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
	sql(`UPDATE certificate_versions v SET created_at=created_at-interval '1 hour'
 WHERE EXISTS(SELECT FROM workflow_executions e WHERE e.id=v.issued_by_execution_id AND e.trigger_type='manual')`)
	if r := report("7", 200); r.OnTime != 0 || r.ManualRenewals != 1 || r.Due != 2 {
		t.Fatalf("manual recovery counted twice %+v", r)
	}
	sql("UPDATE operations_due SET due_at=now()-interval '3 days'")
	if r := report("7", 200); r.OnTime != 0 || r.ManualRenewals != 0 {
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
	if r := report("7", 200); len(r.Membership) != 1 || r.Membership[0] != (store.MembershipDay{Day: r.End, Complete: true}) {
		t.Fatal("excluded transitions", r.Membership)
	}
	if r := report("month", 200); r.OldestIncidentMinutes != nil || r.Enabled != 0 || r.Excluded != 2 || len(r.Delivery) != 0 {
		t.Fatal("excluded user counted")
	}
	sql("UPDATE users SET role='user' WHERE id=$1", admin.ID)
	report("30", 403)
}

func TestOperationsEconomics(t *testing.T) {
	f := newLifecycleFixture(t)
	ctx, check := f.ctx, f.check
	sql := func(query string, args ...any) { t.Helper(); _, err := f.conn.Exec(ctx, query, args...); check(err) }
	report := func() store.Operations { t.Helper(); r, err := f.db.AdminOperations(ctx, "7"); check(err); return r }
	r := report()
	if r.Growth != nil || len(r.Cohorts) > 0 || r.Cost.Total != nil {
		t.Fatal("missing snapshots")
	}
	sql(`INSERT INTO operations_days(day,sampled_at)
 SELECT d,(d+time '23:56') AT TIME ZONE 'Asia/Shanghai' FROM
 (SELECT (now() AT TIME ZONE 'Asia/Shanghai')::date-n d FROM generate_series(1,100) n) dates`)
	// Historical owners deliberately have no current user records.
	insert := func(days int, owner string, sites int) {
		t.Helper()
		sql(`INSERT INTO operations_daily(day,owner_id,targets,sites,unmapped)
 VALUES((now() AT TIME ZONE 'Asia/Shanghai')::date-$1::integer,$2,$3,$3,0)`, days, owner, sites)
	}
	a, b, c, d := id.New(), id.New(), id.New(), id.New()
	insert(91, a, 1)
	insert(91, b, 1)
	insert(31, c, 1)
	insert(8, a, 2)
	insert(8, d, 1)
	insert(1, a, 5)
	insert(1, c, 2)
	insert(1, id.New(), 4)
	r = report()
	want := store.Growth{First: 1, Returned: 1, Lost: 1, AddedSites: 6, LostSites: 1, ExistingSites: 3, ExistingTargets: 3, Expanding: 1}
	if len(r.Distribution) != 2 || r.Distribution[0].Accounts != 3 || r.Distribution[0].Units != 11 || r.Distribution[0].Band != "other" {
		t.Fatalf("usage bands %+v", r.Distribution)
	}
	if r.Growth == nil || *r.Growth != want || len(r.Cohorts) != 2 ||
		r.Cohorts[0] != (store.Cohort{Week: "other", Horizon: 30, Eligible: 1, Retained: 1}) ||
		r.Cohorts[1] != (store.Cohort{Week: "other", Horizon: 90, Eligible: 2, Retained: 1}) {
		t.Fatalf("growth %+v cohorts %+v", r.Growth, r.Cohorts)
	}
	sql("UPDATE operations_days SET sampled_at=sampled_at-interval '2 hours' WHERE day=(now() AT TIME ZONE 'Asia/Shanghai')::date-1")
	if r = report(); r.Growth != nil || r.Cohorts[1].Missing != 2 || r.Cohorts[1].Retained != 0 {
		t.Fatalf("gap %+v", r.Cohorts)
	}
	f.request("PUT", "/admin/operations/cost", nil, 403, nil)
	admin, err := f.db.CreateUser(ctx, "economics@example.test", "test")
	check(err)
	sql("UPDATE users SET role='admin' WHERE id=$1", admin.ID)
	session, err := f.db.CreateSession(ctx, admin, time.Hour)
	check(err)
	save := func(body map[string]any, want int) {
		t.Helper()
		raw, err := json.Marshal(body)
		check(err)
		req := httptest.NewRequest("PUT", "/api/v1/admin/operations/cost", bytes.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		f.server.Router().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("cost status %d expected %d", w.Code, want)
		}
	}
	body := map[string]any{"month": r.Cost.Month, "fixed": -1, "variable": 0, "minutes": 90}
	save(body, 422)
	body["fixed"] = 20000
	body["sources"] = map[string]string{"hourly": "rate"}
	save(body, 422)
	body["sources"] = map[string]string{"variable": "timesheet"}
	save(body, 422)
	body["sources"] = map[string]string{"fixed": "estimate", "variable": "bill", "minutes": "timesheet"}
	save(body, 204)
	save(body, 409)
	if saved := report().Cost; saved.Total != nil || saved.Sources.Fixed != "estimate" || saved.Sources.Variable != "bill" {
		t.Fatal("missing rate treated as zero")
	}
	body["revision"] = 1
	body["hourly"] = 4000
	body["sources"] = map[string]string{"hourly": "rate"}
	save(body, 204)
	sql("DELETE FROM operations_daily")
	sql("UPDATE operations_days SET sampled_at=(day+time '23:56') AT TIME ZONE 'Asia/Shanghai'")
	if report().Cost.PerAccount != nil {
		t.Fatal("no account days")
	}
	sql("INSERT INTO operations_daily SELECT day,gen_random_uuid(),1,1,0 FROM operations_days CROSS JOIN generate_series(1,2)")
	cost := report().Cost
	if cost.Sources.Fixed != "" || cost.Sources.Hourly != "rate" || cost.Total == nil || *cost.Total != 26000 || cost.PerAccount == nil || *cost.PerAccount != 13000 || cost.Covered != cost.Days {
		t.Fatalf("monthly amounts %+v", cost)
	}
	sql("DELETE FROM operations_days WHERE day=$1::text::date", cost.Month+"-01")
	if report().Cost.PerAccount != nil {
		t.Fatal("incomplete month")
	}
}

func TestOperationsAssessment(t *testing.T) {
	f := newLifecycleFixture(t)
	ctx, check := f.ctx, f.check
	sql := func(q string, args ...any) { t.Helper(); _, err := f.conn.Exec(ctx, q, args...); check(err) }
	read := func() store.Operations { t.Helper(); r, err := f.db.AdminOperations(ctx, "30"); check(err); return r }
	sql("UPDATE users SET created_at=now()-interval '9 days' WHERE id=$1", f.user)
	if r := read(); r.Activation.Unknown != 1 || r.Allowances != nil {
		t.Fatal("historical data treated as covered", r.Activation)
	}
	sql("UPDATE operations_activation_start SET started_at=now()-interval '12 days'")
	sql("INSERT INTO users(id,email,password_hash,role,status,created_at) VALUES(gen_random_uuid(),'waiting@example.test','unused','user','active',now()-interval '2 days')")
	cert, version, execution := id.New(), id.New(), id.New()
	sql("INSERT INTO certificates(id,owner_user_id,name,key_algorithm,challenge_type,status) VALUES($1,$2,'example.org','ecdsa_p256','dns_01','issued')", cert, f.user)
	sql(`WITH j AS (INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,next_run_at)
 VALUES(gen_random_uuid(),'issue','succeeded','ops','activation','{}',now()) RETURNING id)
 INSERT INTO workflow_executions(id,job_id,kind,certificate_id,trigger_type,status)
 SELECT $1,id,'issue',$2,'manual','succeeded' FROM j`, execution, cert)
	sql(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after,created_at,issued_by_execution_id)
 VALUES($1,$2,'1','test','test','test','test',now()-interval '9 days',now()+interval '30 days',now()-interval '8 days',$3)`, version, cert, execution)
	sql(`INSERT INTO operations_delivery(version_id,owner_id,product,target_id,issued_at,delivered_at,manual)
 SELECT $1,$2,'cdn',gen_random_uuid(),now()-interval '8 days',now()-d*interval '1 day',d=6 FROM unnest(ARRAY[6,1]) d`, version, f.user)
	if a := read().Activation; a.Eligible != 1 || a.Issued != 1 || a.Pending != 1 || a.Delivered != 0 {
		t.Fatalf("manual or late activation %+v", a)
	}
	sql("UPDATE operations_delivery SET manual=false")
	if a := read().Activation; a.Delivered != 1 || a.Verified != 0 || a.MedianHours == nil || *a.MedianHours < 71.9 || *a.MedianHours > 72.1 {
		t.Fatalf("activation %+v", a)
	}
	sql("UPDATE operations_delivery SET public_verified_at=delivered_at")
	sql(`INSERT INTO operations_days(day,sampled_at) SELECT day,(day+time '23:55') AT TIME ZONE 'Asia/Shanghai'
 FROM (SELECT date_trunc('month',now() AT TIME ZONE 'Asia/Shanghai')::date-n AS day FROM generate_series(1,40) n) series`)
	sql(`INSERT INTO operations_daily(day,owner_id,sites,targets,unmapped)
 SELECT day,md5(n::text)::uuid,CASE WHEN n<=20 AND day<$1::text::date+7 THEN 4 WHEN n>20 AND day<$1::text::date+6 THEN 4 ELSE 1 END,6,0
 FROM operations_days CROSS JOIN generate_series(1,100) n WHERE day>=$1::text::date`, read().Cost.Month+"-01")
	r := read()
	if len(r.Activation.Entries) != 1 || r.Activation.Entries[0].Entry != "history" || r.Activation.Entries[0].Verified != 1 || r.Activation.Verified != 1 || len(r.Allowances) != 6 || r.Allowances[1].Candidates != 20 || r.Allowances[1].Transient != 80 || r.Allowances[1].Previous != nil || r.Allowances[5].Candidates != 100 {
		t.Fatalf("wrong cohorts %+v %+v", r.Activation, r.Allowances)
	}

	// A short spike above ten stays in the first tier. Six sustained
	// accounts are above ten, five of them dominate monthly usage.
	month := r.Cost.Month + "-01"
	sql(`UPDATE operations_daily SET sites=CASE WHEN owner_id=md5('6')::uuid THEN 11 ELSE 12 END
 WHERE owner_id IN (SELECT md5(n::text)::uuid FROM generate_series(1,6) n)`)
	sql(`UPDATE operations_daily SET sites=11 WHERE owner_id=md5('7')::uuid AND day<$1::text::date+6`, month)
	sql(`INSERT INTO operations_days(day,sampled_at) SELECT day,(day+time '23:56') AT TIME ZONE 'Asia/Shanghai'
 FROM (SELECT (now() AT TIME ZONE 'Asia/Shanghai')::date-n AS day FROM generate_series(1,330) n) dates ON CONFLICT DO NOTHING`)
	sql(`INSERT INTO operations_daily(day,owner_id,sites,targets,unmapped)
 SELECT day,md5('historical')::uuid,11,11,0 FROM operations_days
 WHERE day<$1::text::date AND day>=($1::text::date-interval '1 month')::date`, month)
	sql(`INSERT INTO operations_daily(day,owner_id,sites,targets,unmapped)
 SELECT $1::text::date-n,md5(k::text)::uuid,1,1,0 FROM (VALUES(201,1),(111,1),(155,2)) x(n,k)`, month)
	r = read()
	p := r.Allowances[1]
	if p.Higher != 6 || p.Previous == nil || *p.Previous != 1 || p.TopFive != int64(60*r.Cost.Days) || p.Volume <= p.TopFive || r.Review.Months != 2 || r.Review.Eligible != 2 || r.Review.Retained != 1 || r.Review.Days != 90 {
		t.Fatalf("tiers %+v review %+v", p, r.Review)
	}
	sql("DELETE FROM operations_days WHERE day=$1::text::date-111", month)
	if review := read().Review; review.Missing != 1 || review.Retained != 0 {
		t.Fatalf("missing day %+v", review)
	}
}

func TestMonthlyReview(t *testing.T) {
	f := newLifecycleFixture(t)
	const path = "/admin/operations/reviews"
	f.request("GET", path, nil, 403, nil)
	f.request("POST", path, nil, 403, nil)
	admin, err := f.db.CreateUser(f.ctx, "review@example.test", "test")
	f.check(err)
	sql := func(stmt string, args ...any) { t.Helper(); _, err := f.conn.Exec(f.ctx, stmt, args...); f.check(err) }
	sql("UPDATE users SET role='admin' WHERE id=$1", admin.ID)
	session, err := f.db.CreateSession(f.ctx, admin, time.Hour)
	f.check(err)
	call := func(method string, input any, want int) store.ReviewHistory {
		t.Helper()
		data, err := json.Marshal(input)
		f.check(err)
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(data))
		req.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		f.server.Router().ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("review %d expected %d", w.Code, want)
		}
		var history store.ReviewHistory
		if want == 200 {
			f.check(json.Unmarshal(w.Body.Bytes(), &history))
		}
		return history
	}
	r, err := f.db.AdminOperations(f.ctx, "month")
	f.check(err)
	in := store.ReviewInput{Offer: "V1", Benefits: "Managed TLS", Metric: "sites", Free: 3, Price: 3900, Increment: 500, Conversion: 2500, Interviewed: 5, Interested: 6, Objection: "price", Incidents: "unknown", Decision: "observe", Month: r.Cost.Month}
	call("POST", in, 422)
	in.Interested = 3
	call("POST", in, 204)
	call("POST", in, 409)
	in.Revision = 1
	in.Offer = "V2"
	sql("INSERT INTO operations_costs(month,fixed,variable,minutes,hourly) VALUES($1::text::date,20000,0,0,0)", in.Month+"-01")
	sql(`UPDATE operations_costs SET sources='{"fixed":"bill"}'`)
	call("POST", in, 204)
	sql(`UPDATE operations_costs SET sources='{}'`)
	h := call("GET", nil, 200)
	if len(h.Items) != 2 || h.Items[0].Cost.Sources.Fixed != "bill" || h.Items[0].Input.Revision != 2 || h.Items[0].Cost.Total == nil || *h.Items[0].Cost.Total != 20000 || h.Items[1].Input.Offer != "V1" || h.Items[1].Cost.Total != nil || h.Items[1].Usage != nil {
		t.Fatalf("snapshot changed %+v", h)
	}
	sql("UPDATE users SET role='user' WHERE id=$1", admin.ID)
	call("GET", nil, 403)
	call("POST", in, 403)
}

func TestFirstEntryAttribution(t *testing.T) {
	f := newLifecycleFixture(t)
	sql := func(q string, args ...any) { t.Helper(); _, err := f.conn.Exec(f.ctx, q, args...); f.check(err) }
	sql("UPDATE operations_activation_start SET started_at=now()-interval '15 days',entry_started_at=now()-interval '12 days'")
	// Submit an application, an immediate takeover creating its own certificate,
	// and an observation whose plan is subsequently removed.
	application, observer, empty, late := id.New(), id.New(), id.New(), id.New()
	for _, u := range []string{application, observer, empty, late} {
		sql("INSERT INTO users(id,email,password_hash,role) VALUES($1,$2,'unused','user')", u, u+"@example.test")
	}
	sql("UPDATE users SET created_at=now()-interval '10 days' WHERE id=$1", late)
	const addCert = "INSERT INTO certificates(id,owner_user_id,name,key_algorithm,challenge_type,status) VALUES(gen_random_uuid(),$1,$2,'ecdsa_p256','dns_01','pending')"
	sql(addCert, application, "fresh")
	sql(addCert, late, "late")
	plan := id.New()
	sql("INSERT INTO takeover_plans(id,owner_id,credential_id,region,spec,digest,state) VALUES($1,$2,$3,'test','{}','test','preview')", plan, f.user, f.cloud)
	sql("BEGIN")
	sql(addCert, f.user, "takeover")
	sql("UPDATE takeover_plans SET state='accepted' WHERE id=$1", plan)
	sql("COMMIT")
	panel := id.New()
	sql("INSERT INTO panel_connections(id,owner_id,name,origin,key_ciphertext,snapshot) VALUES($1,$2,'mock','https://panel.example.test','test','{}')", panel, observer)
	sql("INSERT INTO panel_plans(panel_id,origin,key_version,site_id,mode,scope) VALUES($1,'test',1,1,'observe','{}')", panel)
	sql("UPDATE panel_plans SET state='observing'")
	sql("DELETE FROM panel_connections WHERE id=$1", panel)
	sql(addCert, observer, "after-observation")
	sql("INSERT INTO panel_connections(id,owner_id,name,origin,key_ciphertext,snapshot) VALUES($1,$2,'mock','https://panel.example.test','test','{}')", panel, empty)
	sql("INSERT INTO panel_plans(panel_id,origin,key_version,site_id,mode,scope) VALUES($1,'test',1,1,'observe','{}')", panel)
	// Advance the simulated clock past seven days.
	sql("UPDATE users SET created_at=now()-interval '10 days'")
	sql("UPDATE operations_first_entry SET entered_at=now()-interval '9 days'")
	r, err := f.db.AdminOperations(f.ctx, "30")
	f.check(err)
	want := map[string]int{"takeover": 1, "application": 1, "observe": 1, "unrecorded": 2}
	for _, row := range r.Activation.Entries {
		if row.Eligible != want[row.Entry] || row.Issued != 0 {
			t.Fatalf("unexpected group %+v", row)
		}
		delete(want, row.Entry)
	}
	if len(want) != 0 || r.Activation.Eligible != 5 {
		t.Fatalf("missing %v in %+v", want, r.Activation)
	}
}
