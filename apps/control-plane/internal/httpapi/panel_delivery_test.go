package httpapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

type deliveryMock struct {
	version string
	panelMock
	bind                                                       func(string)
	certs                                                      map[int]string
	active                                                     int
	writes                                                     int
	lost, blocked, drift, unreadable, loseRead, originMismatch bool
}

func (m *deliveryMock) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("CurrentNode") != "local" {
		return m.panelMock.RoundTrip(r)
	}
	var data string
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v2/core/settings/search/base":
		data = fmt.Sprintf(`{"systemVersion":%q,"securityEntrance":"sample-secret"}`, m.version)
	case "POST /api/v2/websites/ssl/search":
		if m.unreadable {
			return nil, context.DeadlineExceeded
		}
		var items []string
		for id, leaf := range m.certs {
			var refs []string
			if id == m.active {
				refs = append(refs, `{"id":11,"primaryDomain":"app.example.org"}`)
			}
			if id == 31 {
				refs = append(refs, `{"id":12,"primaryDomain":"docs.example.org"}`)
			}
			provider := "manual"
			if id == 31 {
				provider = "dnsAccount"
			}
			items = append(items, fmt.Sprintf(`{"id":%d,"primaryDomain":"*.example.org","provider":%q,"status":"ready","autoRenew":%t,"expireDate":"2090-02-01T00:00:00Z","pem":%q,"privateKey":"sample-secret","pushNode":false,"pushDir":false,"execShell":false,"masterSslId":0,"websites":[%s]}`, id, provider, id == 31, leaf, strings.Join(refs, ",")))
		}
		data = fmt.Sprintf(`{"items":[%s],"total":%d}`, strings.Join(items, ","), len(items))
	case "GET /api/v2/websites/11/https":
		data = fmt.Sprintf(`{"enable":true,"SSL":{"id":%d,"pem":%q,"privateKey":"sample-secret"},"httpConfig":"HTTPToHTTPS","httpsPort":"443","redirectPortManaged":true,"siteRedirectPort":443,"SSLProtocol":["TLSv1.2","TLSv1.3"],"algorithm":"HIGH","hsts":true,"hstsIncludeSubDomains":true,"http3":%t}`, m.active, m.certs[m.active], m.drift)
	case "POST /api/v2/websites/11/https":
		var in struct {
			WebsiteID, WebsiteSSLID, HTTPSRedirectPort                       int
			Type, Certificate, PrivateKey, ImportType, Algorithm, HTTPConfig string
			Enable, HSTS, HSTSIncludeSubDomains, HTTP3                       bool
			SSLProtocol                                                      []string
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.WebsiteID != 11 || !in.Enable || in.HTTPSRedirectPort != 443 || in.HTTPConfig != "HTTPToHTTPS" || in.Algorithm != "HIGH" || !in.HSTS || !in.HSTSIncludeSubDomains || in.HTTP3 || len(in.SSLProtocol) != 2 || r.Header.Get("CurrentNode") != "local" {
			panic("changed site settings")
		}
		m.writes++
		switch in.Type {
		case "manual":
			if _, err := tls.X509KeyPair([]byte(in.Certificate), []byte(in.PrivateKey)); err != nil || in.ImportType != "paste" || in.WebsiteSSLID != 0 {
				panic("bad manual binding")
			}
			if !m.blocked {
				m.active = 31 + m.writes
				m.certs[m.active] = in.Certificate
			}
		case "existed":
			if m.certs[in.WebsiteSSLID] == "" || in.PrivateKey != "" || in.Certificate != "" {
				panic("invalid restoration")
			}
			m.active = in.WebsiteSSLID
		default:
			panic("unexpected type")
		}
		if m.bind != nil && !m.blocked {
			m.bind(in.PrivateKey)
		}
		if m.loseRead {
			m.unreadable = true
		}
		if m.lost {
			return nil, context.DeadlineExceeded
		}
		data = `{"SSL":{"privateKey":"sample-secret"}}`
	default:
		return m.panelMock.RoundTrip(r)
	}
	return &http.Response{Request: r, StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":200,"data":` + data + "}"))}, nil
}

func TestPanelDeliveryFlow(t *testing.T) { testPanelDelivery(t, "") }

func testPanelDelivery(t *testing.T, binary string) {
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
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(90), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, rootKey.Public(), rootKey)
	check(err)
	root, err := x509.ParseCertificate(caDER)
	check(err)
	var issuedKey []byte
	issue := func() string {
		version := id.New()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(err)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"*.example.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, root, key.Public(), rootKey)
		check(err)
		leaf := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		fingerprint := fmt.Sprintf("%x", sha256.Sum256(der))
		raw, err := x509.MarshalPKCS8PrivateKey(key)
		check(err)
		private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
		issuedKey = private
		seal := func(raw []byte) []byte { v, err := box.Seal("certificate_version", version, raw); check(err); return v }
		exec(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
 VALUES($1,$2,'1',$3,$4,$5,$6,$7,$8)`, version, cert, fingerprint, seal(leaf), seal(private), seal(nil), tmpl.NotBefore, tmpl.NotAfter)
		exec("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", version, cert)
		return string(leaf)
	}
	mock := &deliveryMock{certs: map[int]string{31: issue()}, active: 31, version: "v2.6.1"}
	originalKey := issuedKey
	renewedLeaf := issue()
	server := New(db, box)
	defer server.StopRealtimeStreams()
	server.panelTransport = mock
	server.panelRoots = x509.NewCertPool()
	server.panelRoots.AddCert(root)
	ok := true
	server.panelProbe = func(_ context.Context, origin, host, fp string) bool { return ok && origin == "panel.example.org" }
	server.panelSample = func(_ context.Context, address, host, fp string) store.Layer {
		result := store.Layer{Status: "mismatch", Total: 1}
		if address == "panel.example.org" && !mock.blocked && !mock.originMismatch {
			result.Status = "verified"
			result.Matched = 1
		}
		return result
	}
	var repair func()
	if binary != "" {
		repair = attachOpenResty(t, binary, server, mock, originalKey, &ok)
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
		if strings.Contains(body, `"preflight"`) && want == 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("preflight response must not be cached")
		}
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
		check(json.Unmarshal([]byte(call(who, "panels", `{"action":"create","name":"Example","nodes":["杭州 2"],"origin":"https://panel.example.org:9443","apiKey":"local-key"}`, 200)), &p))
		return p.ID
	}
	panel := create(user)
	// Compatibility must be checkable before any writes are authorized.
	path := "panels/" + panel
	const preflight = `{"action":"preflight","revision":1,"siteId":11}`
	reads := mock.reads
	call(other, path, preflight, 409)
	call(user, path, `{"action":"preflight","revision":1}`, 422)
	call(user, path, `{"action":"preflight","revision":1,"siteId":11,"apiKey":"override"}`, 422)
	call(user, path, `{"action":"preflight","revision":1,"siteId":55}`, 409)
	call(user, path, `{"action":"preflight","revision":2,"siteId":11}`, 409)
	if reads != mock.reads {
		t.Fatal("invalid preflight contacted panel")
	}
	for _, tc := range []struct {
		version, wantVersion, issue string
		drift                       bool
	}{
		{"v2.6.1", "2.6.1", "", false},
		{"2.6.1", "2.6.1", "https", true},
		{"v2.6.2", "2.6.2", "version", false},
		{"sample-secret", "unknown", "unknown", false},
	} {
		mock.version, mock.drift = tc.version, tc.drift
		raw := call(user, path, preflight, 200)
		var result struct {
			SiteID, Revision                      int64
			PanelVersion, SupportedVersion, Issue string
			Checked                               time.Time
		}
		check(json.Unmarshal([]byte(raw), &result))
		if result.SiteID != 11 || result.Revision != 1 || result.Checked.IsZero() || result.PanelVersion != tc.wantVersion || result.SupportedVersion != "2.6.1" || result.Issue != tc.issue || strings.Contains(raw, "algorithm") {
			t.Fatalf("unexpected preflight %s", raw)
		}
	}
	mock.version = "v2.6.1"
	mock.remoteStep = "certificates"
	call(user, path, preflight, 422)
	mock.remoteStep = "replica"
	call(user, path, preflight, 409)
	mock.remoteStep = ""
	beforeLeaf := mock.certs[31]
	mock.certs[31] = renewedLeaf
	call(user, path, preflight, 409)
	mock.certs[31] = beforeLeaf
	var planCount int
	check(conn.QueryRow(ctx, "SELECT count(*) FROM panel_plans").Scan(&planCount))
	if mock.writes != 0 || planCount != 0 {
		t.Fatal("preflight created a plan or wrote to the panel")
	}
	server.SetPanelWriteIDs(panel)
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
			if result.State != state || result.Revision <= p.Revision {
				t.Fatal(raw)
			}
		}
		return result
	}
	// Nodes have overlapping IDs. A failed remote refresh must retain
	// both inventories and block confirmation until a full refresh succeeds.
	before := preview("follow", 200)
	mock.remoteStep = "certificates"
	call(user, "panels/"+panel, `{"action":"refresh","revision":1}`, 422)
	var inventory struct{ Panels []store.Panel }
	check(json.Unmarshal([]byte(call(user, "panels", "", 200)), &inventory))
	saved := inventory.Panels[0]
	if saved.FailedStep != "certificates@杭州 2" || len(saved.Snapshot.Nodes) != 1 || saved.Snapshot.Nodes[0].Sites[0].Primary != "app.remote.test" || saved.Snapshot.Sites[0].Primary != "app.example.org" || before.Scope.Site.Primary != "app.example.org" {
		t.Fatal("incomplete or merged snapshot")
	}
	mock.remoteStep = ""
	call(user, path, `{"action":"preflight","revision":2,"siteId":11}`, 409)
	action(before, "confirm", "conflict")
	preview("manual", 409)
	call(user, "panels/"+panel, `{"action":"refresh","revision":2}`, 200)
	mock.remoteStep = "missingMaster"
	preview("manual", 422)
	mock.remoteStep = "replica"
	preview("manual", 422)
	observe := preview("observe", 200)
	if len(observe.Scope.Source.Replicas) != 1 || observe.Scope.Source.Replicas[0] != "杭州 2" {
		t.Fatal("missing remote consumer")
	}
	mock.remoteStep = ""
	for _, version := range []string{"v2.6.2", "", "sample-secret"} {
		mock.version = version
		if plan := preview("manual", 200); plan.Writable || plan.Scope.HTTPS != nil || plan.Scope.PanelVersion == "" {
			t.Fatal("unverified version enabled writes")
		}
	}
	mock.version = "v2.6.1"
	p := action(preview("follow", 200), "confirm", "pending")
	if p.Scope.HTTPS == nil {
		t.Fatal("missing HTTPS snapshot")
	}
	send := func(who store.User, p store.PanelPlan, code int) {
		t.Helper()
		call(who, plans+"/"+p.ID, fmt.Sprintf(`{"action":"deploy","sameOrigin":true,"acknowledge":true,"revision":%d}`, p.Revision), code)
	}
	send(other, p, 409)
	server.SetPanelWriteIDs("")
	send(user, p, 422)
	server.SetPanelWriteIDs(panel)
	call(user, plans+"/"+p.ID, `{"action":"deploy","revision":2,"acknowledge":true}`, 422)
	ok = false
	send(user, p, 422)
	ok = true
	mock.remoteStep = "domains"
	incomplete := action(p, "deploy", "review")
	if incomplete.Reason != "read" || incomplete.Delivery != nil {
		t.Fatal("missing node allowed a deployment")
	}
	action(incomplete, "stop", "stopped")
	mock.remoteStep = ""
	p = action(preview("follow", 200), "confirm", "pending")
	mock.drift = true
	action(action(p, "deploy", "review"), "stop", "stopped")
	mock.drift = false
	p = action(preview("follow", 200), "confirm", "pending")
	original := mock.certs[31]
	mock.certs[31] = renewedLeaf
	ok = false
	changed := action(p, "deploy", "review")
	if changed.Reason != "changed" || changed.Delivery != nil {
		t.Fatal("did not pause after external change")
	}
	action(changed, "stop", "stopped")
	mock.certs[31] = original
	ok = true
	p = action(preview("follow", 200), "confirm", "pending")
	roots := server.panelRoots
	server.panelRoots = x509.NewCertPool()
	send(user, p, 422)
	server.panelRoots = roots
	m, err := db.PanelMaterial(store.WithActor(ctx, store.Actor{ID: user.ID, Role: "user"}), p)
	check(err)
	leaf, err := box.Open("certificate_version", p.Version, m.Leaf)
	check(err)
	if server.validPanelPair(p, leaf, []byte("not a private key")) {
		t.Fatal("invalid key")
	}
	if mock.writes != 0 {
		t.Fatal("preflight wrote")
	}
	initial := p
	mock.lost = true
	p = action(p, "deploy", "verified")
	if p.Delivery.Accepted || p.Delivery.Result != "applied" || len(p.Delivery.Samples) != 2 || p.Delivery.Samples[0].Public.Status != "mismatch" || mock.writes != 1 || mock.active == 31 {
		t.Fatal("lost response not reconciled")
	}
	send(user, initial, 409)
	send(user, p, 409)
	action(p, "enableFollow", "conflict")
	mock.lost = false
	p = action(p, "handoff", "acknowledged")
	if p.Following {
		t.Fatal("handoff enabled delivery")
	}
	p = action(p, "enableFollow", "acknowledged")
	if !p.Following {
		t.Fatal("missing follow")
	}
	scoped := store.WithActor(ctx, store.Actor{ID: user.ID, Role: "user"})
	refresh := func(p store.PanelPlan) store.PanelPlan { v, err := db.PanelPlan(scoped, p.ID); check(err); return v }
	check(server.followPanels(ctx))
	if mock.writes != 1 {
		t.Fatal("duplicate delivery")
	}
	renew := func() {
		issue()
		exec(`WITH j AS (INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,next_run_at)
 VALUES(gen_random_uuid(),'renew','succeeded','test',gen_random_uuid()::text,jsonb_build_object('certificate_id',$1::uuid),now()) RETURNING id),
 e AS (INSERT INTO workflow_executions(id,job_id,kind,certificate_id,trigger_type,status)
 SELECT gen_random_uuid(),id,'renew',$1,'scheduler','succeeded' FROM j RETURNING id)
 UPDATE certificate_versions SET issued_by_execution_id=(SELECT id FROM e)
 WHERE id=(SELECT current_certificate_version_id FROM certificates WHERE id=$1)`, cert)
	}
	renew()
	check(server.followPanels(ctx))
	check(server.followPanels(ctx))
	p = refresh(p)
	if !p.Following || mock.writes != 2 || p.Delivery.Action != "renew" {
		t.Fatal(p.State, p.Reason, mock.writes)
	}
	previous := mock.certs[32]
	mock.certs[32] = mock.certs[31]
	action(p, "restore", "conflict")
	mock.certs[32] = previous
	mock.originMismatch = true
	if binary != "" {
		mock.loseRead = true
	}
	p = action(p, "restore", "review")
	if binary != "" {
		mock.loseRead, mock.unreadable = false, false
		p = action(p, "readback", "review")
	}
	if p.Reason != "restore_failed" {
		t.Fatal("failed restore not recorded")
	}
	mock.originMismatch = false
	if repair != nil {
		repair()
	}
	p = action(p, "readback", "paused")
	if p.Following || mock.active != 32 || p.Reason != "restored" {
		t.Fatal("bad restore")
	}
	action(p, "stop", "stopped")
	p = action(preview("manual", 200), "confirm", "pending")
	mock.blocked = true
	p = action(p, "deploy", "review")
	if p.Reason != "unconfirmed" || p.Delivery.Result != "unknown" {
		t.Fatal(p)
	}
	p = action(p, "readback", "review")
	if mock.writes != 4 {
		t.Fatal("uncertain write was repeated")
	}
	action(p, "stop", "stopped")
	var total int
	check(conn.QueryRow(ctx, `SELECT count(*) FROM realtime_events WHERE topic='certificate.incident' AND payload->>'panelPlanId'=$1`, p.ID).Scan(&total))
	if total != 1 {
		t.Fatal("missing or duplicate alert", total)
	}
	check(conn.QueryRow(ctx, `SELECT count(*) FROM panel_attempts WHERE receipt::text LIKE '%PRIVATE KEY%' OR receipt::text LIKE '%sample-secret%'`).Scan(&total))
	if total != 0 {
		t.Fatal("sensitive receipt")
	}
	// Readback after an outage is read-only. A failed reload is visible even
	// when the panel has persisted the desired database binding.
	mock.blocked = false
	mock.loseRead = true
	p = action(preview("follow", 200), "confirm", "pending")
	p = action(p, "deploy", "review")
	mock.loseRead, mock.unreadable, mock.originMismatch = false, false, true
	p = action(p, "readback", "pending")
	if p.Reason != "origin" || mock.writes != 5 {
		t.Fatal("failed reload")
	}
	mock.originMismatch = false
	if repair != nil {
		repair()
	}
	p = action(p, "check", "verified")
	p = action(p, "handoff", "acknowledged")
	p = action(p, "enableFollow", "acknowledged")
	p = action(p, "pause", "paused")
	issue()
	check(server.followPanels(ctx))
	if refresh(p).Following || mock.writes != 5 {
		t.Fatal("paused plan executed")
	}
	action(p, "stop", "stopped")
	// A crash after the reservation cannot open another write window.
	p = action(preview("manual", 200), "confirm", "pending")
	p = refresh(p)
	p.Delivery = &store.PanelDelivery{Action: "deploy", Before: p.Scope, Attempt: p.Revision + 1, Result: "sending"}
	results := make(chan error, 2)
	for range 2 {
		go func(plan store.PanelPlan) { results <- db.BeginPanelDelivery(scoped, plan) }(p)
	}
	if first, second := <-results, <-results; (first == nil) == (second == nil) {
		t.Fatal(first, second)
	}
	p = refresh(p)
	action(p, "stop", "conflict")
	exec("UPDATE panel_plans SET updated_at=now()-interval '4 minutes' WHERE id=$1", p.ID)
	check(server.followPanels(ctx))
	p = refresh(p)
	if p.Reason != "unconfirmed" || mock.writes != 5 {
		t.Fatal("crash replay")
	}
	send(user, p, 409)
	action(p, "stop", "stopped")
	// A local rollback must not implicitly downgrade a site.
	p = action(preview("follow", 200), "confirm", "pending")
	p = action(p, "deploy", "verified")
	p = action(p, "handoff", "acknowledged")
	p = action(p, "enableFollow", "acknowledged")
	exec("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", initial.Version, cert)
	check(server.followPanels(ctx))
	if result := refresh(p); result.Following || result.State != "review" || mock.writes != 6 {
		t.Fatal("rollback delivered", result.State)
	}
	action(refresh(p), "stop", "stopped")
	p = action(preview("follow", 200), "confirm", "pending")
	p = action(p, "deploy", "verified")
	p = action(p, "handoff", "acknowledged")
	p = action(p, "enableFollow", "acknowledged")
	issue()
	check(server.followPanels(ctx))
	if result := refresh(p); result.Following || result.State != "review" || mock.writes != 7 {
		t.Fatal("unattributed version delivered", result.State)
	}
	action(refresh(p), "stop", "stopped")
	p = action(preview("follow", 200), "confirm", "pending")
	p = action(p, "deploy", "verified")
	p = action(p, "handoff", "acknowledged")
	p = action(p, "enableFollow", "acknowledged")
	action(p, "stop", "stopped")
	renew()
	check(server.followPanels(ctx))
	if refresh(p).Following || mock.writes != 8 {
		t.Fatal("stopped plan executed")
	}
}

func TestPanelReloadEvidence(t *testing.T) {
	for _, tc := range []struct {
		status       string
		fingerprints []string
		retry        bool
	}{
		{"partial", []string{"old", "new"}, true},
		{"mismatch", []string{"old"}, true},
		{"mismatch", []string{"other"}, false},
		{"partial", []string{"new", "other"}, false},
		{"partial", []string{"new", ""}, false},
		{"invalid", []string{"old"}, false},
		{"incomplete", []string{"old"}, false},
	} {
		layer := store.Layer{Status: tc.status, Total: len(tc.fingerprints)}
		for _, fp := range tc.fingerprints {
			layer.Addresses = append(layer.Addresses, store.Evidence{Fingerprint: fp})
		}
		if panelReloading(layer, "new", "old") != tc.retry {
			t.Fatal(tc)
		}
	}
}
