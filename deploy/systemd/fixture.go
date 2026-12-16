// Standalone loopback fixture for the service lifecycle test. The image pilot
// separately exercises the real Console, queue and control plane.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
)

func main() {
	const id = "aa7fe0cc-f898-469b-ad6e-64e95954e0fd"
	var token [32]byte
	_, _ = rand.Read(token[:])
	grant := base64.RawURLEncoding.EncodeToString(token[:])
	var device ed25519.PublicKey
	var mu sync.Mutex
	var fingerprint string
	s := httptest.NewUnstartedServer(nil)
	port := s.Listener.Addr().(*net.TCPAddr).Port
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var m struct {
			ID, Grant, Action, Host, Observed string
			Port                              int
			Key                               []byte
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-Agent-Signature"))
		if err != nil || r.Method != "POST" || r.URL.Path != "/api/agent/v1" ||
			json.Unmarshal(raw, &m) != nil || m.ID != id || m.Host != "example.com" ||
			m.Port != port || m.Observed != fingerprint || len(m.Key) != ed25519.PublicKeySize ||
			!ed25519.Verify(m.Key, append([]byte("certflow-agent/v1\n"), raw...), sig) {
			log.Fatal("invalid TLS observation or signed request")
		}
		if device == nil {
			if m.Action != "register" || m.Grant != grant {
				log.Fatal("invalid enrollment")
			}
			device = m.Key
		} else if m.Action != "poll" || !device.Equal(ed25519.PublicKey(m.Key)) {
			log.Fatal("unexpected action or device identity changed")
		}
		fmt.Println(m.Action)
		_, _ = io.WriteString(w, `{"generation":1}`)
	})
	// The test leaf covers both the HTTPS origin and the loopback site SNI.
	s.StartTLS()
	defer s.Close()
	mu.Lock()
	fingerprint = fmt.Sprintf("%x", sha256.Sum256(s.Certificate().Raw))
	mu.Unlock()
	write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
	write("code.secret", []byte(id+"."+grant))
	write("port", []byte(fmt.Sprint(port)))
	select {}
}

func write(name string, data []byte) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}
