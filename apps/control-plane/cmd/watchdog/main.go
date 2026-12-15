// Run on a separate host. No database or CertFlow login is required.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type watchdog struct {
	base, webhook string
	client        *http.Client
	downSince     time.Time
	reported      bool
	consecutive   int
}

func (w *watchdog) healthy(now time.Time) bool {
	res, err := w.client.Get(w.base + "/readyz")
	if err != nil {
		return false
	}
	defer func() { _ = res.Body.Close() }()
	var ready struct{ Status string }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&ready) != nil || ready.Status != "ready" {
		return false
	}
	metrics, err := w.client.Get(w.base + "/metrics")
	if err != nil {
		return false
	}
	defer func() { _ = metrics.Body.Close() }()
	if metrics.StatusCode != 200 {
		return false
	}
	lines := bufio.NewScanner(io.LimitReader(metrics.Body, 8<<20))
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) != 2 || fields[0] != "certflow_heartbeat_timestamp_seconds" {
			continue
		}
		stamp, err := strconv.ParseFloat(fields[1], 64)
		age := float64(now.Unix()) - stamp
		return err == nil && stamp > 0 && age >= -30 && age < 120
	}
	return false
}

func (w *watchdog) sample(now time.Time) error {
	status := "failed"
	if w.healthy(now) {
		w.downSince = time.Time{}
		if !w.reported {
			return nil
		}
		w.consecutive++
		if w.consecutive < 2 {
			return nil
		}
		status = "recovered"
	} else {
		w.consecutive = 0
		if w.downSince.IsZero() {
			w.downSince = now
		}
		if w.reported || now.Sub(w.downSince) < 3*time.Minute {
			return nil
		}
	}
	body, _ := json.Marshal(map[string]string{"topic": "certflow.availability", "status": status, "time": now.UTC().Format(time.RFC3339)})
	res, err := w.client.Post(w.webhook, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("webhook unreachable")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("webhook HTTP %d", res.StatusCode)
	}
	w.reported = status == "failed"
	log.Printf("service %s", status)
	return nil
}

func main() {
	base := strings.TrimRight(os.Getenv("CERTFLOW_WATCH_URL"), "/")
	webhook := os.Getenv("CERTFLOW_WATCH_WEBHOOK")
	if base == "" || webhook == "" {
		log.Fatal("set CERTFLOW_WATCH_URL and CERTFLOW_WATCH_WEBHOOK")
	}
	w := watchdog{base: base, webhook: webhook, client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	ticker := time.NewTicker(30 * time.Second)
	for {
		if err := w.sample(time.Now()); err != nil {
			log.Print(err)
		}
		<-ticker.C
	}
}
