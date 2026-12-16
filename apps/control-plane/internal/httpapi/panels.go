package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/onepanel"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func panelOrigin(value string) string {
	value = strings.TrimSpace(value)
	u, err := url.Parse(value)
	if err != nil || len(value) > 512 || u.Scheme != "https" || u.User != nil || u.Host == "" || strings.ContainsAny(value, "?#%") || (u.Path != "" && u.Path != "/") || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicWebhookIP(ip) {
			return ""
		}
		host = ip.String()
	} else if !validSiteHostname(host) {
		return ""
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return ""
		}
		port = strconv.Itoa(int(n))
	}
	if port != "" && port != "443" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host
}

func panelDial(ctx context.Context, network, address string) (net.Conn, error) {
	hostname, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	return dialPublic(ctx, network, hostname, port)
}

func (s *Server) listPanels(w http.ResponseWriter, r *http.Request) {
	data, err := s.store.Panels(r.Context())
	if err != nil {
		writeError(w, 500, "panel_unavailable", "Could not load connections.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"panels": data})
}

func (s *Server) panelAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action, Name, Origin, APIKey string
		Nodes                        []string
		Revision                     int64
	}
	if !decodeBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	p := store.Panel{ID: strings.ToLower(chi.URLParam(r, "panelID")), Revision: in.Revision}
	invalid := func() {
		writeError(w, 422, "panel_input", "Check the name, public HTTPS panel origin and API key. Use a host and optional port only.")
	}
	saved := func(ok bool, err error) bool {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, 500, "panel_unavailable", "Cannot access connection settings.")
			return false
		}
		if !ok {
			writeError(w, 409, "panel_conflict", "Connection already exists, changed or has active plans. Stop plans before removal.")
			return false
		}
		return true
	}
	key := []byte(strings.TrimSpace(in.APIKey))
	if in.Action == "create" {
		p.Name = strings.TrimSpace(in.Name)
		p.Origin = panelOrigin(in.Origin)
		if !onepanel.ValidNodes(in.Nodes) {
			writeError(w, 422, "panel_nodes", "Enter up to eight distinct remote node names. Omit local, commas and @.")
			return
		}
		if p.ID != "" || p.Revision != 0 || p.Name == "" || len(p.Name) > 120 || p.Origin == "" {
			invalid()
			return
		}
		p.ID = id.New()
	} else {
		if len(in.Nodes) > 0 || !looksLikeUUID(p.ID) || p.Revision < 1 || in.Name != "" || in.Origin != "" {
			invalid()
			return
		}
		if in.Action == "remove" {
			if saved(s.store.RemovePanel(ctx, p.ID, p.Revision)) {
				w.WriteHeader(204)
			}
			return
		}
		if in.Action != "rotate" && in.Action != "refresh" {
			invalid()
			return
		}
		access, err := s.store.PanelAccess(ctx, p.ID, p.Revision)
		if !saved(err == nil, err) {
			return
		}
		p.Origin, in.Nodes = access.Origin, access.Nodes
		if in.Action == "refresh" {
			key, err = s.box.Open("panel", actor(r).ID+":"+p.ID+":"+p.Origin, access.Ciphertext)
			if err != nil {
				saved(false, err)
				return
			}
		}
	}
	if len(key) == 0 || len(key) > 512 {
		invalid()
		return
	}
	defer clear(key)
	p.Snapshot, p.FailedStep = s.readPanel(ctx, p.Origin, key, in.Nodes)
	if p.FailedStep != "" {
		if in.Action == "refresh" && !saved(s.store.SavePanel(r.Context(), p, nil)) {
			return
		}
		panelReadError(w, p.FailedStep)
		return
	}
	var ciphertext []byte
	if in.Action != "refresh" {
		var err error
		ciphertext, err = s.box.Seal("panel", actor(r).ID+":"+p.ID+":"+p.Origin, key)
		if err != nil {
			saved(false, err)
			return
		}
	}
	if saved(s.store.SavePanel(ctx, p, ciphertext)) {
		writeJSON(w, 200, map[string]string{"id": p.ID})
	}
}

func (s *Server) readPanel(ctx context.Context, origin string, key []byte, nodes []string) (onepanel.Snapshot, string) {
	return onepanel.Discover(ctx, s.panelClientTransport(), origin, key, nodes...)
}
func (s *Server) panelClientTransport() http.RoundTripper {
	transport := s.panelTransport
	if transport == nil {
		transport = &http.Transport{DialContext: panelDial, TLSHandshakeTimeout: 8 * time.Second}
	}
	return transport
}

func panelReadError(w http.ResponseWriter, step string) {
	step, node, _ := strings.Cut(step, "@")
	messages := map[string]string{
		"sites":        "Could not read websites. Check public HTTPS, panel version, time, API access and IP allowlist.",
		"certificates": "Certificate list incomplete. Check read permissions.",
		"domains":      "Could not read website domains. Check permissions and retry.",
		"bindings":     "Site and certificate links changed. Refresh and retry.",
	}
	message := messages[step]
	if node != "" {
		message = "Node " + node + ". " + message
	}
	writeError(w, 422, "panel_"+step, message)
}
