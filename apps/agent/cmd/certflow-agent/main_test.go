package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	var active ed25519.PublicKey
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m message
		if json.Unmarshal(raw, &m) != nil || r.URL.Path != "/api/agent/v1" {
			t.Error("wire format")
			w.WriteHeader(400)
			return
		}
		verify := func(header string, key []byte) bool {
			sig, _ := base64.StdEncoding.DecodeString(r.Header.Get(header))
			return ed25519.Verify(key, append([]byte("certflow-agent/v1\n"), raw...), sig)
		}
		if !verify("X-Agent-Signature", active) {
			w.WriteHeader(403)
			return
		}
		if m.Action == "rotate" {
			if !verify("X-Agent-Next", m.Next) {
				t.Error("missing proof")
				w.WriteHeader(403)
				return
			}
			active = m.Next
			w.WriteHeader(502)
			return
		}
		_, _ = io.WriteString(w, `{"generation":2}`)
	}))
	defer srv.Close()
	old := client
	client = srv.Client()
	defer func() { client = old }()
	i := identity{Origin: srv.URL, ID: "device", Host: "test.example", Port: 0, Seed: newSeed()}
	active = ed25519.NewKeyFromSeed(i.Seed).Public().(ed25519.PublicKey)
	if err := i.rotate(context.Background(), path); err != offline {
		t.Fatal("expected lost response")
	}
	var restored identity
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &restored) != nil || len(restored.Pending) != 32 {
		t.Fatal("missing rotation journal")
	}
	if err = restored.rotate(t.Context(), path); err != nil || restored.Pending != nil || !active.Equal(ed25519.NewKeyFromSeed(restored.Seed).Public()) {
		t.Fatal("failed to recover")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("identity permissions")
	}
}

func TestOrigin(t *testing.T) {
	for _, value := range []string{"http://example.org", "https://user@example.org", "https://example.org/path", "https://example.org?", "https://example.org#test"} {
		if validOrigin(value) {
			t.Fatal("unexpected origin accepted")
		}
	}
	if !validOrigin("https://console.example.org:8443") {
		t.Fatal("rejected HTTPS origin")
	}
}
