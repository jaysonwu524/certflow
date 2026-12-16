package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func TestReplayAcrossBatches(t *testing.T) {
	f := newLifecycleFixture(t)
	other, err := f.db.CreateUser(f.ctx, "foreign@example.test", "test")
	f.check(err)
	session, err := f.db.CreateSession(f.ctx, store.User{ID: f.user}, time.Hour)
	f.check(err)
	_, err = f.conn.Exec(f.ctx, `INSERT INTO realtime_events(owner_user_id,topic,resource_type,resource_id,status)
 SELECT CASE WHEN n%2=0 THEN $1::uuid ELSE $2::uuid END,'certificate.status','certificate',gen_random_uuid(),
 CASE WHEN n%2=0 THEN 'mine' ELSE 'foreign' END FROM generate_series(1,210) n`, f.user, other.ID)
	f.check(err)
	var first int64
	f.check(f.conn.QueryRow(f.ctx, "SELECT min(id) FROM realtime_events WHERE status='mine'").Scan(&first))
	r := httptest.NewRequest(http.MethodGet, "/api/v1/events?after=999999", nil)
	r.Header.Set("Last-Event-ID", fmt.Sprint(first))
	r.AddCookie(&http.Cookie{Name: accessCookieName, Value: session.Token})
	f.server.StopRealtimeStreams()
	w := httptest.NewRecorder()
	f.server.Router().ServeHTTP(w, r)
	data := w.Body.String()
	if w.Code != 200 || strings.Count(data, "event: update") != 104 || strings.Contains(data, "foreign") || !strings.Contains(data, ": connected") {
		t.Fatalf("invalid replay status=%d updates=%d", w.Code, strings.Count(data, "event: update"))
	}
}

func TestSlowStreamReconnectsOnOverflow(t *testing.T) {
	hub := newRealtimeHub()
	ch, stop := hub.subscribe(store.Actor{ID: "a", Role: "user"})
	defer stop()
	hub.publish(domain.RealtimeEvent{OwnerUserID: "b"})
	for n := 1; n <= cap(ch)+2; n++ {
		hub.publish(domain.RealtimeEvent{ID: int64(n), OwnerUserID: "a"})
	}
	for n := 1; n <= cap(ch); n++ {
		if event := <-ch; event.ID != int64(n) {
			t.Fatal("wrong owner or out of sequence")
		}
	}
	select {
	case _, open := <-ch:
		if open {
			t.Fatal("cursor skipped a dropped event")
		}
	default:
		t.Fatal("slow connection stayed open")
	}
}
