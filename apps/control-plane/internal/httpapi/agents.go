package httpapi

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	agents, err := s.store.Agents(r.Context())
	if err != nil {
		writeError(w, 500, "agent_unavailable", "Could not load agents.")
		return
	}
	choices, err := s.store.IssuedChoices(r.Context())
	if err != nil {
		writeError(w, 500, "agent_unavailable", "Could not load certificates.")
		return
	}
	writeJSON(w, 200, map[string]any{"agents": agents, "certificates": choices})
}

func (s *Server) agentAction(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Action, ID, Name, Host, Request, Certificate, Check string
		Port                                                int
	}
	if !decodeBody(w, r, &in) {
		return
	}
	invalid := func() { writeError(w, 422, "agent_input", "Check the agent name, site hostname, port and action.") }
	if in.Action == "invite" {
		name := strings.TrimSpace(in.Name)
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Host), "."))
		if name == "" || len(name) > 160 || !validSiteHostname(host) || in.Port < 1 || in.Port > 65535 || in.ID != "" {
			invalid()
			return
		}
		var token [32]byte
		if _, err := rand.Read(token[:]); err != nil {
			writeError(w, 500, "agent_unavailable", "Could not generate invitation.")
			return
		}
		grant := base64.RawURLEncoding.EncodeToString(token[:])
		agent, expires, err := s.store.InviteAgent(r.Context(), name, host, in.Port, grant)
		if err != nil {
			writeError(w, 500, "agent_unavailable", "Could not create invitation.")
			return
		}
		writeJSON(w, 201, map[string]any{"id": agent, "expires": expires, "code": agent + "." + grant})
		return
	}
	if !looksLikeUUID(in.ID) || in.Host != "" || in.Name != "" || in.Port != 0 {
		invalid()
		return
	}
	switch in.Action {
	case "disable":
	case "cancel":
		if !looksLikeUUID(in.Check) {
			invalid()
			return
		}
	case "check":
		if !looksLikeUUID(in.Request) || !looksLikeUUID(in.Certificate) {
			invalid()
			return
		}
	default:
		invalid()
		return
	}
	if err := s.store.ManageAgent(r.Context(), in.ID, in.Action, in.Request, in.Certificate, in.Check); err != nil {
		if !errors.Is(err, store.ErrRecheck) && !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, 503, "agent_unavailable", "Agent service unavailable.")
			return
		}
		writeError(w, 409, "agent_conflict", "Refresh the agent and check certificate coverage and pending requests.")
		return
	}
	w.WriteHeader(204)
}

const agentPrefix = "certflow-agent/v1\n"

func validMessage(m store.AgentMessage) bool {
	if !looksLikeUUID(m.ID) || !validSiteHostname(m.Host) || m.Port < 1 || m.Port > 65535 || m.Capability != "tls-leaf.v1" || len(m.Key) != ed25519.PublicKeySize {
		return false
	}
	age := time.Since(time.Unix(0, m.Stamp))
	if age < -time.Minute || age > time.Minute {
		return false
	}
	if m.Observed != "" {
		if _, err := hex.DecodeString(m.Observed); err != nil || len(m.Observed) != 64 || strings.ToLower(m.Observed) != m.Observed {
			return false
		}
	}
	if m.Action != "register" && m.Grant != "" || m.Action != "rotate" && len(m.Next) > 0 || m.Action != "result" && (m.Check != "" || m.Lease != "") {
		return false
	}
	switch m.Action {
	case "register":
		return len(m.Grant) == 43
	case "rotate":
		return len(m.Next) == ed25519.PublicKeySize && !bytes.Equal(m.Key, m.Next)
	case "poll", "heartbeat":
		return true
	case "result":
		return looksLikeUUID(m.Check) && looksLikeUUID(m.Lease)
	}
	return false
}

// No user session or browser cookies on this endpoint. Sign the original
// bounded JSON bytes, not a re-encoded representation.
func (s *Server) agentExchange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reject := func() { writeError(w, 403, "agent_rejected", "Agent request rejected.") }
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		reject()
		return
	}
	var m store.AgentMessage
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(&struct{}{}) != io.EOF || !validMessage(m) {
		reject()
		return
	}
	signed := append([]byte(agentPrefix), body...)
	verify := func(key []byte, header string) bool {
		signature, err := base64.StdEncoding.DecodeString(r.Header.Get(header))
		return err == nil && ed25519.Verify(key, signed, signature)
	}
	if !verify(m.Key, "X-Agent-Signature") || m.Action == "rotate" && !verify(m.Next, "X-Agent-Next") {
		reject()
		return
	}
	reply, err := s.store.ExchangeAgent(r.Context(), m)
	if err != nil {
		if !errors.Is(err, store.ErrRecheck) && !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, 503, "agent_unavailable", "Agent service unavailable.")
			return
		}
		reject()
		return
	}
	writeJSON(w, 200, reply)
}
