package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestOutageAndRecovery(t *testing.T) {
	now := time.Unix(1770000000, 0)
	var events []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event map[string]string
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
		}
		events = append(events, event["status"])
	}))
	defer hook.Close()
	server := func(timestamp int64) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/readyz" {
				if _, err := fmt.Fprint(w, `{"status":"ready"}`); err != nil {
					t.Error(err)
				}
				return
			}
			if _, err := fmt.Fprintf(w, "certflow_heartbeat_timestamp_seconds %d\n", timestamp); err != nil {
				t.Error(err)
			}
		}))
	}
	api := server(now.Unix())
	watch := watchdog{base: api.URL, webhook: hook.URL, client: api.Client()}
	sample := func() {
		t.Helper()
		if err := watch.sample(now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(30 * time.Second)
	}
	sample()
	api.Close()
	for range 6 {
		sample()
	}
	if len(events) > 0 {
		t.Fatal("premature alarm")
	}
	sample()
	sample()
	if !slices.Equal(events, []string{"failed"}) {
		t.Fatal(events)
	}
	stale := server(0)
	defer stale.Close()
	watch.base = stale.URL
	sample()
	restarted := server(now.Unix())
	defer restarted.Close()
	watch.base = restarted.URL
	sample()
	if len(events) != 1 {
		t.Fatal("premature recovery")
	}
	sample()
	sample()
	if !slices.Equal(events, []string{"failed", "recovered"}) {
		t.Fatal(events)
	}
}
