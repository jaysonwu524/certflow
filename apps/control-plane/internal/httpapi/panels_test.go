package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/cryptobox"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
	"github.com/regenbio/certflow/apps/control-plane/internal/testdb"
)

type panelMock struct {
	onVersion  func()
	remoteStep string
	step       string
	reads      int
}

func (m *panelMock) RoundTrip(r *http.Request) (*http.Response, error) {
	m.reads++
	remote := r.Header.Get("CurrentNode") == url.QueryEscape("杭州 2")
	step := m.step
	if remote {
		step = m.remoteStep
	}
	if r.URL.Scheme != "https" || r.URL.Host != "panel.example.org:9443" || (!remote && r.Header.Get("CurrentNode") != "local") || r.Header.Get("1Panel-Signature-Version") != "hmac-sha256" {
		panic("unexpected panel")
	}
	signed := func(key string) bool {
		h := hmac.New(sha256.New, []byte(key))
		h.Write([]byte("1panel:" + r.Header.Get("1Panel-Timestamp")))
		return r.Header.Get("1Panel-Token") == hex.EncodeToString(h.Sum(nil))
	}
	var data string
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v2/core/settings/search/base":
		if m.onVersion != nil {
			m.onVersion()
		}
		data = `{"systemVersion":"v2.6.1"}`
	case "POST /api/v2/websites/search":
		data = `{"total":2,"items":[{"id":11,"primaryDomain":"app.example.org","protocol":"HTTPS","status":"Running"},{"id":12,"primaryDomain":"docs.example.org","protocol":"HTTPS","status":"Running"}]}`
	case "POST /api/v2/websites/ssl/search":
		data = `{"total":1,"items":[{"id":31,"primaryDomain":"*.example.org","domains":"example.org","autoRenew":true,"provider":"dnsAccount","expireDate":"2027-03-16T00:00:00Z","privateKey":"sample-secret","dnsAccount":{"authorization":"sample-secret"},"websites":[{"id":11,"primaryDomain":"app.example.org"},{"id":12,"primaryDomain":"docs.example.org"}]}]}`
		if step == "certificates" {
			data = strings.Replace(data, `"total":1`, `"total":2`, 1)
		}
		if step == "bindings" {
			data = strings.Replace(data, "app.example.org", "other.example.org", 1)
		}
	case "GET /api/v2/websites/domains/11":
		data = `[{"websiteId":11,"domain":"app.example.org","port":443,"ssl":true},{"websiteId":11,"domain":"www.example.org","port":443,"ssl":true}]`
	case "GET /api/v2/websites/domains/12":
		data = `[{"websiteId":12,"domain":"docs.example.org","port":443,"ssl":true}]`
		if step == "domains" {
			data = "null"
		}
	default:
		panic("unexpected panel operation")
	}
	if remote {
		if step != "missingMaster" {
			master := 0
			if step == "replica" {
				master = 31
			}
			data = strings.Replace(data, `"autoRenew":true`, fmt.Sprintf(`"autoRenew":true,"masterSslId":%d`, master), 1)
		}
		data = strings.ReplaceAll(data, "example.org", "remote.test")
	}
	body := `{"code":200,"data":` + data + "}"
	if !signed("local-key") && !signed("new-key") {
		body = `{"code":401,"message":"sample-secret"}`
	}
	return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

func TestPanelOrigin(t *testing.T) {
	for _, v := range []string{"http://example.org", "https://localhost", "https://127.0.0.1:8080", "https://10.1.1.1", "https://[::1]", "https://user@panel.example.org", "https://example.org/a", "https://example.org?x", "https://example.org#x", "https://example.org:65536"} {
		if panelOrigin(v) != "" {
			t.Fatal(v)
		}
	}
	if panelOrigin(" https://EXAMPLE.org:443/ ") != "https://example.org" {
		t.Fatal("origin")
	}
	if _, err := panelDial(context.Background(), "tcp", "127.0.0.1:9443"); err == nil {
		t.Fatal("local dial")
	}
}

func TestPanelFlow(t *testing.T) {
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
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	server := New(db, box)
	defer server.StopRealtimeStreams()
	mock := &panelMock{}
	server.panelTransport = mock
	router := server.Router()
	user, err := db.CreateUser(ctx, "owner@example.test", "test")
	check(err)
	other, err := db.CreateUser(ctx, "other@example.test", "test")
	check(err)
	conn, err := pgx.Connect(ctx, dsn)
	check(err)
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "UPDATE users SET role='admin' WHERE id=$1", other.ID)
	check(err)
	call := func(who store.User, path, body string, want int) string {
		t.Helper()
		session, err := db.CreateSession(ctx, who, time.Hour)
		check(err)
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/v1/panels"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		out := w.Body.String()
		if w.Code != want {
			t.Fatalf("%d: %s", w.Code, out)
		}
		for _, private := range []string{"sample-secret", "local-key", "new-key", "privateKey", `"dnsAccount":`} {
			if strings.Contains(out, private) {
				t.Fatal("exposed sensitive data")
			}
		}
		return out
	}
	const create = `{"action":"create","name":"Example","origin":"https://panel.example.org:9443","apiKey":"local-key"}`
	call(user, "", strings.Replace(create, "local-key", "bad", 1), 422)
	call(user, "", create, 200)
	call(user, "", create, 409)
	read := func() store.Panel {
		var out struct{ Panels []store.Panel }
		check(json.Unmarshal([]byte(call(user, "", "", 200)), &out))
		if len(out.Panels) != 1 {
			t.Fatal("panel count")
		}
		return out.Panels[0]
	}
	p := read()
	if len(p.Snapshot.Sites) != 2 || len(p.Snapshot.Sites[0].Domains) != 2 || len(p.Snapshot.Certificates) != 1 || len(p.Snapshot.Certificates[0].Websites) != 2 || !*p.Snapshot.Certificates[0].AutoRenew {
		t.Fatal(p)
	}
	path := "/" + p.ID
	const refresh = `{"action":"refresh","revision":1}`
	initial := mock.reads
	if strings.Contains(call(other, "", "", 200), "panel.example.org") {
		t.Fatal("owner scope")
	}
	call(other, path, refresh, 409)
	call(other, path, `{"action":"remove","revision":1}`, 409)
	if initial != mock.reads {
		t.Fatal("unexpected external read")
	}
	call(user, path, `{"action":"rotate","revision":1,"apiKey":"bad"}`, 422)
	for i, step := range []string{"certificates", "domains", "bindings"} {
		mock.step = step
		call(user, path, fmt.Sprintf(`{"action":"refresh","revision":%d}`, i+1), 422)
		latest := read()
		if latest.FailedStep != step || !p.Checked.Equal(latest.Checked) || len(latest.Snapshot.Sites) != 2 || latest.Revision != int64(i+2) {
			t.Fatal("replaced complete snapshot")
		}
	}
	mock.step = ""
	call(user, path, refresh, 409)
	call(user, path, `{"action":"rotate","revision":4,"apiKey":"new-key"}`, 200)
	call(user, path, `{"action":"refresh","revision":5}`, 200)
	if current := read(); current.Revision != 6 || current.FailedStep != "" || !current.Checked.After(p.Checked) {
		t.Fatal("refresh did not recover")
	}
	var encrypted []byte
	var snapshot string
	check(conn.QueryRow(ctx, "SELECT key_ciphertext,snapshot::text FROM panel_connections").Scan(&encrypted, &snapshot))
	if strings.Contains(snapshot, "sample-secret") || strings.Contains(string(encrypted), "new-key") {
		t.Fatal("sensitive data in storage")
	}
	plain, err := box.Open("panel", user.ID+":"+p.ID+":"+p.Origin, encrypted)
	check(err)
	if string(plain) != "new-key" {
		t.Fatal("wrong rotation")
	}
	// Racing writers based on one revision must only advance it once.
	latest := read()
	scope := store.WithActor(ctx, store.Actor{ID: user.ID, Role: "user"})
	saved := make(chan bool, 2)
	for range 2 {
		go func() {
			ok, err := db.SavePanel(scope, latest, nil)
			if err != nil {
				t.Error(err)
			}
			saved <- ok
		}()
	}
	if first, second := <-saved, <-saved; first == second || read().Revision != 7 {
		t.Fatal("concurrent update")
	}
	call(user, path, `{"action":"remove","revision":6}`, 409)
	const preflight = `{"action":"preflight","revision":7,"siteId":11}`
	// Without a public leaf, version alone never proves compatibility.
	if !strings.Contains(call(user, path, preflight, 200), `"issue":"source"`) {
		t.Fatal("expected incomplete source")
	}
	// Inventory and compatibility checks must not count as confirming an
	// observation plan in the first-week activation funnel.
	var attributed bool
	check(conn.QueryRow(ctx, "SELECT EXISTS(SELECT FROM operations_first_entry WHERE owner_id=$1)", user.ID).Scan(&attributed))
	if attributed {
		t.Fatal("read-only inventory attributed as a confirmed plan")
	}
	// A connection removed while reading settings invalidates the response.
	mock.onVersion = func() {
		call(user, path, `{"action":"remove","revision":7}`, 204)
	}
	call(user, path, preflight, 409)
	if ok, err := db.SavePanel(scope, latest, nil); err != nil || ok {
		t.Fatal("late refresh restored deleted panel")
	}
	if strings.Contains(call(user, "", "", 200), p.ID) {
		t.Fatal("retained connection")
	}
}
