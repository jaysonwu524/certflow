package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"io"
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

type botTransport func(*http.Request) (*http.Response, error)

func (f botTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatNotifications(t *testing.T) {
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
	conn, err := pgx.Connect(ctx, dsn)
	check(err)
	defer func() { _ = conn.Close(ctx) }()
	exec := func(sql string, args ...any) { t.Helper(); _, err := conn.Exec(ctx, sql, args...); check(err) }
	user, other := id.New(), id.New()
	exec("INSERT INTO users(id,email,password_hash,role) VALUES($1,'bot@example.org','unused','user'),($2,'admin@example.org','unused','admin')", user, other)
	box, err := cryptobox.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	server := New(db, box)
	defer server.StopRealtimeStreams()
	router := server.Router()
	request := func(owner, method, body string, want int) string {
		t.Helper()
		session, err := db.CreateSession(ctx, store.User{ID: owner}, time.Hour)
		check(err)
		r := httptest.NewRequest(method, "/api/v1/profile/bots", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "private-value") {
			t.Fatalf("response %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	count := func(query string, want int) {
		t.Helper()
		var n int
		check(conn.QueryRow(ctx, "SELECT count(*) FROM "+query).Scan(&n))
		if n != want {
			t.Fatalf("%s: got %d want %d", query, n, want)
		}
	}
	request(user, "PUT", `{"provider":"wecom","url":"https://example.org/cgi-bin/webhook/send?key=private-value"}`, 422)
	request(user, "PUT", `{"provider":"wecom","url":"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=private-value","enabled":true}`, 204)
	request(user, "PUT", `{"provider":"wecom","revision":2,"enabled":false}`, 409)
	request(user, "PUT", `{"provider":"feishu","url":"https://open.feishu.cn/open-apis/bot/v2/hook/private-value","secret":"private-value","enabled":true,"renewals":true}`, 204)
	request(user, "PUT", `{"provider":"dingtalk","url":"https://oapi.dingtalk.com/robot/send?access_token=private-value","secret":"private-value"}`, 204)
	if strings.Contains(request(other, "GET", "", 200), "wecom") {
		t.Fatal("cross-owner bot access")
	}
	test := `{"provider":"dingtalk","revision":1}`
	request(other, "POST", test, 409)
	request(user, "POST", test, 202)
	request(user, "POST", test, 409)
	send := func(provider, topic, reply string) {
		t.Helper()
		d, err := db.ClaimBotDelivery(ctx)
		check(err)
		if d == nil || d.Provider != provider || d.Event.Topic != topic {
			t.Fatalf("expected %s %s", provider, topic)
		}
		tr := botTransport(func(r *http.Request) (*http.Response, error) {
			b, err := io.ReadAll(r.Body)
			check(err)
			var payload map[string]any
			check(json.Unmarshal(b, &payload))
			if strings.Contains(string(b), "private-value") || !strings.Contains(string(b), "CertFlow") {
				t.Fatal("unexpected message content")
			}
			switch provider {
			case "feishu":
				if payload["sign"] == nil || payload["msg_type"] != "text" {
					t.Fatal("feishu payload")
				}
			case "dingtalk":
				if r.URL.Query().Get("sign") == "" || payload["msgtype"] != "text" {
					t.Fatal("dingtalk payload")
				}
			case "wecom":
				if payload["text"] == nil || payload["msgtype"] != "text" {
					t.Fatal("wecom payload")
				}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
		})
		check(server.processBotDelivery(ctx, *d, tr))
	}
	send("dingtalk", "notification.test", `{"errcode":0}`)
	emit := func(owner, topic, status string) {
		check(db.EmitRealtimeEvent(ctx, owner, topic, "certificate", id.New(), status, map[string]any{"name": "example.org", "kind": "renew", "secret": "private-value"}))
	}
	count("notification_deliveries", 0)
	count("realtime_events", 0)
	count("notification_bots WHERE position('private-value'::bytea IN destination)>0", 0)
	count("audit_events WHERE summary::text LIKE '%private-value%'", 0)
	emit(other, "certificate.incident", "failed")
	emit(user, "certificate.status", "renewing")
	emit(user, "certificate.status", "issued")
	send("feishu", "certificate.status", `{"code":0}`)
	emit(user, "certificate.incident", "failed")
	request(user, "PUT", `{"provider":"feishu","revision":1,"enabled":false}`, 204)
	send("wecom", "certificate.incident", `{"errcode":93000,"errmsg":"private-value"}`)
	if !strings.Contains(request(user, "GET", "", 200), `"paused":true`) {
		t.Fatal("provider rejection was ignored")
	}
	check(db.MonitorTick(ctx, "test", true))
	check(db.MonitorTick(ctx, "test", true))
	count("realtime_events WHERE topic='monitor.incident' AND payload->>'component'='wecom' AND status='failed'", 1)
	emit(user, "certificate.incident", "recovered")
	d, err := db.ClaimBotDelivery(ctx)
	check(err)
	if d != nil {
		t.Fatal("disabled or paused delivery claimed")
	}
	request(user, "POST", `{"provider":"wecom","revision":1}`, 202)
	send("wecom", "notification.test", `{"errcode":0}`)
	check(db.MonitorTick(ctx, "test", true))
	if strings.Contains(request(user, "GET", "", 200), `"paused":true`) {
		t.Fatal("test did not restore delivery")
	}
	count("realtime_events WHERE topic='monitor.incident' AND payload->>'component'='wecom' AND status='recovered'", 1)
	emit(user, "certificate.incident", "failed")
	send("wecom", "certificate.incident", `{}`)
	exec("UPDATE bot_deliveries SET available_at=now() WHERE status='queued'")
	send("wecom", "certificate.incident", `{"errcode":0}`)
	if !strings.Contains(request(user, "GET", "", 200), `"attempts":2`) {
		t.Fatal("no retry history")
	}
	// Simulate overlapping workers, an expired lease and a destination
	// replacement while the second worker is still awaiting a response.
	emit(user, "certificate.incident", "failed")
	first, err := db.ClaimBotDelivery(ctx)
	check(err)
	if first == nil {
		t.Fatal("expected queued incident")
	}
	duplicate, err := db.ClaimBotDelivery(ctx)
	check(err)
	if duplicate != nil {
		t.Fatal("duplicate claim")
	}
	exec("UPDATE bot_deliveries SET available_at=now() WHERE id=$1", first.ID)
	second, err := db.ClaimBotDelivery(ctx)
	check(err)
	if second == nil || second.Attempt != 2 {
		t.Fatal("expired lease not reclaimed")
	}
	check(db.FinishBotDelivery(ctx, *first, "network", true))
	count("notification_bots WHERE paused", 0)
	emit(user, "certificate.expiry", "expired")
	request(user, "PUT", `{"provider":"wecom","revision":1,"enabled":true,"url":"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=another-test"}`, 204)
	check(db.FinishBotDelivery(ctx, *second, "network", true))
	count("notification_bots WHERE paused", 0)
	count("bot_deliveries WHERE status='cancelled' AND provider='wecom'", 1)
	request(user, "POST", `{"provider":"wecom","revision":1}`, 409)
	emit(user, "certificate.expiry", "expired")
	for range 5 {
		exec("UPDATE bot_deliveries SET available_at=now() WHERE status='queued'")
		send("wecom", "certificate.expiry", `{"errcode":45009}`)
	}
	count("notification_bots WHERE provider='wecom' AND paused", 1)
	count("bot_deliveries WHERE status='failed' AND attempts=5 AND error_code='rate_limit'", 1)
	count("bot_deliveries WHERE status IN ('queued','running')", 0)
	count("jobs", 0)
	_, err = db.PruneRealtimeEvents(ctx, time.Now().Add(time.Hour))
	check(err)
	count("bot_deliveries", 0)
}

func TestBotDestination(t *testing.T) {
	for _, s := range []string{"https://open.feishu.cn.evil.invalid/open-apis/bot/v2/hook/abc", "https://open.feishu.cn/open-apis/bot/v2/hook/abc?url=other", "https://open.feishu.cn/open-apis/bot/v2/hook/../abc", "https://open.feishu.cn/open-apis/bot/v2/hook/a%2Fb"} {
		if validBotURL("feishu", s) {
			t.Fatal("invalid destination accepted")
		}
	}
}

func TestBotResult(t *testing.T) {
	for _, tc := range []struct {
		provider   string
		httpCode   int
		body, code string
		permanent  bool
	}{
		{"feishu", 200, `{"errcode":0}`, "invalid_reply", false},
		{"wecom", 200, `{"errcode":45009}`, "rate_limit", false},
		{"dingtalk", 200, `{"errcode":310000}`, "provider_310000", true},
		{"dingtalk", 200, `{"errcode":0}`, "", false},
		{"wecom", 302, "", "http_302", true},
		{"feishu", 429, "", "rate_limit", false},
		{"dingtalk", 503, "", "unavailable", false},
		{"wecom", 200, strings.Repeat(" ", 16385), "invalid_reply", false},
	} {
		code, permanent := botResult(tc.provider, &http.Response{StatusCode: tc.httpCode, Body: io.NopCloser(strings.NewReader(tc.body))})
		if code != tc.code || permanent != tc.permanent {
			t.Errorf("%s %d: unexpected %s %t", tc.provider, tc.httpCode, code, permanent)
		}
	}
}
