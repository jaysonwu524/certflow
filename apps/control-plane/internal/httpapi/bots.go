package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

var botURLs = map[string]*regexp.Regexp{
	"feishu":   regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[a-zA-Z0-9_-]+$`),
	"dingtalk": regexp.MustCompile(`^https://oapi\.dingtalk\.com/robot/send\?access_token=[a-zA-Z0-9_-]+$`),
	"wecom":    regexp.MustCompile(`^https://qyapi\.weixin\.qq\.com/cgi-bin/webhook/send\?key=[a-zA-Z0-9_-]+$`),
}

func validBotURL(provider, raw string) bool {
	pattern := botURLs[provider]
	return pattern != nil && len(raw) <= 2048 && pattern.MatchString(raw)
}

type botDestination struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

func (s *Server) listBots(w http.ResponseWriter, r *http.Request) {
	bots, err := s.store.Bots(r.Context())
	if err != nil {
		writeError(w, 500, "bots_unavailable", "Could not load chat notifications.")
		return
	}
	writeJSON(w, 200, map[string]any{"data": bots})
}

func (s *Server) saveBot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		botDestination
		Provider string `json:"provider"`
		Revision int64  `json:"revision"`
		Enabled  bool   `json:"enabled"`
		Renewals bool   `json:"renewals"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	in.URL = strings.TrimSpace(in.URL)
	in.Secret = strings.TrimSpace(in.Secret)
	if botURLs[in.Provider] == nil || in.Revision < 0 || (in.Revision == 0 && in.URL == "") ||
		(in.URL != "" && !validBotURL(in.Provider, in.URL)) || len(in.Secret) > 512 ||
		(in.Secret != "" && (in.Provider == "wecom" || in.URL == "")) {
		writeError(w, 422, "invalid_bot", "Check the provider, webhook address and optional signing key.")
		return
	}
	var ciphertext []byte
	if in.URL != "" {
		data, err := json.Marshal(in.botDestination)
		if err == nil {
			ciphertext, err = s.box.Seal("notification_bot", actor(r).ID+":"+in.Provider, data)
		}
		if err != nil {
			writeError(w, 500, "bot_save_failed", "Could not save chat settings.")
			return
		}
	}
	ok, err := s.store.SaveBot(r.Context(), store.BotSettings{Provider: in.Provider, Revision: in.Revision, Enabled: in.Enabled, Renewals: in.Renewals, Signed: in.Secret != ""}, ciphertext)
	if err != nil {
		writeError(w, 500, "bot_save_failed", "Could not save chat settings.")
		return
	}
	if !ok {
		writeError(w, 409, "bot_changed", "Settings changed. Refresh before saving.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testBot(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Provider string `json:"provider"`
		Revision int64  `json:"revision"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	ok, err := s.store.QueueBotTest(r.Context(), input.Provider, input.Revision)
	if err != nil {
		writeError(w, 500, "bots_unavailable", "Could not queue the test.")
		return
	}
	if !ok {
		writeError(w, 409, "bot_test_conflict", "Refresh the saved settings and wait 30 seconds between tests.")
		return
	}
	writeJSON(w, 202, map[string]string{"status": "queued"})
}

func botSignature(key, message string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(message))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (dest botDestination) request(ctx context.Context, provider, text string, now time.Time) (*http.Request, error) {
	target := dest.URL
	payload := map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}
	if provider == "feishu" {
		payload = map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
		if dest.Secret != "" {
			ts := strconv.FormatInt(now.Unix(), 10)
			payload["timestamp"] = ts
			payload["sign"] = botSignature(ts+"\n"+dest.Secret, "")
		}
	} else if provider == "dingtalk" && dest.Secret != "" {
		ts := strconv.FormatInt(now.UnixMilli(), 10)
		target += "&timestamp=" + ts + "&sign=" + url.QueryEscape(botSignature(dest.Secret, ts+"\n"+dest.Secret))
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// Never persist remote response text, transport errors or request URLs.
// HTTP 200 alone does not mean that a chat platform accepted a message.
func botResult(provider string, r *http.Response) (string, bool) {
	if r.StatusCode == 429 {
		return "rate_limit", false
	}
	if r.StatusCode >= 500 || r.StatusCode == 408 {
		return "unavailable", false
	}
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		return "http_" + strconv.Itoa(r.StatusCode), true
	}
	var result struct {
		Code    *int `json:"code"`
		ErrCode *int `json:"errcode"`
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 16385))
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &result) != nil {
		return "invalid_reply", false
	}
	code := result.ErrCode
	if provider == "feishu" {
		code = result.Code
	}
	if code == nil {
		return "invalid_reply", false
	}
	switch *code {
	case 0:
		return "", false
	case 9499, 11232, 130101, 45009, 45033:
		return "rate_limit", false
	case -1:
		return "unavailable", false
	default:
		return "provider_" + strconv.Itoa(*code), true
	}
}

func (s *Server) sendBotMessage(ctx context.Context, d store.BotDelivery, tr http.RoundTripper) (string, bool) {
	raw, err := s.box.Open("notification_bot", d.Event.OwnerUserID+":"+d.Provider, d.Destination)
	var dest botDestination
	if err != nil || json.Unmarshal(raw, &dest) != nil || !validBotURL(d.Provider, dest.URL) {
		return "configuration", true
	}
	text := "CertFlow · 群机器人测试消息"
	if d.Event.Topic != "notification.test" {
		text = notificationSubject(d.Event)
		if runes := []rune(text); len(runes) > 480 {
			text = string(runes[:480]) + "…"
		}
	}
	text += "\n" + d.Event.CreatedAt.UTC().Format(time.RFC3339)
	req, err := dest.request(ctx, d.Provider, text, time.Now())
	if err != nil {
		return "configuration", true
	}
	// RoundTrip sends a single request and never follows a redirect.
	response, err := tr.RoundTrip(req)
	if err != nil {
		return "network", false
	}
	defer func() { _ = response.Body.Close() }()
	return botResult(d.Provider, response)
}

func (s *Server) processBotDelivery(ctx context.Context, d store.BotDelivery, tr http.RoundTripper) error {
	sendCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	code, permanent := s.sendBotMessage(sendCtx, d, tr)
	result := "succeeded"
	if code != "" {
		result = "failed"
	}
	s.metrics.NotificationDelivered(d.Provider, result)
	finishCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	return s.store.FinishBotDelivery(finishCtx, d, code, permanent)
}

func (s *Server) runBotDeliveries(ctx context.Context, logger *slog.Logger) {
	transport := &http.Transport{DialContext: safeWebhookDialContext, TLSHandshakeTimeout: 8 * time.Second, IdleConnTimeout: 30 * time.Second}
	defer transport.CloseIdleConnections()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		for range 16 {
			d, err := s.store.ClaimBotDelivery(ctx)
			if err != nil && ctx.Err() == nil {
				logger.Warn("claim chat delivery", "error", err)
			}
			if d == nil {
				break
			}
			if err = s.processBotDelivery(ctx, *d, transport); err != nil {
				logger.Warn("record chat delivery", "id", d.ID, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
