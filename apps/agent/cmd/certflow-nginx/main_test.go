package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type material struct {
	chain, key []byte
	fp         string
}

func (m material) bundle() *bytes.Reader {
	return bytes.NewReader(bytes.Join([][]byte{m.chain, m.key}, nil))
}

type lab struct {
	*site
	old, next material
	config    []byte
	issue     func(string, time.Time) material
}

func setup(t *testing.T, binary string) lab {
	t.Helper()
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	for _, name := range []string{"versions", "logs"} {
		must(t, os.Mkdir(filepath.Join(dir, name), 0700))
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	defer func() { _ = listener.Close() }()
	const host = "app.example.org"
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	must(t, err)
	put := func(name string, data []byte) { must(t, write(filepath.Join(dir, name), data)) }
	put("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	issue := func(name string, expiry time.Time) material {
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(t, e)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: expiry}
		der, e := x509.CreateCertificate(rand.Reader, leaf, ca, &k.PublicKey, caKey)
		must(t, e)
		key, e := x509.MarshalPKCS8PrivateKey(k)
		must(t, e)
		return material{pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), fingerprint(der)}
	}
	cfg := []byte(fmt.Sprintf(`daemon off;
worker_processes 1;
pid logs/nginx.pid;
error_log logs/error.log notice;
events { worker_connections 64; }
http {
 access_log off;
 client_body_temp_path logs/body;
 proxy_temp_path logs/proxy;
 fastcgi_temp_path logs/fastcgi;
 scgi_temp_path logs/scgi;
 uwsgi_temp_path logs/uwsgi;
 server {
  listen 127.0.0.1:%d ssl;
  server_name %s;
  ssl_certificate current/fullchain.pem;
  ssl_certificate_key current/key.pem;
 }
}`, port, host))
	put("nginx.conf", cfg)
	data, err := json.Marshal(target{Host: host, Port: port, Nginx: binary, LocalCA: true})
	must(t, err)
	put("target.json", data)
	s, err := load(dir)
	must(t, err)
	a, b := issue(host, time.Now().Add(time.Hour)), issue(host, time.Now().Add(time.Hour))
	must(t, os.Mkdir(s.path("versions/"+a.fp), 0700))
	put("versions/"+a.fp+"/fullchain.pem", a.chain)
	put("versions/"+a.fp+"/key.pem", a.key)
	must(t, os.Symlink("versions/"+a.fp, s.path("current")))
	return lab{s, a, b, cfg, issue}
}

func TestRejectUnsafeMaterial(t *testing.T) {
	f := setup(t, "/unused")
	other := f.issue("other.example.org", time.Now().Add(time.Hour))
	expired := f.issue(f.Host, time.Now().Add(-time.Minute))
	for _, m := range []material{other, expired, {f.next.chain, f.old.key, f.next.fp}, {f.next.chain, f.next.key, f.old.fp}} {
		if f.stage(m.bundle(), m.fp) == nil {
			t.Fatal("invalid bundle accepted")
		}
	}
	if f.current() != f.old.fp || !f.version(f.old.fp) {
		t.Fatal("baseline altered")
	}
	must(t, os.Chmod(f.path("versions/"+f.old.fp+"/key.pem"), 0644))
	if f.version(f.old.fp) {
		t.Fatal("readable private key accepted")
	}
}

func TestRejectConfigDrift(t *testing.T) {
	f := setup(t, "/unused")
	for _, bad := range []string{"include extra.conf;", "server_name other.example.org;", "ssl_certificate_key other.key;"} {
		must(t, write(f.path("nginx.conf"), append(bytes.Clone(f.config), bad...)))
		if _, err := load(f.dir); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	must(t, write(f.path("nginx.conf"), append(f.config, '\n')))
	if f.same() {
		t.Fatal("missed configuration revision")
	}
}

func start(t *testing.T) lab {
	t.Helper()
	binary := os.Getenv("CERTFLOW_TEST_NGINX")
	if binary == "" {
		t.Skip("set CERTFLOW_TEST_NGINX to run isolated Nginx tests")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("absolute binary path required")
	}
	// Fault injection lives only in the test prefix. All successful commands
	// use the real Nginx binary with its own pid, log and temp paths.
	script := filepath.Join(t.TempDir(), "nginx")
	must(t, os.WriteFile(script, []byte(`#!/bin/sh
if [ "$7" = "-s" ]; then
 echo reload >>logs/signals
 if [ -f logs/block ]; then exit 1; fi
 if [ -f logs/fail ]; then
  /bin/rm logs/fail
  exit 1
 fi
 if [ -f logs/drop ]; then
  /bin/rm logs/drop
  exit 0
 fi
fi
exec "`+binary+`" "$@"
`), 0700))
	f := setup(t, script)
	cmd := exec.Command(binary, "-p", f.dir+"/", "-c", "nginx.conf", "-e", "stderr")
	cmd.Dir = f.dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	must(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGQUIT)
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("nginx: %v %s", err, stderr.String())
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Error("nginx failed to stop")
		}
	})
	if !f.wait(f.old.fp) {
		t.Fatal("isolated listener unavailable")
	}
	return f
}

func (f lab) request() change {
	return change{strings.Repeat("a", 32), f.revision, f.old.fp, f.next.fp}
}

func (f lab) assert(t *testing.T, fp string, count int) {
	t.Helper()
	log, err := os.ReadFile(f.path("logs/signals"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if n := bytes.Count(log, []byte("reload")); n != count || f.current() != fp || f.handshake() != fp {
		t.Fatalf("signals=%d, expected %d, disk and TLS match=%t/%t", n, count, f.current() == fp, f.handshake() == fp)
	}
}

func TestLiveSwitch(t *testing.T) {
	f := start(t)
	plan := run(f.dir, "plan", change{}, nil)
	if plan.State != "ready" || plan.From != f.old.fp || plan.Revision != f.revision {
		t.Fatal(plan)
	}
	c := f.request()
	apply := func(c change, want string) {
		t.Helper()
		if got := run(f.dir, "apply", c, f.next.bundle()); got.State != want {
			t.Fatalf("got %v, want %s", got, want)
		}
	}
	lock, err := os.Open(f.dir)
	must(t, err)
	must(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	apply(c, "busy")
	must(t, lock.Close())
	bad := append(bytes.Clone(f.config), []byte("\ninvalid_directive;\n")...)
	must(t, write(f.path("nginx.conf"), bad))
	apply(c, "invalid_request")
	s, err := load(f.dir)
	must(t, err)
	stale := c
	stale.Revision = s.revision
	apply(stale, "config_failed")
	f.assert(t, f.old.fp, 0)
	versions, err := os.ReadDir(f.path("versions"))
	must(t, err)
	if len(versions) != 1 || versions[0].Name() != c.From {
		t.Fatal("failed preflight retained a candidate")
	}
	must(t, write(f.path("nginx.conf"), f.config))
	apply(c, applied)
	apply(c, applied)
	f.assert(t, f.next.fp, 1)
	conflict := c
	conflict.From, conflict.To = c.To, c.From
	apply(conflict, "request_conflict")
	// Simulate a process crash after reloading and before acknowledging.
	must(t, os.Remove(f.path(receipt(c))))
	if !f.record(pending, c, "switching") {
		t.Fatal("journal")
	}
	apply(c, recovery)
	if got := run(f.dir, "recover", change{}, nil); got.State != applied {
		t.Fatal(got)
	}
	f.assert(t, f.next.fp, 1)
	conflict.ID = strings.Repeat("b", 32)
	if got := run(f.dir, "apply", conflict, f.old.bundle()); got.State != applied {
		t.Fatal(got)
	}
	apply(c, "drift")
	f.assert(t, f.old.fp, 2)
}

func TestLiveRollback(t *testing.T) {
	for _, mode := range []string{"fail", "drop"} {
		t.Run(mode, func(t *testing.T) {
			f := start(t)
			must(t, write(f.path("logs/"+mode), nil))
			for range 2 {
				if got := run(f.dir, "apply", f.request(), f.next.bundle()); got.State != restored {
					t.Fatal(got)
				}
			}
			f.assert(t, f.old.fp, 2)
		})
	}
}

func TestLiveInterruptedSwitch(t *testing.T) {
	f := start(t)
	c := f.request()
	must(t, f.stage(f.next.bundle(), c.To))
	if !f.record(pending, c, "switching") || !f.switchLink(c.From, c.To) {
		t.Fatal("setup")
	}
	if got := run(f.dir, "recover", change{}, nil); got.State != restored {
		t.Fatal(got)
	}
	f.assert(t, c.From, 1)
}

func TestOfflineReceipt(t *testing.T) {
	f := setup(t, "/unused")
	c := f.request()
	if got := run(f.dir, "apply", c, f.next.bundle()); got.State != "drift" {
		t.Fatal(got)
	}
	c.To, c.From = c.From, c.To
	if !f.record(receipt(c), c, applied) {
		t.Fatal("record")
	}
	if got := run(f.dir, "apply", c, nil); got.State != "drift" {
		t.Fatal("offline replay", got)
	}
}

func TestLiveBlockedRecovery(t *testing.T) {
	f := start(t)
	c := f.request()
	must(t, write(f.path("logs/block"), nil))
	if got := run(f.dir, "apply", c, f.next.bundle()); got.State != recovery {
		t.Fatal(got)
	}
	if got := run(f.dir, "apply", c, f.next.bundle()); got.State != recovery {
		t.Fatal(got)
	}
	must(t, os.Remove(f.path("logs/block")))
	if got := run(f.dir, "recover", change{}, nil); got.State != restored {
		t.Fatal(got)
	}
	if !f.record(pending, c, "restoring") {
		t.Fatal("record")
	}
	if got := run(f.dir, "recover", change{}, nil); got.State != restored {
		t.Fatal(got)
	}
	f.assert(t, c.From, 3)
}

func TestLiveRestoreAfterActivation(t *testing.T) {
	f := start(t)
	c := f.request()
	must(t, f.stage(f.next.bundle(), c.To))
	if !f.switchLink(c.From, c.To) || !f.reload(c.To) || !f.record(pending, c, "restoring") {
		t.Fatal("setup")
	}
	f.assert(t, c.To, 1)
	if got := run(f.dir, "recover", change{}, nil); got.State != restored {
		t.Fatal(got)
	}
	f.assert(t, c.From, 2)
}

func TestLiveCLI(t *testing.T) {
	binary := os.Getenv("CERTFLOW_TEST_NGINX_CLI")
	if binary == "" {
		t.Skip("set CERTFLOW_TEST_NGINX_CLI to test compiled pilot")
	}
	f := start(t)
	call := func(want string, material material, args ...string) result {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"-prefix", f.dir}, args...)...)
		cmd.Stdin = material.bundle()
		raw, err := cmd.CombinedOutput()
		var out result
		if json.Unmarshal(raw, &out) != nil || out.State != want || bytes.Contains(raw, []byte("PRIVATE KEY")) || (err == nil) != (want == "ready" || want == applied) {
			t.Fatalf("expected %s, got %s (%v)", want, out.State, err)
		}
		return out
	}
	plan := call("ready", material{}, "plan")
	flags := []string{"-request", f.request().ID, "-from", plan.From, "-to", f.next.fp, "-revision", plan.Revision, "apply"}
	call("invalid_material", material{chain: f.next.chain, key: f.old.key}, flags...)
	f.assert(t, plan.From, 0)
	call(applied, f.next, flags...)
	call(applied, material{}, flags...)
	f.assert(t, f.next.fp, 1)
}
