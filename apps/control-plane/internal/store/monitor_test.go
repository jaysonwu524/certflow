package store

import (
	"context"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

func TestMonitoring(t *testing.T) {
	ctx := context.Background()
	dsn := testdb.Schema(t)
	s, err := New(ctx, dsn)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(err)
	defer s.Close()
	check(s.Migrate(ctx, dsn))
	exec := func(sql string, args ...any) { t.Helper(); _, err := s.pool.Exec(ctx, sql, args...); check(err) }
	count := func(sql string, want int) {
		t.Helper()
		var n int
		check(s.pool.QueryRow(ctx, "SELECT count(*) FROM "+sql).Scan(&n))
		if n != want {
			t.Fatalf("%s: got %d want %d", sql, n, want)
		}
	}
	tick := func() { t.Helper(); check(s.MonitorTick(ctx, "a", true)); check(s.MonitorTick(ctx, "b", true)) }
	admin, owner := id.New(), id.New()
	exec("INSERT INTO users(id,email,password_hash,role) VALUES($1,'admin@example.org','x','admin'),($2,'user@example.org','x','user')", admin, owner)
	check(s.WorkerProgress(ctx, "a"))
	for _, stage := range []string{"renewal", "delivery", "inspection", "expiry"} {
		n, err := s.Scan(ctx, stage)
		check(err)
		if n != 0 {
			t.Fatal(stage)
		}
	}
	tick()
	count("monitor_incidents", 0)
	exec("UPDATE scheduler_stages SET succeeded_at=now()-interval '90 minutes' WHERE stage='renewal'")
	tick()
	count("monitor_incidents WHERE kind='scan' AND component='renewal' AND closed_at IS NULL", 1)
	count("realtime_events WHERE topic='monitor.incident'", 1)
	_, err = s.Scan(ctx, "renewal")
	check(err)
	tick()
	count("realtime_events WHERE topic='monitor.incident' AND status='recovered'", 1)
	bad := id.New()
	for i := 0; i < 3; i++ {
		cert, v, task := id.New(), id.New(), id.New()
		if i == 0 {
			task = bad
		}
		exec(`INSERT INTO certificates(id,name,key_algorithm,challenge_type,status,owner_user_id)
 VALUES($1,$2,'ecdsa_p256','dns_01','issued',$3)`, cert, cert, owner)
		exec(`INSERT INTO certificate_versions(id,certificate_id,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,serial_number,sha256_fingerprint,not_before,not_after)
 VALUES($1,$2,'x','x','x','1',$3,now(),now()+interval '20 days')`, v, cert, v)
		exec("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", v, cert)
		exec(`INSERT INTO automation_tasks(id,name,certificate_id,action_type,interval_minutes,owner_user_id,next_run_at)
 VALUES($1,$2,$3,'renew_certificate',60,$4,now()-interval '80 minutes'+$5*interval '1 minute')`, task, []string{"bad", "ok", "ok2"}[i], cert, owner, i)
	}
	exec(`INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,next_run_at)
 SELECT gen_random_uuid(),'renew',CASE WHEN name='ok' THEN 'waiting_user' ELSE 'queued' END,id::text,'test',
 jsonb_build_object('certificate_id',certificate_id),now()+interval '10 minutes' FROM automation_tasks WHERE name<>'bad'`)
	tick()
	count("monitor_incidents WHERE closed_at IS NULL AND kind='overdue'", 1)
	count("realtime_events WHERE topic='monitor.incident' AND payload->>'kind'='overdue'", 2)
	for _, user := range []string{owner, id.New()} {
		m, err := s.Monitoring(WithActor(ctx, Actor{ID: user, Role: "user"}), "", "")
		check(err)
		if len(m.Stages) != 0 || len(m.Incidents) != map[bool]int{true: 1}[user == owner] {
			t.Fatalf("wrong scope: %+v", m)
		}
	}
	exec("UPDATE jobs SET status='cancelled'")
	exec(`ALTER TABLE jobs ADD CONSTRAINT reject_one CHECK (idempotency_scope <> '` + bad + `')`)
	for _, want := range []int{2, 0} {
		n, err := s.Scan(ctx, "renewal")
		if err == nil || n != want {
			t.Fatalf("failed policy blocked others: %v %d", err, n)
		}
	}
	tick()
	count("scheduler_stages WHERE failures=2 AND error_code='23514'", 1)
	count("monitor_incidents WHERE closed_at IS NULL AND kind='scan'", 1)
	exec("UPDATE automation_tasks SET enabled=false WHERE name='bad'")
	exec("UPDATE jobs SET next_run_at=now()-interval '11 minutes' WHERE status='queued'")
	tick()
	count("monitor_incidents WHERE kind='worker' AND closed_at IS NULL", 1)
	count("monitor_incidents WHERE resolution='disabled'", 1)
	exec("UPDATE jobs SET status='cancelled'")
	exec("UPDATE service_progress SET worker_poll=now()-interval '3 minutes'")
	tick()
	count("monitor_incidents WHERE kind='worker' AND closed_at IS NULL", 1)
	check(s.WorkerProgress(ctx, "b"))
	tick()
	count("monitor_incidents WHERE kind='worker' AND closed_at IS NULL", 0)
	exec(`UPDATE notification_deliveries SET status='failed' WHERE realtime_event_id IN (SELECT id FROM realtime_events WHERE topic='certificate.status')`)
	tick()
	count("monitor_incidents WHERE kind='channel'", 1)
	count("notification_deliveries d JOIN realtime_events e ON d.realtime_event_id=e.id WHERE e.payload->>'kind'='channel' AND channel='email'", 0)
	m, err := s.Monitoring(ctx, "", "")
	check(err)
	if m.Heartbeat == nil || m.Worker == nil || len(m.Stages) != 4 {
		t.Fatalf("%+v", m)
	}
}
