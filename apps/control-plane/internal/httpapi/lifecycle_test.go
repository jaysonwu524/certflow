package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/regenbio/certflow/apps/control-plane/internal/cloudprovider/aliyun"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/deployment"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/issuance"
	"github.com/regenbio/certflow/apps/control-plane/internal/job"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

// Exercise the actual Aliyun adapters, including the read before a listener
// write, without sending HTTP requests outside the test process.
type localProviders struct {
	edge              *fakeEdge
	orders            int
	assetFP           []string
	sans              string
	scanFailed        bool
	until             string
	fp                string
	ca                *ecdsa.PrivateKey
	leaf              []byte
	txt               string
	validated         bool
	cleanups          int
	uploaded          []string
	uploadAttempts    int
	lookupUnavailable bool
	installed         map[string]string
	writes            int
	failOnce          bool
	dnsDown           bool
}

func (a *localProviders) RoundTrip(req *http.Request) (*http.Response, error) {
	if a.edge != nil {
		switch req.URL.Host {
		case "cdn.aliyuncs.com", "dcdn.aliyuncs.com", "demo-assets.oss-cn-shanghai.aliyuncs.com", "sts.aliyuncs.com":
			return a.edge.RoundTrip(req)
		}
	}
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
	}
	if req.URL.Host == "ca.invalid" {
		return a.acme(req)
	}
	if err := req.ParseForm(); err != nil {
		return nil, err
	}
	listener := req.Form.Get("ListenerId")
	code, body := 200, "{}"
	switch action := req.Form.Get("Action"); action {
	case "GetCallerIdentity":
		body = `{"AccountId":"tenant-1"}`
	case "ListLoadBalancers":
		if a.scanFailed {
			return nil, context.DeadlineExceeded
		}
		body = `{"LoadBalancers":[{"LoadBalancerId":"lb","LoadBalancerName":"test"}]}`
	case "GetUserCertificateDetail":
		if a.lookupUnavailable {
			code, body = 400, `{"Code":"InvalidAction.NotFound","Message":"The specified api is not found."}`
			break
		}
		if req.Form.Get("CertFilter") != "true" || req.Form.Get("CertId") == "" {
			return nil, fmt.Errorf("expected a metadata-only certificate lookup")
		}
		names := a.sans
		if names == "" {
			names = "example.org"
		}
		body = fmt.Sprintf(`{"Id":%s,"Sans":%q,"EndDate":%q,"Sha256Fingerprint":%q}`, req.Form.Get("CertId"), names, a.until, a.fp)
	case "DescribeDomains":
		if a.dnsDown {
			return nil, context.DeadlineExceeded
		}
		body = `{"Domains":{"Domain":[{"DomainName":"example.org"}]}}`
	case "DescribeDomainRecords":
		if a.txt != "" {
			body = fmt.Sprintf(`{"DomainRecords":{"Record":[{"RecordId":"txt","RR":"_acme-challenge","Type":"TXT","Value":%q}]}}`, a.txt)
		}
	case "AddDomainRecord":
		a.txt = req.Form.Get("Value")
		body = `{"RecordId":"txt"}`
	case "DeleteDomainRecord":
		a.txt = ""
		a.cleanups++
	case "ListListeners":
		body = `{"Listeners":[{"LoadBalancerId":"lb","ListenerId":"a","ListenerPort":443,"ListenerProtocol":"HTTPS"},{"LoadBalancerId":"lb","ListenerId":"b","ListenerPort":443,"ListenerProtocol":"HTTPS"},{"LoadBalancerId":"lb","ListenerId":"c","ListenerPort":443,"ListenerProtocol":"HTTPS"}]}`
		if a.edge != nil {
			body = strings.TrimSuffix(body, "]}") + `,{"LoadBalancerId":"lb","ListenerId":"d","ListenerPort":443,"ListenerProtocol":"HTTPS"}]}`
		}
	case "UploadUserCertificate":
		a.uploadAttempts++
		block, _ := pem.Decode([]byte(req.Form.Get("Cert")))
		if block == nil {
			return nil, fmt.Errorf("missing upload certificate")
		}
		a.assetFP = append(a.assetFP, fmt.Sprintf("%x", sha256.Sum256(block.Bytes)))
		if slices.Contains(a.uploaded, req.Form.Get("Name")) {
			code, body = 400, `{"Code":"DuplicateName","Message":"Certificate name already exists"}`
			break
		}
		a.uploaded = append(a.uploaded, req.Form.Get("Name"))
		body = fmt.Sprintf(`{"CertId":%d}`, len(a.uploaded))
	case "GetListenerAttribute":
		body = fmt.Sprintf(`{"LoadBalancerId":"lb","ListenerStatus":"Running","ListenerPort":443,"ListenerProtocol":"HTTPS","Certificates":[{"CertificateId":%q,"IsDefault":true}]}`, a.installed[listener])
	case "UpdateListenerAttribute":
		if listener == "b" && a.failOnce {
			a.failOnce = false
			code, body = 400, `{"Code":"InvalidListener","Message":"listener unavailable"}`
		} else {
			a.writes++
			a.installed[listener] = req.Form.Get("Certificates.1.CertificateId")
		}
	default:
		return nil, fmt.Errorf("unexpected RPC %q", action)
	}
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

// A minimal ACME directory signs the worker's actual CSR after DNS-01.
func (a *localProviders) acme(req *http.Request) (*http.Response, error) {
	h := make(http.Header)
	h.Set("Replay-Nonce", id.New())
	code, body := 200, "{}"
	switch req.URL.Path {
	case "/directory":
		body = `{"newNonce":"https://ca.invalid/nonce","newAccount":"https://ca.invalid/account","newOrder":"https://ca.invalid/new-order"}`
	case "/nonce":
	case "/account":
		h.Set("Location", "https://ca.invalid/user")
		body = `{"status":"valid"}`
	case "/new-order":
		a.orders++
		a.validated = false
		code = 201
		h.Set("Location", "https://ca.invalid/order")
		body = `{"status":"pending","authorizations":["https://ca.invalid/auth"],"finalize":"https://ca.invalid/finalize"}`
	case "/auth":
		body = `{"status":"pending","identifier":{"type":"dns","value":"example.org"},"challenges":[{"type":"dns-01","url":"https://ca.invalid/challenge","token":"test","status":"pending"}]}`
		if a.validated {
			body = `{"status":"valid","identifier":{"type":"dns","value":"example.org"}}`
		}
	case "/challenge":
		if a.txt == "" {
			return nil, fmt.Errorf("missing TXT record")
		}
		a.validated = true
		body = `{"type":"dns-01","status":"valid","url":"https://ca.invalid/challenge"}`
	case "/order":
		h.Set("Location", "https://ca.invalid/order")
		body = `{"status":"ready","finalize":"https://ca.invalid/finalize"}`
	case "/finalize":
		var jws struct{ Payload string }
		if err := json.NewDecoder(req.Body).Decode(&jws); err != nil {
			return nil, err
		}
		data, err := base64.RawURLEncoding.DecodeString(jws.Payload)
		if err != nil {
			return nil, err
		}
		var order struct{ CSR string }
		if err = json.Unmarshal(data, &order); err != nil {
			return nil, err
		}
		raw, err := base64.RawURLEncoding.DecodeString(order.CSR)
		if err != nil {
			return nil, err
		}
		csr, err := x509.ParseCertificateRequest(raw)
		if err != nil {
			return nil, err
		}
		if err = csr.CheckSignature(); err != nil {
			return nil, err
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(int64(a.cleanups)), DNSNames: csr.DNSNames, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, 90)}
		issuer := &x509.Certificate{PublicKey: &a.ca.PublicKey}
		a.leaf, err = x509.CreateCertificate(rand.Reader, template, issuer, csr.PublicKey, a.ca)
		if err != nil {
			return nil, err
		}
		body = `{"status":"valid","certificate":"https://ca.invalid/leaf"}`
	case "/leaf":
		body = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.leaf}))
	default:
		return nil, fmt.Errorf("unexpected ACME path %s", req.URL.Path)
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// Stop after the worker commits its first result so the test needs no sleeps.
type oneJob struct {
	cancel       context.CancelFunc
	kind, status string
}

func (*oneJob) JobStarted(string)    {}
func (*oneJob) SetJobQueueDepth(int) {}
func (o *oneJob) JobFinished(kind, status string, _ time.Duration) {
	o.kind, o.status = kind, status
	o.cancel()
}

type lifecycleFixture struct {
	user, acme, cloud, dns string
	ctx                    context.Context
	db                     *store.Store
	conn                   *pgx.Conn
	server                 *Server
	alb                    *localProviders
	request                func(string, string, any, int, any)
	run                    func(string) string
	check                  func(error)
}

func newLifecycleFixture(t *testing.T) lifecycleFixture {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dsn := testdb.Schema(t)
	user, acme, cloud, version, dns := id.New(), id.New(), id.New(), id.New(), id.New()
	ctx := store.WithActor(t.Context(), store.Actor{ID: user, Role: "user"})
	db, err := store.New(ctx, dsn)
	check(err)
	t.Cleanup(db.Close)
	check(db.Migrate(ctx, dsn))
	conn, err := pgx.Connect(ctx, dsn)
	check(err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	_, err = conn.Exec(ctx, `INSERT INTO users(id,email,password_hash,role) VALUES($1,'local@example.org','unused','user')`, user)
	check(err)
	// Queue a second channel locally without starting any delivery workers.
	check(db.SavePersonalWebhookSettings(ctx, true, []byte("test-only")))
	session, err := db.CreateSession(ctx, store.User{ID: user}, time.Hour)
	check(err)
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	data, err := box.Seal("cloud_credential_version", version, []byte(`{"access_key_id":"test","access_key_secret":"test"}`))
	check(err)
	check(db.CreateCloudCredential(ctx, cloud, version, domain.CreateCloudCredentialInput{Name: "cloud"}, "test", "test", data))
	check(db.CreateDNSAccount(ctx, dns, domain.CreateDNSAccountInput{Name: "dns", CloudCredentialID: cloud, AllowedZones: []string{"example.org"}}))
	accountKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	raw, err := x509.MarshalECPrivateKey(accountKey)
	check(err)
	sealed, err := box.Seal("acme_account", acme, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}))
	check(err)
	check(db.CreateACMEAccount(ctx, acme, domain.CreateACMEAccountInput{Name: "acme", DirectoryURL: "https://ca.invalid/directory", PrivateKeyAlgorithm: "ecdsa_p256"}, sealed, ""))
	ca, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	alb := &localProviders{ca: ca, installed: map[string]string{}, failOnce: true}
	old := http.DefaultTransport
	http.DefaultTransport = alb
	t.Cleanup(func() { http.DefaultTransport = old })
	server := New(db, box)
	t.Cleanup(server.StopRealtimeStreams)
	router := server.Router()
	request := func(method, path string, input any, status int, out any) {
		t.Helper()
		data, err := json.Marshal(input)
		check(err)
		r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		if out != nil {
			check(json.Unmarshal(w.Body.Bytes(), out))
		}
	}
	issue := issuance.New(db, box).Handle
	run := func(kind string) string {
		t.Helper()
		jobCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		observer := &oneJob{cancel: cancel}
		w := job.New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), observer)
		w.Register("issue", issue)
		w.Register("renew", issue)
		w.Register("deploy", deployment.New(db, box).Handle)
		w.Run(jobCtx)
		if observer.kind != kind {
			t.Fatalf("expected job %q, got %q", kind, observer.kind)
		}
		return observer.status
	}
	return lifecycleFixture{
		user: user, acme: acme, cloud: cloud, dns: dns, ctx: ctx, db: db, conn: conn,
		server: server, alb: alb, request: request, run: run, check: check,
	}
}

func TestLifecycleAPIAndWorker(t *testing.T) {
	f := newLifecycleFixture(t)
	user, acme, cloud, dns := f.user, f.acme, f.cloud, f.dns
	ctx, db, conn, server, alb := f.ctx, f.db, f.conn, f.server, f.alb
	request, run, check := f.request, f.run, f.check
	var err error
	var issuers struct{ Data []domain.ACMEAccountSummary }
	request("GET", "/acme-accounts?scope=mine", nil, 200, &issuers)
	if len(issuers.Data) != 1 || issuers.Data[0].ID != acme {
		t.Fatal("own issuer unavailable")
	}
	var sites []string
	for _, listener := range []string{"a", "b", "c"} {
		site := domain.CreateDeploymentTargetInput{Name: listener, CloudCredentialID: cloud, RegionID: "test", LoadBalancerID: "lb", ListenerID: listener}
		var result struct{ ID string }
		request("POST", "/deployment-targets", site, 201, &result)
		sites = append(sites, result.ID)
		site.Name = "site-" + listener
		request("PATCH", "/deployment-targets/"+result.ID, site, 204, nil)
	}
	input := domain.CreateCertificateInput{Name: "example.org", Domains: []string{"example.org"}, AcmeAccountID: acme, DefaultDNSAccountID: dns, KeyAlgorithm: "ecdsa_p256", AutoRenew: true, DeploymentTargetIDs: sites[:2], ManualTargetIDs: sites[2:], RequestID: id.New()}
	var cert struct{ ID string }
	request("POST", "/certificates", input, 201, &cert)
	var replay struct{ ID string }
	request("POST", "/certificates", input, 201, &replay)
	if replay.ID != cert.ID {
		t.Fatal("duplicate order")
	}
	duplicate := input
	duplicate.RequestID = id.New()
	request("POST", "/certificates", duplicate, 409, nil)
	changed := input
	changed.Name = "different"
	request("POST", "/certificates", changed, 409, nil)
	path := "/certificates/" + cert.ID
	request("POST", path+"/lifecycle", map[string]any{"action": "enable", "renewBeforeDays": 25}, 204, nil)
	request("POST", path+"/lifecycle", map[string]any{"action": "enable", "renewBeforeDays": 91}, 422, nil)
	checkDeliveries := func() {
		t.Helper()
		for range 2 {
			if status := run("deploy"); status != "succeeded" {
				t.Fatalf("site sync: %s", status)
			}
		}
	}
	if run("issue") != "succeeded" {
		list, _ := db.ListExecutions(ctx)
		t.Fatalf("issue failed: %+v", list)
	}
	first, second := run("deploy"), run("deploy")
	if first == second || len(alb.uploaded) != 1 || alb.installed["a"] != "1" || alb.installed["b"] != "" {
		t.Fatalf("first delivery %s %s: %+v", first, second, alb)
	}
	var relations domain.CertificateRelations
	request("GET", path+"/relations", nil, 200, &relations)
	if len(relations.Deployments) != 3 {
		t.Fatalf("missing sites: %+v", relations)
	}
	for _, d := range relations.Deployments {
		if d.TargetID == sites[1] && (d.Status != "failed" || d.LastError == "") {
			t.Fatalf("missing failure: %+v", d)
		}
	}
	var snapshot store.WorkspaceSnapshot
	request("GET", "/workspace?filter=attention", nil, 200, &snapshot)
	if snapshot.Counts.Attention != 1 || len(snapshot.Data) != 1 || snapshot.Data[0].ID != cert.ID ||
		len(snapshot.Data[0].Sites) != 3 || snapshot.Data[0].RenewBeforeDays != 25 || alb.uploadAttempts != 1 || alb.writes != 1 {
		t.Fatalf("unexpected workspace after partial deployment: %+v", snapshot)
	}
	request("GET", "/workspace?page=0", nil, 400, nil)
	request("GET", "/workspace?filter=unknown", nil, 400, nil)
	sync := map[string]string{"action": "sync", "targetId": sites[1]}
	// A missing API action must not cause another upload of the same version.
	alb.lookupUnavailable = true
	request("POST", path+"/lifecycle", sync, 204, nil)
	if run("deploy") == "succeeded" || alb.uploadAttempts != 1 || alb.writes != 1 {
		t.Fatal("failed certificate lookup should stop deployment without cloud writes")
	}
	alb.lookupUnavailable = false
	for range 2 {
		request("POST", path+"/lifecycle", sync, 204, nil)
		request("POST", path+"/lifecycle", sync, 409, nil)
		if run("deploy") != "succeeded" {
			t.Fatal("retry failed")
		}
	}
	request("GET", "/workspace?filter=attention", nil, 200, &snapshot)
	if snapshot.Counts.Attention != 0 || snapshot.Counts.All != 1 || len(snapshot.Data) != 0 {
		t.Fatalf("recovered site still needs attention: %+v", snapshot)
	}
	if len(alb.uploaded) != 1 || alb.writes != 2 || alb.installed["b"] != "1" {
		t.Fatalf("redundant cloud write: %+v", alb)
	}
	_, err = conn.Exec(ctx, "UPDATE certificate_versions SET not_after=now()+interval '20 days'; UPDATE automation_tasks SET next_run_at=now()")
	check(err)
	count, err := db.QueueDueAutomationTasks(ctx)
	check(err)
	if count != 1 {
		t.Fatalf("renewal queue: %d", count)
	}
	// Force a temporary DNS outage and advance the queue instead of sleeping.
	alb.dnsDown = true
	for _, minutes := range []int{1, 5, 15, 60, 240} {
		if run("renew") != "retry" {
			t.Fatal("temporary DNS failure did not retry")
		}
		var delay int
		check(conn.QueryRow(ctx, "SELECT extract(epoch FROM next_run_at-updated_at)::int FROM jobs WHERE kind='renew' AND status='queued'").Scan(&delay))
		if delay != minutes*60 {
			t.Fatalf("renewal retry delay %d, want %d", delay, minutes*60)
		}
		_, err = conn.Exec(ctx, "UPDATE jobs SET next_run_at=now() WHERE kind='renew' AND status='queued'")
		check(err)
	}
	var notices int
	check(conn.QueryRow(ctx, "SELECT count(*) FROM realtime_events WHERE topic='certificate.incident' AND payload->>'kind'='renew'").Scan(&notices))
	if notices != 0 || run("renew") != "failed" {
		t.Fatal("unexpected terminal renewal status or early incident")
	}
	check(conn.QueryRow(ctx, "SELECT count(*) FROM realtime_events WHERE topic='certificate.status' AND status='issued'").Scan(&notices))
	if notices != 1 {
		t.Fatal("failed renewal incorrectly announced a new certificate")
	}
	alb.dnsDown = false
	_, err = conn.Exec(ctx, "UPDATE automation_tasks SET next_run_at=now()")
	check(err)
	count, err = db.QueueDueAutomationTasks(ctx)
	check(err)
	if count != 1 || run("renew") != "succeeded" {
		t.Fatal("renewal delivery failed")
	}
	checkDeliveries()
	if len(alb.uploaded) != 2 || alb.uploaded[0] == alb.uploaded[1] || alb.writes != 4 || alb.installed["a"] != "2" || alb.installed["b"] != "2" {
		t.Fatalf("renewal fan-out: %+v", alb)
	}
	if alb.cleanups != 2 || alb.txt != "" {
		t.Fatalf("DNS cleanup count %d", alb.cleanups)
	}
	request("GET", path+"/relations", nil, 200, &relations)
	for _, d := range relations.Deployments {
		if d.TargetID == sites[2] {
			if d.AutoDeploy || d.LastDeployedAt != nil || alb.installed["c"] != "" {
				t.Fatal("manual site received automatic delivery")
			}
			continue
		}
		if d.Fingerprint != fmt.Sprintf("%x", sha256.Sum256(alb.leaf)) || d.Status != "succeeded" || d.LastError != "" {
			t.Fatalf("stale site: %+v", d)
		}
	}

	// Replay work left behind after a version has already advanced.
	_, err = conn.Exec(ctx, `UPDATE jobs SET status='queued',next_run_at=now() WHERE kind='renew' AND status='succeeded'`)
	check(err)
	if run("renew") != "succeeded" || alb.cleanups != 2 {
		t.Fatal("renewal retry created another ACME order")
	}
	var latest domain.CertificateDetail
	request("GET", path, nil, 200, &latest)
	if latest.Status != "issued" {
		t.Fatalf("renewal replay changed status: %s", latest.Status)
	}
	_, err = conn.Exec(ctx, `UPDATE jobs SET status='queued',next_run_at=now()
	    WHERE id=(SELECT id FROM jobs WHERE kind='deploy' ORDER BY created_at LIMIT 1)`)
	check(err)
	if run("deploy") != "failed" || alb.writes != 4 || len(alb.uploaded) != 2 {
		t.Fatal("stale deployment reached provider")
	}

	// Check drift on only one listener and avoid writes to the other.
	var versions struct {
		Data []domain.CertificateVersionSummary
	}
	request("GET", path+"/versions", nil, 200, &versions)
	if len(versions.Data) != 2 {
		t.Fatal("missing versions")
	}
	var inventory struct {
		Data []domain.DeploymentTargetSummary
	}
	request("GET", "/deployment-targets", nil, 200, &inventory)
	if len(inventory.Data) != 3 || inventory.Data[0].CertificateID != cert.ID || inventory.Data[0].InstalledUntil != nil {
		t.Fatalf("missing site health: %+v", inventory)
	}
	request("POST", path+"/lifecycle", map[string]string{"action": "pause", "targetId": sites[0]}, 204, nil)
	request("POST", path+"/lifecycle", map[string]string{"action": "sync", "targetId": sites[0]}, 409, nil)
	request("POST", path+"/lifecycle", map[string]string{"action": "resume", "targetId": sites[0]}, 204, nil)
	alb.installed["a"] = "outside"
	_, err = conn.Exec(ctx, "UPDATE jobs SET updated_at=now()-interval '7 hours' WHERE kind='deploy'")
	check(err)
	for _, want := range []int{2, 0} {
		n, err := db.QueueSiteInspections(ctx)
		check(err)
		if n != want {
			t.Fatalf("scheduled %d inspections, want %d", n, want)
		}
	}
	checkDeliveries()
	if alb.writes != 5 || alb.installed["a"] != "2" {
		t.Fatal("inspection failed to selectively fix drift")
	}
	var activity struct {
		Data []struct{ ID, Status, TargetID string }
	}
	request("GET", "/workspace/activity?certificateId="+cert.ID+"&targetId="+sites[1], nil, 200, &activity)
	recovered := false
	for _, item := range activity.Data {
		if item.TargetID != sites[1] {
			t.Fatal("wrong target")
		}
		recovered = recovered || item.Status == "recovered"
	}
	if !recovered {
		t.Fatalf("missing recovery: %+v", activity)
	}
	var incidents, recoveries int
	for _, kind := range []string{"deploy", "renew"} {
		check(conn.QueryRow(ctx, `SELECT count(*) FILTER(WHERE e.status='failed'),count(*) FILTER(WHERE e.status='recovered')
 FROM realtime_events e JOIN notification_deliveries d ON d.realtime_event_id=e.id AND d.channel='email'
 WHERE e.topic='certificate.incident' AND e.owner_user_id=$1 AND e.payload->>'kind'=$2`, user, kind).Scan(&incidents, &recoveries))
		if incidents != 1 || recoveries != 1 {
			t.Fatalf("%s failure and recovery notifications: %d %d", kind, incidents, recoveries)
		}
	}
	check(conn.QueryRow(ctx, `SELECT count(*) FROM realtime_events WHERE topic='certificate.status' AND payload->>'kind'='renew' AND status='issued'`).Scan(&notices))
	if notices != 1 {
		t.Fatalf("successful renewal notifications: %d", notices)
	}
	check(conn.QueryRow(ctx, `SELECT count(*) FROM realtime_events e JOIN workflow_executions w ON w.id=e.resource_id JOIN jobs j ON w.job_id=j.id WHERE j.payload->>'trigger'='inspection'`).Scan(&notices))
	if notices != 0 {
		t.Fatal("routine inspection generated inbox noise")
	}
	rollback := map[string]string{"action": "rollback", "currentId": versions.Data[0].ID, "versionId": versions.Data[1].ID}
	_, err = conn.Exec(ctx, `UPDATE certificate_versions SET revoked_at=now() WHERE id=$1`, versions.Data[1].ID)
	check(err)
	request("POST", path+"/lifecycle", rollback, 409, nil)
	_, err = conn.Exec(ctx, `UPDATE certificate_versions SET revoked_at=NULL WHERE id=$1`, versions.Data[1].ID)
	check(err)
	_, err = conn.Exec(ctx, "UPDATE certificate_versions SET not_after=now()-interval '1 minute' WHERE id=$1", versions.Data[1].ID)
	check(err)
	request("POST", path+"/lifecycle", rollback, 409, nil)
	_, err = conn.Exec(ctx, "UPDATE certificate_versions SET not_after=now()+interval '20 days' WHERE id=$1", versions.Data[1].ID)
	check(err)
	request("POST", path+"/lifecycle", sync, 204, nil)
	request("POST", path+"/lifecycle", rollback, 409, nil)
	if run("deploy") != "succeeded" {
		t.Fatal("pre-rollback sync failed")
	}
	request("POST", path+"/lifecycle", rollback, 204, nil)
	request("POST", path+"/lifecycle", rollback, 409, nil)
	checkDeliveries()
	if alb.installed["a"] != "1" || alb.installed["b"] != "1" || len(alb.uploaded) != 2 {
		t.Fatal("rollback did not reuse previous asset")
	}
	t.Run("takeover", func(t *testing.T) {
		// A spare listener, authorized for the same user but still serving an
		// external certificate. No writes until confirmation and issuance.
		request("POST", path+"/lifecycle", map[string]string{"action": "detach", "targetId": sites[2]}, 204, nil)
		alb.installed["c"] = "800"
		alb.until = time.Now().AddDate(0, 0, 60).UTC().Format(time.RFC3339)
		alb.fp = strings.Repeat("d", 64)
		writes, uploads := alb.writes, alb.uploadAttempts
		var overview struct{ Legacy []store.LegacyBinding }
		request("GET", "/takeovers", nil, 200, &overview)
		if len(overview.Legacy) != 3 {
			t.Fatalf("legacy bindings: %+v", overview)
		}
		in := takeoverRequest{Action: "discover", Credential: cloud, Region: "test"}
		var inv store.Inventory
		call := func(status int, out any) { t.Helper(); request("POST", "/takeovers", in, status, out) }
		call(200, &inv)
		if !inv.Complete || len(inv.Entries) != 3 || inv.Entries[2].Occupied {
			t.Fatal(inv)
		}
		alb.scanFailed = true
		call(200, &inv)
		if inv.Complete || inv.FailedRead != "ListLoadBalancers" || len(inv.Entries) != 3 {
			t.Fatal("lost last complete inventory")
		}
		alb.scanFailed = false
		call(200, &inv)
		in.Action = "preview"
		in.Listeners = []string{"c"}
		in.Mode = "observe"
		var p store.TakeoverPlan
		call(200, &p)
		confirm := func(status int) store.TakeoverPlan {
			t.Helper()
			var result store.TakeoverPlan
			request("POST", "/takeovers", takeoverRequest{Action: "confirm", ID: p.ID, Digest: p.Digest}, status, &result)
			return result
		}
		cancel := func() {
			t.Helper()
			request("POST", "/takeovers", takeoverRequest{Action: "cancel", ID: p.ID}, 204, nil)
		}
		if confirm(200).State != "observing" {
			t.Fatal("not watching")
		}
		cancel()
		// A fingerprint match links the existing version without another order.
		alb.fp = versions.Data[1].Fingerprint
		in.Host = "example.org"
		in.Mode = "reuse"
		call(200, &p)
		if matched := confirm(200); matched.Cert != cert.ID {
			t.Fatalf("wrong reuse: %+v", matched)
		}
		var reusedTarget string
		check(conn.QueryRow(ctx, "SELECT target_id FROM takeover_claims WHERE plan_id=$1", p.ID).Scan(&reusedTarget))
		request("POST", path+"/lifecycle", map[string]string{"action": "detach", "targetId": reusedTarget}, 204, nil)
		alb.fp = strings.Repeat("d", 64)
		in.Mode = "window"
		in.Acme = acme
		in.DNS = dns
		in.Name = "external"
		in.Host = "bad.example.org"
		call(409, nil)
		in.Host = "example.org"
		alb.lookupUnavailable = true
		call(409, nil)
		alb.lookupUnavailable = false
		alb.sans = "*.example.org"
		call(409, nil)
		alb.sans = "*.example.org,example.org,api.example.org,other.test"
		call(422, nil)
		alb.sans = "*.example.org,example.org,api.example.org"
		call(200, &p)
		if !slices.Equal(p.Spec.Input.Domains, []string{"*.example.org", "example.org"}) {
			t.Fatalf("incomplete SANs: %v", p.Spec.Input.Domains)
		}
		alb.sans = ""
		confirm(409)
		call(200, &p)
		alb.installed["c"] = "801"
		confirm(409)
		alb.installed["c"] = "800"
		_, err := conn.Exec(ctx, "UPDATE takeover_plans SET expires_at=now() WHERE id=$1", p.ID)
		check(err)
		confirm(409)
		call(200, &p)
		for attempt := 1; attempt <= 2; attempt++ {
			if state := confirm(200).State; state != "waiting" {
				t.Fatalf("confirmation %d: expected waiting, got %s", attempt, state)
			}
		}
		request("POST", path+"/lifecycle", map[string]string{"action": "attach", "targetId": sites[2]}, 409, nil)
		alb.installed["c"] = "801"
		_, err = conn.Exec(ctx, "UPDATE takeover_plans SET next_check=now() WHERE id=$1", p.ID)
		check(err)
		due, err := db.DueTakeover(ctx)
		check(err)
		check(server.advance(ctx, due))
		if confirm(200).State != "review" {
			t.Fatal("baseline change not detected")
		}
		cancel()
		if n, err := db.QueuedJobCount(ctx); err != nil || n != 0 || alb.writes != writes || alb.uploadAttempts != uploads {
			t.Fatal("waiting plan wrote to cloud")
		}
		in.Mode = "now"
		call(200, &p)
		accepted := confirm(200)
		if accepted.Cert == "" || accepted.Cert != confirm(200).Cert {
			t.Fatal("confirmation not idempotent")
		}
		if n, err := db.QueuedJobCount(ctx); err != nil || n != 1 {
			t.Fatal("incorrect number of orders", n, err)
		}
		if run("issue") != "succeeded" {
			t.Fatal("issuance failed")
		}
		alb.installed["c"] = "802"
		if run("deploy") != "failed" || alb.writes != writes || alb.installed["c"] != "802" {
			t.Fatal("unexpected takeover overwrite")
		}
		var records int
		check(conn.QueryRow(ctx, "SELECT count(*) FROM takeover_changes WHERE plan_id=$1 AND observed='802'", p.ID).Scan(&records))
		if records != 1 {
			t.Fatal("missing drift evidence")
		}
		if !confirm(200).Results["c"].Blocked {
			t.Fatal("drift was not persisted")
		}
		var target string
		check(conn.QueryRow(ctx, "SELECT target_id FROM takeover_claims WHERE plan_id=$1", p.ID).Scan(&target))
		guard, err := db.FirstSwitch(ctx, target)
		check(err)
		if !guard.Blocked {
			t.Fatal("next deployment could overwrite external binding")
		}
		request("POST", "/certificates/"+accepted.Cert+"/lifecycle", map[string]string{"action": "detach", "targetId": target}, 204, nil)
		// Move the waiting plan's deadline forward without changing cloud state.
		in.Mode = "window"
		in.Name = "scheduled"
		call(200, &p)
		if confirm(200).State != "waiting" {
			t.Fatal("missing scheduled plan")
		}
		_, err = conn.Exec(ctx, `UPDATE takeover_plans SET expires_at=now()-interval '1 day',next_check=now(),
 spec=jsonb_set(spec,'{start}',to_jsonb(now()-interval '1 minute')) WHERE id=$1`, p.ID)
		check(err)
		due, err = db.DueTakeover(ctx)
		check(err)
		check(server.advance(ctx, due))
		if c := confirm(200); c.Cert == "" || c.State != "accepted" {
			t.Fatalf("waiting plan did not start: %+v", c)
		}
		if n, err := db.QueuedJobCount(ctx); err != nil || n != 1 || alb.writes != writes {
			t.Fatal("unexpected scheduled work", n, err)
		}
		alb.dnsDown = true
		if run("issue") != "retry" || alb.writes != writes || alb.installed["c"] != "802" {
			t.Fatal("failed issuance changed existing binding")
		}
		alb.dnsDown = false
		_, err = conn.Exec(ctx, "UPDATE jobs SET next_run_at=now() WHERE kind='issue' AND status='queued'")
		check(err)
		if run("issue") != "succeeded" || alb.writes != writes || alb.installed["c"] != "802" {
			t.Fatal("issuance retry changed binding before delivery")
		}
	})
	for _, days := range []int{30, 15, 7, 3, 1, 0} {
		_, err = conn.Exec(ctx, `UPDATE certificate_versions SET not_after=now()+$1::int*interval '1 day' WHERE id=$2`, days, versions.Data[1].ID)
		check(err)
		for range 2 {
			check(db.AlertExpiringCertificates(ctx))
		}
	}
	var alerts int
	check(conn.QueryRow(ctx, `SELECT count(*) FROM notification_deliveries d JOIN realtime_events e ON d.realtime_event_id=e.id
 WHERE e.topic='certificate.expiry' AND d.channel='email' AND e.owner_user_id=$1`, user).Scan(&alerts))
	var hooks int
	check(conn.QueryRow(ctx, `SELECT count(*) FROM notification_deliveries d JOIN realtime_events e ON d.realtime_event_id=e.id
 WHERE e.topic IN ('certificate.expiry','certificate.incident') AND d.channel='webhook' AND e.owner_user_id=$1`, user).Scan(&hooks))
	if hooks != 11 {
		t.Fatalf("expected 6 expiry and 5 incident webhook deliveries, got %d", hooks)
	}
	if alerts != 6 {
		t.Fatalf("wrong threshold alert count: %d", alerts)
	}
}
