package httpapi

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

func TestAgentFlow(t *testing.T) {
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
	user, err := db.CreateUser(ctx, "agent@example.test", "test")
	check(err)
	other, err := db.CreateUser(ctx, "other@example.test", "test")
	check(err)
	conn, err := pgx.Connect(ctx, dsn)
	check(err)
	defer func() { _ = conn.Close(ctx) }()
	sql := func(q string, args ...any) { t.Helper(); _, err := conn.Exec(ctx, q, args...); check(err) }
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	s := New(db, box)
	defer s.StopRealtimeStreams()
	router := s.Router()
	api := httptest.NewTLSServer(router)
	defer api.Close()
	port := strings.TrimPrefix(api.URL, "https://127.0.0.1:")
	fp := fmt.Sprintf("%x", sha256.Sum256(api.Certificate().Raw))
	cert, version := id.New(), id.New()
	sql("INSERT INTO certificates(id,owner_user_id,name,key_algorithm,challenge_type,status) VALUES($1,$2,'example.com','ecdsa_p256','dns_01','issued')", cert, user.ID)
	sql("INSERT INTO certificate_domains(id,certificate_id,domain,position) VALUES(gen_random_uuid(),$1,'example.com',0)", cert)
	sql(`INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
 VALUES($1,$2,'1',$3,'sample-secret','sample-secret','sample-secret',now()-interval '1 hour',now()+interval '30 days')`, version, cert, fp)
	sql("UPDATE certificates SET current_certificate_version_id=$1 WHERE id=$2", version, cert)
	call := func(who store.User, body string, status int) []byte {
		t.Helper()
		session, e := db.CreateSession(ctx, who, time.Hour)
		check(e)
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/v1/agents", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "sample-secret") {
			t.Fatalf("agent API wanted %d, got %d", status, w.Code)
		}
		return w.Body.Bytes()
	}
	invite := func() (string, string) {
		t.Helper()
		var out struct{ ID, Code string }
		check(json.Unmarshal(call(user, `{"action":"invite","name":"Linux","host":"example.com","port":`+port+`}`, 201), &out))
		return out.ID, out.Code
	}
	agent, code := invite()
	_, grant, _ := strings.Cut(code, ".")
	get := func() store.Agent {
		t.Helper()
		raw := call(user, "", 200)
		if bytes.Contains(raw, []byte(grant)) {
			t.Fatal("disclosed enrollment grant")
		}
		var out struct{ Agents []store.Agent }
		check(json.Unmarshal(raw, &out))
		for _, a := range out.Agents {
			if a.ID == agent {
				return a
			}
		}
		t.Fatal("agent missing")
		return store.Agent{}
	}
	if get().Status != "pending" || bytes.Contains(call(other, "", 200), []byte(agent)) {
		t.Fatal("owner scope")
	}
	disable := `{"action":"disable","id":"` + agent + `"}`
	call(other, disable, 409)
	queue := func() string {
		return fmt.Sprintf(`{"action":"check","id":%q,"request":%q,"certificate":%q}`, agent, id.New(), cert)
	}
	call(user, queue(), 409)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	n, err := strconv.Atoi(port)
	check(err)
	message := store.AgentMessage{ID: agent, Action: "register", Host: "example.com", Port: n, Key: pub, Grant: grant, Capability: "tls-leaf.v1"}
	send := func(m store.AgentMessage, want int) store.AgentReply {
		t.Helper()
		if m.Stamp == 0 {
			m.Stamp = time.Now().UnixNano()
		}
		b, err := json.Marshal(m)
		check(err)
		req := httptest.NewRequest("POST", "/api/agent/v1", bytes.NewReader(b))
		signed := append([]byte(agentPrefix), b...)
		req.Header.Set("X-Agent-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(key, signed)))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s expected %d received %d", m.Action, want, w.Code)
		}
		var result store.AgentReply
		check(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	bad := message
	bad.Port++
	send(bad, 403)
	bad = message
	bad.Stamp = time.Now().Add(-2 * time.Minute).UnixNano()
	send(bad, 403)
	send(message, 200)
	send(message, 403)
	message.Action, message.Grant = "poll", ""
	bad = message
	bad.Action = "rotate"
	bad.Next, _, err = ed25519.GenerateKey(rand.Reader)
	check(err)
	send(bad, 403) // No proof of possession for the new key.
	stamped := message
	stamped.Stamp = time.Now().UnixNano()
	send(stamped, 200)
	send(stamped, 403)
	sql("UPDATE site_agents SET seen_at=now()-interval '2 minutes'")
	if get().Status != "offline" {
		t.Fatal("offline detection")
	}
	req := queue()
	call(user, req, 204)
	call(user, req, 204)
	call(user, queue(), 409)
	first := send(message, 200)
	if first.Lease == "" || send(message, 200).Lease != "" {
		t.Fatal("duplicate lease")
	}
	sql("UPDATE agent_checks SET lease_until=now()-interval '1 minute'")
	second := send(message, 200)
	if second.Check != first.Check || second.Lease == first.Lease {
		t.Fatal("resume lease")
	}
	result := message
	result.Action, result.Check, result.Lease, result.Observed = "result", first.Check, first.Lease, fp
	send(result, 403)
	result.Lease = second.Lease
	call(user, fmt.Sprintf(`{"action":"cancel","id":%q,"check":%q}`, agent, second.Check), 204)
	send(result, 403)
	if get().Check.State != "cancelled" {
		t.Fatal("late result")
	}
	call(user, queue(), 204)
	task := send(message, 200)
	result.Check, result.Lease, result.Observed = task.Check, task.Lease, strings.Repeat("a", 64)
	send(result, 200)
	if get().Check.State != "mismatch" {
		t.Fatal("unchecked agent claim")
	}
	call(user, queue(), 204)
	task = send(message, 200)
	result.Check, result.Lease, result.Observed = task.Check, task.Lease, ""
	send(result, 200)
	if get().Check.State != "unavailable" {
		t.Fatal("missing TLS evidence")
	}
	call(user, queue(), 204)
	sql("UPDATE agent_checks SET deadline=now()-interval '1 minute' WHERE state='queued'")
	if send(message, 200).Lease != "" || get().Check.State != "expired" {
		t.Fatal("expired check")
	}
	call(user, queue(), 204)
	task = send(message, 200)
	result.Check, result.Lease, result.Observed = task.Check, task.Lease, fp
	sql("UPDATE certificate_versions SET revoked_at=now() WHERE id=$1", version)
	if q := get().Check; q.State != "expired" || q.Current {
		t.Fatal("stale target still displayed as active without polling")
	}
	send(result, 403)
	if q := get().Check; q.State != "expired" || q.Finished == nil || q.Observed != "" {
		t.Fatal("late receipt did not persist expiration independently of heartbeats")
	}
	if send(message, 200).Lease != "" || get().Check.State != "expired" {
		t.Fatal("revoked version")
	}
	sql("UPDATE certificate_versions SET revoked_at=NULL WHERE id=$1", version)
	call(user, queue(), 204)
	call(user, disable, 204)
	send(message, 403)
	if get().Status != "disabled" || get().Check.State != "cancelled" {
		t.Fatal("disable did not cancel")
	}
	agent, code = invite()
	_, message.Grant, _ = strings.Cut(code, ".")
	message.ID, message.Action = agent, "register"
	sql("UPDATE site_agents SET expires_at=now() WHERE id=$1", agent)
	send(message, 403)
	if get().Status != "expired" {
		t.Fatal("expired registration")
	}
	// Run the independently built CLI against a real HTTPS server. Its
	// certificate covers both example.com (SNI) and the loopback address.
	binary := os.Getenv("CERTFLOW_TEST_AGENT")
	if binary == "" {
		return
	}
	agent, code = invite()
	dir := t.TempDir()
	check(os.Chmod(dir, 0700))
	ca := filepath.Join(dir, "ca.pem")
	state := filepath.Join(dir, "device.json")
	check(os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}), 0600))
	cli := func(args ...string) {
		t.Helper()
		c := exec.CommandContext(ctx, binary, append([]string{"-state", state, "-ca", ca}, args...)...)
		c.Stdin = strings.NewReader(code)
		if out, err := c.CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatalf("agent %s: %v", args[len(args)-1], err)
		}
	}
	cli("-origin", api.URL, "-port", port, "-host", "example.com", "enroll")
	if get().Status != "online" || get().Observed != fp {
		t.Fatal("TLS heartbeat")
	}
	old, err := os.ReadFile(state)
	check(err)
	var previous struct{ Seed []byte }
	check(json.Unmarshal(old, &previous))
	cli("rotate")
	key = ed25519.NewKeyFromSeed(previous.Seed)
	message.Action, message.Grant, message.Key = "poll", "", key.Public().(ed25519.PublicKey)
	send(message, 403)
	call(user, queue(), 204)
	cli("once")
	if a := get(); a.Generation != 2 || a.Check.State != "verified" || !a.Check.Current || a.Check.Observed != fp {
		t.Fatal("CLI result")
	}
	sql("UPDATE certificates SET current_certificate_version_id=NULL WHERE id=$1", cert)
	if q := get().Check; q.State != "verified" || q.Current {
		t.Fatal("historical verification must be distinguished from the current version")
	}
}
