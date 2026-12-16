package httpapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/onepanel"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

type planMock struct {
	panelMock
	leaf                          string
	shared, auto, external, alias bool
}

func (m *planMock) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := m.panelMock.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return nil, err
	}
	body := string(raw)
	if strings.HasSuffix(r.URL.Path, "ssl/search") {
		meta := fmt.Sprintf(`"fingerprint":"spoofed","pem":%q,"status":"ready","pushNode":false,"pushDir":false,"execShell":%t,"masterSslId":0,`, m.leaf, m.external)
		body = strings.Replace(body, `"autoRenew"`, meta+`"autoRenew"`, 1)
		if !m.shared {
			body = strings.Replace(body, `,{"id":12,"primaryDomain":"docs.example.org"}`, "", 1)
		}
		if !m.auto {
			body = strings.Replace(body, `"autoRenew":true,"provider":"dnsAccount"`, `"autoRenew":false,"provider":"manual"`, 1)
		}
	}
	if m.alias {
		body = strings.Replace(body, "www.example.org", "not.covered.example.org", 1)
	}
	res.Body = io.NopCloser(strings.NewReader(body))
	return res, nil
}

func TestPanelPlanFlow(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	dsn := testdb.Schema(t)
	db, err := store.New(ctx, dsn)
	check(err)
	defer db.Close()
	check(db.Migrate(ctx, dsn))
	user, err := db.CreateUser(ctx, "chat@example.test", "test")
	check(err)
	other, err := db.CreateUser(ctx, "other@example.test", "test")
	check(err)
	conn, err := pgx.Connect(ctx, dsn)
	check(err)
	defer func() { _ = conn.Close(ctx) }()
	exec := func(sql string, args ...any) { t.Helper(); _, err := conn.Exec(ctx, sql, args...); check(err) }
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	cert := id.New()
	exec("INSERT INTO certificates(id,owner_user_id,name,key_algorithm,challenge_type,status) VALUES($1,$2,'example.org','ecdsa_p256','dns_01','issued')", cert, user.ID)
	exec("INSERT INTO certificate_domains(id,certificate_id,domain,position) VALUES(gen_random_uuid(),$1,'*.example.org',0)", cert)
	exec("INSERT INTO automation_tasks(id,owner_user_id,name,certificate_id,action_type,interval_minutes,enabled,lifecycle_managed) VALUES(gen_random_uuid(),$1,'renew',$2,'renew_certificate',1440,true,true)", user.ID, cert)
	var fingerprint string
	issue := func() string {
		version := id.New()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(err)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"*.example.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
		check(err)
		leaf := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		fingerprint = fmt.Sprintf("%x", sha256.Sum256(der))
		seal := func(raw []byte) []byte { v, err := box.Seal("certificate_version", version, raw); check(err); return v }
		exec(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
 VALUES($1,$2,'1',$3,$4,$5,$6,$7,$8)`, version, cert, fingerprint, seal(leaf), seal([]byte("mock")), seal(nil), tmpl.NotBefore, tmpl.NotAfter)
		exec("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", version, cert)
		return string(leaf)
	}
	mock := &planMock{leaf: issue()}
	server := New(db, box)
	defer server.StopRealtimeStreams()
	server.panelTransport = mock
	var probes []string
	match := true
	server.panelProbe = func(_ context.Context, origin, host, fp string) bool {
		if origin != "panel.example.org" || fp != fingerprint {
			t.Fatal("wrong TLS target")
		}
		probes = append(probes, host)
		return match
	}
	router := server.Router()
	call := func(who store.User, path, body string, want int) string {
		t.Helper()
		session, err := db.CreateSession(ctx, who, time.Hour)
		check(err)
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		out := w.Body.String()
		if w.Code != want {
			t.Fatalf("%s %s: wanted %d, got %d: %s", path, body, want, w.Code, out)
		}
		for _, secret := range []string{"sample-secret", "local-key", "BEGIN CERTIFICATE", "privateKey"} {
			if strings.Contains(out, secret) {
				t.Fatal("sensitive response")
			}
		}
		return out
	}
	create := func(who store.User) string {
		var p store.Panel
		check(json.Unmarshal([]byte(call(who, "panels", `{"action":"create","name":"Example","origin":"https://panel.example.org:9443","apiKey":"local-key"}`, 200)), &p))
		return p.ID
	}
	panel := create(user)
	otherPanel := create(other)
	const plans = "panel-plans"
	preview := func(mode string, want int) store.PanelPlan {
		t.Helper()
		target := cert
		if mode == "observe" {
			target = ""
		}
		raw := call(user, plans, fmt.Sprintf(`{"action":"preview","siteId":11,"panel":%q,"mode":%q,"certificate":%q}`, panel, mode, target), want)
		var p store.PanelPlan
		if want == 200 {
			check(json.Unmarshal([]byte(raw), &p))
		}
		return p
	}
	action := func(p store.PanelPlan, a, state string) store.PanelPlan {
		t.Helper()
		want := 200
		if state == "conflict" {
			want = 409
		}
		raw := call(user, plans+"/"+p.ID, fmt.Sprintf(`{"action":%q,"revision":%d,"acknowledge":true,"sameOrigin":true}`, a, p.Revision), want)
		var result store.PanelPlan
		if want == 200 {
			check(json.Unmarshal([]byte(raw), &result))
			if result.State != state || result.Revision != p.Revision+1 {
				t.Fatal(raw)
			}
		}
		return result
	}
	queued := preview("follow", 200)
	exec(`INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,next_run_at)
 VALUES(gen_random_uuid(),'renew','queued','test','panel',jsonb_build_object('certificate_id',$1::text),now())`, cert)
	action(queued, "confirm", "conflict")
	preview("manual", 422)
	exec("UPDATE jobs SET status='cancelled' WHERE idempotency_key='panel'")
	original := mock.leaf
	mock.leaf = ""
	preview("manual", 422)
	mock.leaf = original
	mock.alias = true
	preview("manual", 422)
	mock.alias = false
	mock.external = true
	preview("follow", 422)
	p := preview("observe", 200)
	p = action(p, "confirm", "observing")
	p = action(p, "check", "observing")
	action(p, "stop", "stopped")
	mock.external = false
	mock.auto = true
	mock.shared = true
	p = preview("follow", 200)
	if p.Reason != "shared" || len(p.Scope.Shared) != 1 || p.Scope.Shared[0].Domains[0].Name != "docs.example.org" || !*p.Scope.Source.AutoRenew || p.Scope.Target.Fingerprint != fingerprint {
		t.Fatal(p.Scope)
	}
	call(other, plans+"/"+p.ID, `{"action":"confirm","revision":1,"acknowledge":true}`, 409)
	call(other, plans, fmt.Sprintf(`{"action":"preview","siteId":11,"panel":%q,"mode":"manual","certificate":%q}`, otherPanel, cert), 422)
	call(user, plans+"/"+p.ID, `{"action":"confirm","revision":1}`, 422)
	mock.shared = false
	action(p, "confirm", "conflict")
	mock.shared = true
	expired := preview("follow", 200)
	exec("UPDATE panel_plans SET expires_at=now() WHERE id=$1", expired.ID)
	action(expired, "confirm", "conflict")
	second := preview("manual", 200)
	p = action(p, "confirm", "pending")
	action(second, "confirm", "conflict")
	preview("follow", 409)
	call(user, "panels/"+panel, `{"action":"remove","revision":1}`, 409)
	if p.Reason != "shared" {
		t.Fatal(p)
	}
	// Another owner of the same panel can observe but cannot claim the site.
	otherCtx := store.WithActor(ctx, store.Actor{ID: other.ID, Role: "user"})
	duplicate := p
	duplicate.Panel = otherPanel
	duplicate.KeyVersion = 1
	if _, err := db.PreviewPanel(otherCtx, duplicate); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("duplicate site reservation")
	}
	call(other, plans, fmt.Sprintf(`{"action":"preview","siteId":11,"panel":%q,"mode":"observe"}`, otherPanel), 200)
	p = action(p, "check", "pending")
	if p.Reason != "shared" {
		t.Fatal(p)
	}
	prev := p
	p = action(p, "pause", "paused")
	action(prev, "check", "conflict")
	preview("manual", 409)
	p = action(p, "check", "pending")
	mock.shared = false
	call(user, "panels/"+panel, `{"action":"refresh","revision":1}`, 200)
	if !strings.Contains(call(user, plans, "", 200), `"stale":true`) {
		t.Fatal("missed inventory change")
	}
	p = action(p, "check", "review")
	action(p, "stop", "stopped")
	p = action(preview("manual", 200), "confirm", "pending")
	p = action(p, "check", "pending")
	if p.Reason != "authority" || len(probes) != 0 {
		t.Fatal(p)
	}
	exec("UPDATE automation_tasks SET enabled=false")
	if !errors.Is(db.DeleteCertificate(store.WithActor(ctx, store.Actor{ID: user.ID, Role: "user"}), cert), store.ErrResourceInUse) {
		t.Fatal("certificate not protected")
	}
	action(p, "stop", "stopped")
	preview("follow", 422)
	exec("UPDATE automation_tasks SET enabled=true")
	mock.auto = false
	p = action(preview("follow", 200), "confirm", "pending")
	call(user, plans+"/"+p.ID, `{"action":"check","revision":2}`, 422)
	match = false
	p = action(p, "check", "pending")
	if p.Reason != "origin" {
		t.Fatal(p)
	}
	match = true
	probes = nil
	p = action(p, "check", "verified")
	if strings.Join(probes, ",") != "app.example.org,www.example.org" || p.Verified == nil {
		t.Fatal(probes)
	}
	call(user, plans+"/"+p.ID, fmt.Sprintf(`{"action":"handoff","revision":%d,"sameOrigin":true}`, p.Revision), 422)
	exec("UPDATE panel_plans SET verified_at=now()-interval '11 minutes' WHERE id=$1", p.ID)
	action(p, "handoff", "conflict")
	p = action(p, "check", "verified")
	p = action(p, "handoff", "acknowledged")
	if strings.Contains(call(other, plans, "", 200), p.ID) {
		t.Fatal("plan leak")
	}
	exec("UPDATE automation_tasks SET enabled=false")
	p = action(p, "check", "review")
	action(p, "stop", "stopped")
	p = action(preview("manual", 200), "confirm", "pending")
	issue()
	p = action(p, "check", "review")
	action(p, "stop", "stopped")
	p = action(preview("manual", 200), "confirm", "pending")
	p = action(p, "check", "pending")
	if p.Reason != "version" {
		t.Fatal(p)
	}
	call(user, "panels/"+panel, `{"action":"rotate","revision":2,"apiKey":"new-key"}`, 200)
	p = action(p, "check", "review")
	action(p, "stop", "stopped")
	p = action(preview("manual", 200), "confirm", "pending")
	mock.step = "bindings"
	p = action(p, "check", "review")
	if p.Reason != "read" {
		t.Fatal(p)
	}
	action(p, "stop", "stopped")
	call(user, "panels/"+panel, `{"action":"remove","revision":3}`, 204)
}

func TestPanelDefaultHTTPSAliases(t *testing.T) {
	site := onepanel.Site{Protocol: "HTTPS", Status: "Running", Domains: []onepanel.Domain{
		{Name: "app.example.org", Port: 443, SSL: true}, {Name: "alias.example.org", Port: 80}, {Name: "app.example.org", Port: 80},
	}}
	if !slices.Equal(panelHosts(site), []string{"alias.example.org", "app.example.org"}) {
		t.Fatal("missing implicit HTTPS alias")
	}
	site.Domains[1].Port = 8090
	if len(panelHosts(site)) != 0 {
		t.Fatal("unconfirmed custom listener")
	}
}
