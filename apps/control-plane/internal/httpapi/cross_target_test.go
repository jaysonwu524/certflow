package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

// Exercise one real worker-issued wildcard through the same account and version
// pointer. All provider requests terminate in the test transports.
func TestCrossTargetRenewal(t *testing.T) {
	f := newLifecycleFixture(t)
	ctx, db, call, check := f.ctx, f.db, f.request, f.check
	cloud := f.alb
	cloud.failOnce = false
	cloud.edge = &fakeEdge{current: map[string]string{}}
	var sites []string
	for _, name := range []string{"a", "b", "d", "c"} {
		var result struct{ ID string }
		call("POST", "/deployment-targets", domain.CreateDeploymentTargetInput{Name: name, CloudCredentialID: f.cloud, RegionID: "test", LoadBalancerID: "lb", ListenerID: name}, 201, &result)
		sites = append(sites, result.ID)
	}
	var cert struct{ ID string }
	call("POST", "/certificates", domain.CreateCertificateInput{Name: "shared", Domains: []string{"*.example.org"}, AcmeAccountID: f.acme, DefaultDNSAccountID: f.dns, KeyAlgorithm: "ecdsa_p256", AutoRenew: true, DeploymentTargetIDs: sites[:3], ManualTargetIDs: sites[3:], RequestID: id.New()}, 201, &cert)
	lifecycle := func(action, site string) {
		call("POST", "/certificates/"+cert.ID+"/lifecycle", map[string]string{"action": action, "targetId": site}, 204, nil)
	}
	if f.run("issue") != "succeeded" {
		t.Fatal("initial issuance")
	}
	initial := fmt.Sprintf("%x", sha256.Sum256(cloud.leaf))
	for range 3 {
		if f.run("deploy") != "succeeded" {
			t.Fatal("initial listener delivery")
		}
	}
	lifecycle("pause", sites[2])
	for _, product := range []string{"cdn", "dcdn", "oss"} {
		input := map[string]any{"action": "preview", "credential": f.cloud, "certificate": cert.ID, "host": product + ".example.org", "product": product, "follow": true}
		if product == "oss" {
			input["bucket"], input["region"], input["host"] = "demo-assets", "cn-shanghai", "static.example.org"
		}
		var plan store.EdgePlan
		call("POST", "/edges", input, 200, &plan)
		call("POST", "/edges", map[string]any{"action": "confirm", "id": plan.ID, "acknowledgeFirstInstall": product == "oss"}, 200, nil)
	}
	edges := func(fp, asset string) {
		t.Helper()
		check(db.ScheduleEdges(ctx))
		for range 3 {
			p, err := db.ClaimEdge(ctx)
			check(err)
			f.server.processEdge(ctx, &p, func(_ context.Context, host, expected string) store.Layer {
				if expected != fp || host != p.Host {
					t.Fatal("wrong edge evidence target")
				}
				return store.Layer{Status: "verified", Total: 1, Matched: 1}
			})
			check(db.FinishEdge(ctx, p))
			if p.State != "active" || p.Desired != asset || p.Observed == nil || p.Observed.ID != asset || p.Fingerprint != fp {
				t.Fatalf("%s did not reuse CAS asset %s: %s %s %s", p.Product, asset, p.State, p.Reason, p.Desired)
			}
		}
	}
	edges(initial, "1")
	panel, plan, root := f.followTestSite(t, cert.ID)
	if cloud.uploadAttempts != 1 || cloud.assetFP[0] != initial || panel.writes != 1 || !plan.Following {
		t.Fatal("initial fan-out")
	}
	nginx := f.standalone(t, plan, root, initial)
	// Advance the policy clock, then scan twice while the first job is pending.
	for _, want := range []int{1, 0} {
		_, err := f.conn.Exec(ctx, "UPDATE certificate_versions SET not_after=now()+interval '5 days'; UPDATE automation_tasks SET next_run_at=now()")
		check(err)
		count, err := db.QueueDueAutomationTasks(ctx)
		check(err)
		if count != want {
			t.Fatalf("renewal jobs: got %d want %d", count, want)
		}
	}
	if f.run("renew") != "succeeded" {
		t.Fatal("renewal failed")
	}
	renewed := fmt.Sprintf("%x", sha256.Sum256(cloud.leaf))
	if initial == renewed {
		t.Fatal("missing new certificate")
	}
	// Let the edge worker populate CAS first this time. ALB must reuse it.
	edges(renewed, "2")
	cloud.failOnce = true
	first, second := f.run("deploy"), f.run("deploy")
	oneFailed := (first == "failed" && second == "succeeded") || (first == "succeeded" && second == "failed")
	if !oneFailed || cloud.installed["a"] != "2" || cloud.installed["b"] != "1" {
		t.Fatal("expected only b to fail", first, second)
	}
	var renewals, versions int
	check(f.conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM jobs WHERE kind='renew' AND status='succeeded' AND payload->>'certificate_id'=$1::text),
 (SELECT count(*) FROM certificate_versions WHERE certificate_id=$1::uuid)`, cert.ID).Scan(&renewals, &versions))
	if renewals != 1 || versions != 2 {
		t.Fatalf("renewal jobs=%d versions=%d", renewals, versions)
	}
	check(f.server.followPanels(ctx))
	latest, err := db.PanelPlan(ctx, plan.ID)
	check(err)
	if latest.Version == plan.Version || latest.Delivery == nil || latest.Delivery.Action != "renew" || !latest.Following || panel.writes != 2 {
		t.Fatal("panel failed to follow renewal", latest.State, latest.Reason)
	}
	block, _ := pem.Decode([]byte(panel.certs[panel.active]))
	if block == nil || fmt.Sprintf("%x", sha256.Sum256(block.Bytes)) != renewed {
		t.Fatal("wrong panel binding")
	}
	if nginx != nil {
		nginx(latest, renewed, true)
	}
	lifecycle("sync", sites[1])
	if f.run("deploy") != "succeeded" {
		t.Fatal("isolated listener retry failed")
	}
	check(f.server.followPanels(ctx))
	check(db.ScheduleEdges(ctx))
	if _, err = db.ClaimEdge(ctx); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("edge replay", err)
	}
	if n, err := db.QueuedJobCount(ctx); err != nil || n != 0 {
		t.Fatal("unexpected queued job", n, err)
	}
	if cloud.orders != 2 || cloud.cleanups != 2 || cloud.uploadAttempts != 2 || cloud.assetFP[1] != renewed || cloud.edge.uploads != 0 || cloud.edge.writes != 6 || cloud.writes != 5 || panel.writes != 2 {
		t.Fatalf("unexpected side effects: orders %d uploads %d edge %d ALB %d panel %d", cloud.orders, cloud.uploadAttempts, cloud.edge.writes, cloud.writes, panel.writes)
	}
	if nginx != nil {
		nginx(latest, renewed, false)
	}
	if cloud.installed["b"] != "2" || cloud.installed["c"] != "" || cloud.installed["d"] != "1" {
		t.Fatal("manual, paused or retried listener changed unexpectedly")
	}
	// The first version had three automatic listeners. The renewal had
	// two listeners, three edge domains and one panel site. Only b needed help.
	var public int
	check(f.conn.QueryRow(ctx, `SELECT count(public_verified_at) FROM operations_delivery
 WHERE version_id=$1 AND product IN ('cdn','dcdn','oss')`, latest.Version).Scan(&public))
	if public != 3 {
		t.Fatalf("verified edge deliveries %d", public)
	}
	var total, delivered, assisted int
	check(f.conn.QueryRow(ctx, `SELECT count(*),count(delivered_at),count(*) FILTER(WHERE manual)
 FROM operations_delivery WHERE version_id=$1`, latest.Version).Scan(&total, &delivered, &assisted))
	if total != 6 || delivered != 6 || assisted != 1 {
		t.Fatalf("renewal destinations=%d delivered=%d assisted=%d", total, delivered, assisted)
	}
	_, err = f.conn.Exec(ctx, `UPDATE operations_delivery SET issued_at=issued_at-interval '2 days',
 delivered_at=delivered_at-interval '2 days'`)
	check(err)
	report, err := db.AdminOperations(ctx, "7")
	check(err)
	if len(report.Delivery) != 6 || report.Delivery[0] != (store.DeliveryStats{Product: "all", Mature: 9, Automatic: 8, Manual: 1, Versions: 2, Complete: 1}) {
		t.Fatalf("delivery report %+v", report.Delivery)
	}

	// A subsequent pause cannot rewrite successful deliveries. Simulate
	// missing receipts on three distinct products for the renewal only.
	lifecycle("pause", sites[0])
	lifecycle("resume", sites[0])
	_, err = f.conn.Exec(ctx, `UPDATE operations_delivery SET delivered_at=NULL,manual=false
 WHERE version_id=$1 AND (target_id=$2 OR product IN ('oss','1panel'))`, latest.Version, sites[1])
	check(err)
	lifecycle("pause", sites[1])
	_, err = f.conn.Exec(ctx, `UPDATE panel_plans SET following=false,state='paused' WHERE id=$1`, plan.ID)
	check(err)
	_, err = f.conn.Exec(ctx, `UPDATE edge_plans SET state='cancelled' WHERE product='oss'`)
	check(err)
	checkBreakdown := func(paused, detached int) {
		t.Helper()
		r, err := db.AdminOperations(ctx, "7")
		check(err)
		all := r.Delivery[0]
		if all.Paused != paused || all.Detached != detached || all.Mature != 9 || all.Automatic != 6 || all.Complete != 1 {
			t.Fatalf("interrupted %+v", r.Delivery)
		}
	}
	checkBreakdown(2, 1)
	lifecycle("detach", sites[1])
	checkBreakdown(1, 2)
	_, err = f.conn.Exec(ctx, `UPDATE operations_delivery SET delivered_at=now() WHERE version_id=$1 AND product='1panel'`, latest.Version)
	check(err)
	checkBreakdown(0, 2)

}

// The panel starts with its own shared certificate, signed by the same local CA.
func (f lifecycleFixture) followTestSite(t *testing.T, cert string) (*deliveryMock, store.PanelPlan, []byte) {
	t.Helper()
	check := f.check
	ca := &x509.Certificate{SerialNumber: big.NewInt(100), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &f.alb.ca.PublicKey, f.alb.ca)
	check(err)
	root, err := x509.ParseCertificate(der)
	check(err)
	f.server.panelRoots = x509.NewCertPool()
	f.server.panelRoots.AddCert(root)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	old, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(101), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, DNSNames: []string{"*.example.org"}}, root, &key.PublicKey, f.alb.ca)
	check(err)
	mock := &deliveryMock{version: "v2.6.1", active: 31, certs: map[int]string{31: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: old}))}}
	f.server.panelTransport = mock
	binary := os.Getenv("CERTFLOW_TEST_OPENRESTY")
	if binary == "" {
		binary = os.Getenv("CERTFLOW_TEST_NGINX")
	}
	if binary != "" {
		raw, err := x509.MarshalPKCS8PrivateKey(key)
		check(err)
		online := true
		attachOpenResty(t, binary, f.server, mock, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), &online)
	} else {
		f.server.panelProbe = func(context.Context, string, string, string) bool { return true }
		f.server.panelSample = func(context.Context, string, string, string) store.Layer {
			return store.Layer{Status: "verified", Total: 1, Matched: 1}
		}
	}
	var panel store.Panel
	f.request("POST", "/panels", map[string]string{"action": "create", "name": "local", "origin": "https://panel.example.org:9443", "apiKey": "local-key"}, 200, &panel)
	f.server.SetPanelWriteIDs(panel.ID)
	var p store.PanelPlan
	f.request("POST", "/panel-plans", map[string]any{"action": "preview", "siteId": 11, "panel": panel.ID, "mode": "follow", "certificate": cert}, 200, &p)
	for _, action := range []string{"confirm", "deploy", "handoff", "enableFollow"} {
		f.request("POST", "/panel-plans/"+p.ID, map[string]any{"action": action, "revision": p.Revision, "acknowledge": true, "sameOrigin": true}, 200, &p)
	}
	return mock, p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// Only this local test bridges the worker's test material to the CLI.
// No new device capability, key download endpoint or network delivery.
func (f lifecycleFixture) standalone(t *testing.T, plan store.PanelPlan, root []byte, initial string) func(store.PanelPlan, string, bool) {
	t.Helper()
	binary, cli := os.Getenv("CERTFLOW_TEST_NGINX"), os.Getenv("CERTFLOW_TEST_NGINX_CLI")
	if binary == "" && cli == "" {
		t.Log("standalone Nginx omitted: set CERTFLOW_TEST_NGINX and CERTFLOW_TEST_NGINX_CLI")
		return nil
	}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(cli) {
		t.Fatal("both isolated Nginx executable paths are required")
	}
	check := f.check
	// Pin the exact encrypted version from the worker and decode it in memory.
	bundle := func(p store.PanelPlan) ([]byte, []byte) {
		m, err := f.db.PanelMaterial(f.ctx, p)
		check(err)
		open := func(b []byte) []byte {
			v, err := f.server.box.Open("certificate_version", p.Version, b)
			check(err)
			return v
		}
		return append(open(m.Leaf), open(m.Chain)...), open(m.Key)
	}
	dir := t.TempDir()
	check(os.Chmod(dir, 0700))
	path := func(name string) string { return filepath.Join(dir, name) }
	for _, name := range []string{"logs", "versions", "versions/" + initial} {
		check(os.Mkdir(path(name), 0700))
	}
	write := func(name string, b []byte) { check(os.WriteFile(path(name), b, 0600)) }
	chain, key := bundle(plan)
	write("versions/"+initial+"/fullchain.pem", chain)
	write("versions/"+initial+"/key.pem", key)
	check(os.Symlink("versions/"+initial, path("current")))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err)
	port := listener.Addr().(*net.TCPAddr).Port
	write("ca.pem", root)
	write("target.json", fmt.Appendf(nil, `{"host":"local.example.org","port":%d,"nginx":%q,"localCA":true}`, port, binary))
	write("nginx.conf", fmt.Appendf(nil, `daemon off;
pid logs/nginx.pid;
error_log logs/error.log notice;
events { worker_connections 128; }
http {
 access_log off;
 client_body_temp_path logs/body;
 proxy_temp_path logs/proxy;
 fastcgi_temp_path logs/fastcgi;
 scgi_temp_path logs/scgi;
 uwsgi_temp_path logs/uwsgi;
 server {
  listen 127.0.0.1:%d ssl;
  server_name local.example.org;
  ssl_certificate current/fullchain.pem;
  ssl_certificate_key current/key.pem;
 }
}`, port))
	check(listener.Close())
	master := exec.Command(binary, "-p", dir+"/", "-c", "nginx.conf", "-e", "stderr")
	check(master.Start())
	done := make(chan error, 1)
	go func() { done <- master.Wait() }()
	t.Cleanup(func() {
		_ = master.Process.Signal(syscall.SIGQUIT)
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("nginx exit: %v", err)
			}
		case <-time.After(5 * time.Second):
			_ = master.Process.Kill()
			<-done
			t.Error("nginx failed to stop")
		}
	})
	type result struct{ State, From, Revision string }
	invoke := func(input []byte, args ...string) result {
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, append([]string{"-prefix", dir}, args...)...)
		cmd.Stdin = bytes.NewReader(input)
		body, err := cmd.Output()
		var out result
		if json.Unmarshal(body, &out) != nil || (err != nil && out.State != "drift") {
			t.Fatalf("local Nginx: %v %s", err, out.State)
		}
		return out
	}
	before := invoke(nil, "plan")
	for until := time.Now().Add(5 * time.Second); before.State == "drift" && time.Now().Before(until); {
		time.Sleep(50 * time.Millisecond)
		before = invoke(nil, "plan")
	}
	if before.State != "ready" || before.From != initial {
		t.Fatal("initial standalone TLS")
	}
	return func(p store.PanelPlan, fp string, apply bool) {
		t.Helper()
		if apply {
			chain, key := bundle(p)
			out := invoke(append(chain, key...), "-from", initial, "-to", fp, "-request", fp[:32], "-revision", before.Revision, "apply")
			if out.State != "verified" {
				t.Fatal("standalone switch", out.State)
			}
		}
		if live := invoke(nil, "plan"); live.State != "ready" || live.From != fp {
			t.Fatal("standalone fingerprint mismatch")
		}
		log, err := os.ReadFile(path("logs/error.log"))
		check(err)
		// Nginx also logs "signal ... received, reconfiguring" for the same reload.
		if bytes.Count(log, []byte(": reconfiguring\n")) != 1 {
			t.Fatal("unexpected standalone reload count")
		}
	}
}
