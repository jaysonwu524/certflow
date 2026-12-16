package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func TestPanelOpenResty(t *testing.T) {
	binary := os.Getenv("CERTFLOW_TEST_OPENRESTY")
	if binary == "" {
		t.Skip("set CERTFLOW_TEST_OPENRESTY to the OpenResty executable")
	}
	testPanelDelivery(t, binary)
}

// Keep the 1Panel API fixture but execute its site switch on an isolated
// OpenResty master. All three virtual hosts use test-issued certificates.
// The second site and the edge listener retain the original shared leaf.
func attachOpenResty(t *testing.T, binary string, s *Server, m *deliveryMock, originalKey []byte, online *bool) func() {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	// Newer Nginx masters can reuse SSL objects across reloads when inode
	// and second-resolution mtime are unchanged. Publish a fresh inode.
	write := func(name string, body []byte) {
		t.Helper()
		file, err := os.CreateTemp(dir, ".next-*")
		check(err)
		_, err = file.Write(body)
		check(err)
		check(file.Close())
		check(os.Rename(file.Name(), filepath.Join(dir, name)))
	}
	check(os.Mkdir(filepath.Join(dir, "logs"), 0700))
	allocate := func() net.Listener {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		check(err)
		return l
	}
	first, second := allocate(), allocate()
	origin, edge := first.Addr().String(), second.Addr().String()
	config := fmt.Sprintf(`
daemon off;
worker_processes 1;
pid logs/master.pid;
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
  listen %s ssl;
  server_name app.example.org www.example.org;
  ssl_certificate app.pem;
  ssl_certificate_key app.key;
 }
 server {
  listen %s ssl;
  listen %s ssl;
  server_name docs.example.org;
  ssl_certificate shared.pem;
  ssl_certificate_key shared.key;
 }
}`, origin, origin, edge)
	write("nginx.conf", []byte(config))
	write("shared.pem", []byte(m.certs[31]))
	write("shared.key", originalKey)
	write("app.pem", []byte(m.certs[31]))
	write("app.key", originalKey)
	command := func(args ...string) *exec.Cmd {
		return exec.Command(binary, append([]string{"-p", dir + string(os.PathSeparator), "-c", "nginx.conf", "-e", "stderr"}, args...)...)
	}
	check(first.Close())
	check(second.Close())
	if out, err := command("-t").CombinedOutput(); err != nil {
		t.Fatalf("invalid test site: %s", out)
	}
	master := command()
	check(master.Start())
	done := make(chan error, 1)
	go func() { done <- master.Wait() }()
	t.Cleanup(func() {
		write("nginx.conf", []byte(config))
		_ = command("-s", "quit").Run()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("OpenResty exited: %v", err)
			}
		case <-time.After(4 * time.Second):
			_ = master.Process.Kill()
			<-done
			t.Error("OpenResty did not stop")
		}
	})
	sample := func(ctx context.Context, address, host, fp string) store.Layer {
		target := origin
		if address == host {
			target = edge
		} else if address != "panel.example.org" {
			t.Fatal("unexpected origin")
		}
		d := tls.Dialer{Config: &tls.Config{ServerName: host, RootCAs: s.panelRoots, MinVersion: tls.VersionTLS12}}
		conn, err := d.DialContext(ctx, "tcp", target)
		if err != nil {
			return store.Layer{Status: "unavailable", Total: 1}
		}
		defer func() { _ = conn.Close() }()
		leaf := conn.(*tls.Conn).ConnectionState().PeerCertificates[0]
		actual := fmt.Sprintf("%x", sha256.Sum256(leaf.Raw))
		layer := store.Layer{Status: "mismatch", Total: 1, Addresses: []store.Evidence{{Fingerprint: actual}}}
		if strings.EqualFold(actual, fp) {
			layer.Status = "verified"
			layer.Matched = 1
		}
		return layer
	}
	s.panelProbe = func(ctx context.Context, address, host, fp string) bool {
		return *online && sample(ctx, address, host, fp).Status == "verified"
	}
	s.panelSample = sample
	fingerprint := func(id int) string {
		block, _ := pem.Decode([]byte(m.certs[id]))
		return fmt.Sprintf("%x", sha256.Sum256(block.Bytes))
	}
	shared := fingerprint(31)
	wait := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for sample(ctx, "panel.example.org", "app.example.org", fingerprint(m.active)).Status != "verified" {
			if ctx.Err() != nil {
				t.Fatal("test origin did not activate selected certificate")
			}
			time.Sleep(25 * time.Millisecond)
		}
		if sample(ctx, "panel.example.org", "docs.example.org", shared).Status != "verified" || sample(ctx, "app.example.org", "app.example.org", shared).Status != "verified" {
			t.Fatal("unselected certificate changed")
		}
	}
	wait()
	reload := func() {
		write("nginx.conf", []byte(config))
		check(command("-s", "reload").Run())
		wait()
	}
	keys := map[int][]byte{31: originalKey}
	m.bind = func(key string) {
		if key != "" {
			keys[m.active] = []byte(key)
		}
		write("app.pem", []byte(m.certs[m.active]))
		write("app.key", keys[m.active])
		if m.loseRead {
			// A failed config check leaves the previous workers serving TLS.
			write("nginx.conf", []byte(config+"\ninvalid_test_directive;\n"))
			if command("-s", "reload").Run() == nil {
				t.Fatal("invalid configuration reloaded")
			}
			return
		}
		reload()
	}
	return reload
}
