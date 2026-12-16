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
	"encoding/xml"
	"errors"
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
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

type fakeEdge struct {
	current         map[string]string
	uploads, writes int
	lost            bool
}

func (f *fakeEdge) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "demo-assets.oss-cn-shanghai.aliyuncs.com" {
		return f.oss(r)
	}
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	service := strings.Split(r.URL.Host, ".")[0]
	host := r.Form.Get("DomainName")
	target := service + "/" + host
	body := ""
	switch r.Form.Get("Action") {
	case "GetCallerIdentity":
		body = `{"AccountId":"account-test"}`
	case "GetUserCertificateDetail":
		body = fmt.Sprintf(`{"Id":"%s"}`, r.Form.Get("CertId"))
	case "UploadUserCertificate":
		f.uploads++
		body = fmt.Sprintf(`{"CertId":%d}`, 900+f.uploads)
	case "DescribeDomainCertificateInfo", "DescribeDcdnDomainCertificateInfo":
		current := f.current[target]
		if current == "" {
			current = "800"
		}
		field := "ServerCertificateStatus"
		if service == "dcdn" {
			field = "SSLProtocol"
		}
		body = fmt.Sprintf(`{"CertInfos":{"CertInfo":[{"DomainName":%q,"%s":"on","CertId":%q,"CertType":"cas","Status":"success","CertExpireTime":"2027-05-01T00:00:00Z"}]}}`, host, field, current)
	case "SetCdnDomainSSLCertificate", "SetDcdnDomainSSLCertificate":
		f.writes++
		if f.lost {
			return nil, context.DeadlineExceeded
		}
		f.current[target] = r.Form.Get("CertId")
		body = `{"RequestId":"local-test"}`
	default:
		panic("unexpected operation " + r.Form.Get("Action"))
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

func (f *fakeEdge) oss(r *http.Request) (*http.Response, error) {
	const host = "static.example.org"
	const target = "oss/" + host
	var body string
	switch r.Method {
	case "GET":
		cert := ""
		if id := f.current[target]; id != "" {
			cert = "<Certificate><Type>CAS</Type><CertId>" + id + "-cn-hangzhou</CertId><Status>Enabled</Status></Certificate>"
		}
		body = "<ListCnameResult><Bucket>demo-assets</Bucket><Owner>account-test</Owner><Cname><Domain>" + host + "</Domain><Status>Enabled</Status>" + cert + "</Cname><Cname><Domain>disabled.example.org</Domain><Status>Disabled</Status></Cname></ListCnameResult>"
	case "POST":
		var payload struct {
			Domain   string `xml:"Cname>Domain"`
			CertID   string `xml:"Cname>CertificateConfiguration>CertId"`
			Previous string `xml:"Cname>CertificateConfiguration>PreviousCertId"`
			Force    bool   `xml:"Cname>CertificateConfiguration>Force"`
		}
		if err := xml.NewDecoder(r.Body).Decode(&payload); err != nil {
			return nil, err
		}
		old := f.current[target]
		if payload.Domain != host || (old == "") != payload.Force || (old != "" && payload.Previous != old+"-cn-hangzhou") || !strings.HasSuffix(payload.CertID, "-cn-hangzhou") {
			panic("unsafe OSS switch")
		}
		f.writes++
		f.current[target] = strings.TrimSuffix(payload.CertID, "-cn-hangzhou")
		if f.lost {
			return nil, context.DeadlineExceeded
		}
	default:
		panic("unexpected OSS action")
	}
	return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"X-Oss-Request-Id": {"oss-test"}}}, nil
}

func TestEdgeFlow(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dsn := testdb.Schema(t)
	user, other, cred, revision, cert := id.New(), id.New(), id.New(), id.New(), id.New()
	ctx := store.WithActor(t.Context(), store.Actor{ID: user, Role: "user"})
	db, err := store.New(ctx, dsn)
	check(err)
	defer db.Close()
	check(db.Migrate(ctx, dsn))
	conn, err := pgx.Connect(ctx, dsn)
	check(err)
	defer func() { _ = conn.Close(ctx) }()
	exec := func(sql string, args ...any) { t.Helper(); _, err := conn.Exec(ctx, sql, args...); check(err) }
	exec("INSERT INTO users(id,email,password_hash,role) VALUES($1,'edge@example.test','unused','user'),($2,'admin@example.test','unused','admin')", user, other)
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	data, err := box.Seal("cloud_credential_version", revision, []byte(`{"access_key_id":"test","access_key_secret":"test"}`))
	check(err)
	check(db.CreateCloudCredential(ctx, cred, revision, domain.CreateCloudCredentialInput{Name: "Aliyun test"}, "test", "test", data))
	exec("INSERT INTO certificates(id,owner_user_id,name,key_algorithm,challenge_type,status) VALUES($1,$2,'example.org','ecdsa_p256','dns_01','issued')", cert, user)
	exec("INSERT INTO certificate_domains(id,certificate_id,domain,position) VALUES(gen_random_uuid(),$1,'*.example.org',0)", cert)
	issue := func() string {
		version := id.New()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(err)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"*.example.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
		check(err)
		seal := func(raw []byte) []byte { v, err := box.Seal("certificate_version", version, raw); check(err); return v }
		exec(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
 VALUES($1,$2,'1',$3,$4,$5,$6,$7,$8)`, version, cert, fmt.Sprintf("%x", sha256.Sum256(der)), seal(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), seal([]byte("mock")), seal(nil), tmpl.NotBefore, tmpl.NotAfter)
		exec("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", version, cert)
		return version
	}
	original := issue()
	mock := &fakeEdge{current: map[string]string{}}
	old := http.DefaultTransport
	http.DefaultTransport = mock
	defer func() { http.DefaultTransport = old }()
	server := New(db, box)
	defer server.StopRealtimeStreams()
	router := server.Router()
	rawRequest := func(owner, body string, want int) []byte {
		t.Helper()
		session, err := db.CreateSession(ctx, store.User{ID: owner}, time.Hour)
		check(err)
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/v1/edges", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "access_key") || strings.Contains(w.Body.String(), revision) || (owner == other && strings.Contains(w.Body.String(), cert)) {
			t.Fatal("information leak")
		}
		return w.Body.Bytes()
	}
	request := func(owner, body string, want int) store.EdgePlan {
		t.Helper()
		raw := rawRequest(owner, body, want)
		var result store.EdgePlan
		if want == 200 {
			check(json.Unmarshal(raw, &result))
		}
		return result
	}
	preview := func(product, host string, want int) store.EdgePlan {
		t.Helper()
		return request(user, fmt.Sprintf(`{"action":"preview","credential":%q,"certificate":%q,"host":%q,"product":%q,"follow":true}`, cred, cert, host, product), want)
	}
	action := func(id, verb string) string { return fmt.Sprintf(`{"action":%q,"id":%q}`, verb, id) }
	run := func(state string) store.EdgePlan {
		t.Helper()
		p, err := db.ClaimEdge(ctx)
		check(err)
		if _, err = db.ClaimEdge(ctx); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("expected a single active lease")
		}
		request(user, action(p.ID, "cancel"), 409)
		server.processEdge(ctx, &p, func(_ context.Context, host, fp string) store.Layer {
			if host != p.Host || fp != p.Fingerprint {
				t.Fatal("wrong public check")
			}
			return store.Layer{Status: "partial", Total: 7, Matched: 6}
		})
		check(db.FinishEdge(ctx, p))
		result, err := db.EdgePlan(ctx, p.ID)
		check(err)
		if result.State != state {
			t.Fatalf("expected %s, got %+v", state, result)
		}
		return result
	}
	preview("cdn", "example.org", 422)
	preview("cdn", "*.example.org", 422)
	host := "www.example.org"
	expired := preview("cdn", host, 200)
	exec("UPDATE edge_plans SET expires_at=now() WHERE id=$1", expired.ID)
	request(user, action(expired.ID, "confirm"), 409)
	first := preview("cdn", host, 200)
	conflict := preview("cdn", host, 200)
	request(other, action(first.ID, "confirm"), 409)
	request(other, "", 200)
	mock.current["cdn/"+host] = "802"
	request(user, action(first.ID, "confirm"), 409)
	mock.current["cdn/"+host] = "800"
	request(user, action(first.ID, "confirm"), 200)
	request(user, action(first.ID, "confirm"), 200)
	request(user, action(conflict.ID, "confirm"), 409)
	if mock.uploads+mock.writes != 0 {
		t.Fatal("preview or confirmation wrote to cloud")
	}
	p := run("active")
	if p.Desired != "901" || p.Observed.ID != "901" || p.Sample.Status != "partial" || mock.uploads != 1 || mock.writes != 1 {
		t.Fatalf("bad deployment: %+v", p)
	}
	request(user, "", 200)
	exec("UPDATE edge_plans SET checked_at=now()-interval '13 hours' WHERE id=$1", first.ID)
	stale, err := db.EdgePlan(ctx, first.ID)
	check(err)
	if !stale.Stale || stale.Checked == nil {
		t.Fatal("old public evidence not expired")
	}
	request(user, action(first.ID, "check"), 200)
	run("active")
	second := preview("dcdn", host, 200)
	request(user, action(second.ID, "confirm"), 200)
	mock.lost = true
	run("checking")
	mock.current["dcdn/"+host] = "901"
	mock.lost = false
	exec("UPDATE edge_plans SET next_at=now() WHERE state='checking'")
	run("active")
	if mock.writes != 2 || mock.uploads != 1 {
		t.Fatal("unexpected repeat upload or update")
	}
	request(user, action(second.ID, "cancel"), 200)
	third := preview("cdn", "static.example.org", 200)
	request(user, action(third.ID, "confirm"), 200)
	request(user, action(third.ID, "cancel"), 200)
	issue()
	check(db.ScheduleEdges(ctx))
	check(db.ScheduleEdges(ctx))
	p = run("active")
	if len(p.History) != 1 || p.History[0].ID != original || p.History[0].Asset != "901" || !p.Current || p.Stale {
		t.Fatal("version history mismatch")
	}
	if p.Baseline.ID != "901" || p.Desired != "902" || mock.writes != 3 || mock.uploads != 2 {
		t.Fatal("renewal not delivered")
	}
	exec("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", original, cert)
	check(db.ScheduleEdges(ctx))
	p, err = db.EdgePlan(ctx, first.ID)
	check(err)
	if p.State != "review" || p.Reason != "rollback" {
		t.Fatal("unapproved downgrade")
	}
	request(user, action(first.ID, "cancel"), 200)
	fourth := preview("cdn", host, 200)
	request(user, action(fourth.ID, "confirm"), 200)
	mock.current["cdn/"+host] = "777"
	run("review")
	request(user, action(fourth.ID, "cancel"), 200)
	// A crash after persisting intent must only cause readback, not a second Set.
	crash := preview("cdn", host, 200)
	request(user, action(crash.ID, "confirm"), 200)
	leased, err := db.ClaimEdge(ctx)
	check(err)
	check(db.BeginEdgeSwitch(ctx, leased, "901"))
	exec("UPDATE edge_plans SET lease_until=now(),deadline=now() WHERE id=$1", crash.ID)
	late := run("review")
	if late.Reason != "timeout" {
		t.Fatal("lost response should time out")
	}
	leased.State = "active"
	check(db.FinishEdge(ctx, leased))
	late, err = db.EdgePlan(ctx, crash.ID)
	check(err)
	if late.State != "review" {
		t.Fatal("old lease overwrote newer result")
	}
	request(user, action(crash.ID, "cancel"), 200)
	// OSS discovery and preview only read the selected account's bucket.
	ossRequest := func(verb, host string) string {
		return fmt.Sprintf(`{"action":%q,"credential":%q,"certificate":%q,"host":%q,"product":"oss","bucket":"demo-assets","region":"cn-shanghai","follow":true}`, verb, cred, cert, host)
	}
	const name = "static.example.org"
	list := ossRequest("domains", "")
	rawRequest(other, list, 422)
	if body := strings.TrimSpace(string(rawRequest(user, list, 200))); body != `{"domains":["static.example.org"]}` {
		t.Fatal(body)
	}
	preview("oss", name, 422)
	request(user, strings.Replace(list, "oss", "cdn", 1), 422)
	request(user, ossRequest("preview", "missing.example.org"), 422)
	request(user, ossRequest("preview", "disabled.example.org"), 422)
	setup := request(user, ossRequest("preview", name), 200)
	if setup.Baseline.Kind != "none" || setup.Region != "cn-shanghai" || setup.Bucket != "demo-assets" {
		t.Fatal(setup)
	}
	request(user, action(setup.ID, "confirm"), 422)
	approve := fmt.Sprintf(`{"action":"confirm","id":%q,"acknowledgeFirstInstall":true}`, setup.ID)
	mock.current["oss/"+name] = "777"
	request(user, approve, 409)
	mock.current["oss/"+name] = ""
	request(user, approve, 200)
	request(user, ossRequest("preview", name), 409)
	if mock.writes != 3 || mock.uploads != 2 {
		t.Fatal("preview mutated cloud")
	}
	installed := run("active")
	if installed.Request != "oss-test" || installed.Observed.ID != "901" || mock.writes != 4 || mock.uploads != 2 {
		t.Fatal(installed)
	}
	request(user, action(setup.ID, "check"), 200)
	run("active")
	issue()
	check(db.ScheduleEdges(ctx))
	mock.lost = true
	renewed := run("active")
	mock.lost = false
	if renewed.Baseline.ID != "901" || renewed.Observed.ID != "903" || len(renewed.History) != 1 || mock.writes != 5 || mock.uploads != 3 {
		t.Fatal(renewed)
	}
	issue()
	check(db.ScheduleEdges(ctx))
	mock.current["oss/"+name] = "777"
	if res := run("review"); res.Reason != "changed" {
		t.Fatal(res)
	}
	request(user, action(setup.ID, "cancel"), 200)
	check(db.ScheduleEdges(ctx))
	rotated := preview("cdn", host, 200)
	request(user, action(rotated.ID, "confirm"), 200)
	exec("UPDATE cloud_credentials SET status='disabled' WHERE id=$1", cred)
	if res := run("review"); res.Reason != "account" {
		t.Fatal("disabled credential remained usable")
	}
	var n int
	check(conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM jobs)+(SELECT count(*) FROM certificate_deployments)`).Scan(&n))
	if n != 0 || mock.writes != 5 || mock.uploads != 3 {
		t.Fatal("unexpected side effect")
	}
}
