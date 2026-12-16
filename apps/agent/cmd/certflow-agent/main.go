// CertFlow Agent v1 checks the TLS listener on loopback only.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var roots *x509.CertPool

type identity struct {
	Origin, ID, Host string
	Port             int
	Seed, Pending    []byte
}

type message struct {
	ID         string `json:"id"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Action     string `json:"action"`
	Capability string `json:"capability"`
	Stamp      int64  `json:"stamp"`
	Key        []byte `json:"key"`
	Next       []byte `json:"next,omitempty"`
	Grant      string `json:"grant,omitempty"`
	Observed   string `json:"observed,omitempty"`
	Check      string `json:"check,omitempty"`
	Lease      string `json:"lease,omitempty"`
}

type reply struct {
	Generation   int64 `json:"generation"`
	Check, Lease string
}

var rejected = errors.New("agent request rejected")
var offline = errors.New("control plane unavailable")
var invalid = errors.New("invalid agent settings or identity")

func (i identity) inspect(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: i.Host, RootCAs: roots}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(i.Port)))
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	return fmt.Sprintf("%x", sha256.Sum256(conn.(*tls.Conn).ConnectionState().PeerCertificates[0].Raw))
}

var client = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (i identity) exchange(ctx context.Context, m message) (reply, error) {
	var out reply
	m.ID, m.Host, m.Port = i.ID, i.Host, i.Port
	m.Capability = "tls-leaf.v1"
	m.Observed = i.inspect(ctx)
	m.Stamp = time.Now().UnixNano()
	key := ed25519.NewKeyFromSeed(i.Seed)
	m.Key = key.Public().(ed25519.PublicKey)
	var next ed25519.PrivateKey
	if m.Action == "rotate" {
		next = ed25519.NewKeyFromSeed(i.Pending)
		m.Next = next.Public().(ed25519.PublicKey)
	}
	body, err := json.Marshal(m)
	if err != nil {
		return out, invalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.Origin+"/api/agent/v1", bytes.NewReader(body))
	if err != nil {
		return out, invalid
	}
	signed := append([]byte("certflow-agent/v1\n"), body...)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(key, signed)))
	if next != nil {
		req.Header.Set("X-Agent-Next", base64.StdEncoding.EncodeToString(ed25519.Sign(next, signed)))
	}
	res, err := client.Do(req)
	if err != nil {
		return out, offline
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == 403 {
		return out, rejected
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&out) != nil || out.Generation < 1 {
		return out, offline
	}
	return out, nil
}

func save(file string, i identity) error {
	dir := filepath.Dir(file)
	temp, err := os.CreateTemp(dir, ".agent-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	err = json.NewEncoder(temp).Encode(i)
	if err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(temp.Name(), file); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	return parent.Sync()
}

func newSeed() []byte {
	seed := make([]byte, ed25519.SeedSize)
	_, _ = rand.Read(seed)
	return seed
}

// Persist both keys until the new one is acknowledged. A lost response
// after the server commits a rotation can be resolved with a heartbeat.
func (i *identity) rotate(ctx context.Context, file string) error {
	if len(i.Pending) == 0 {
		i.Pending = newSeed()
		if err := save(file, *i); err != nil {
			return err
		}
	}
	updated := *i
	updated.Seed, updated.Pending = i.Pending, nil
	if _, err := i.exchange(ctx, message{Action: "rotate"}); err != nil {
		if !errors.Is(err, rejected) {
			return err
		}
		if _, err = updated.exchange(ctx, message{Action: "heartbeat"}); err != nil {
			return err
		}
	}
	if err := save(file, updated); err != nil {
		return err
	}
	*i = updated
	return nil
}

func (i identity) poll(ctx context.Context) error {
	work, err := i.exchange(ctx, message{Action: "poll"})
	if err != nil || work.Check == "" {
		return err
	}
	if work.Lease == "" {
		return invalid
	}
	_, err = i.exchange(ctx, message{Action: "result", Check: work.Check, Lease: work.Lease})
	return err
}

func validOrigin(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && !strings.ContainsAny(value, "?#%")
}

func run(ctx context.Context) error {
	ca := flag.String("ca", "", "optional PEM trust bundle for the console and local TLS site")
	state := flag.String("state", "agent.json", "identity file in a private directory")
	origin := flag.String("origin", "", "HTTPS origin of the CertFlow console")
	host := flag.String("host", "", "approved TLS hostname")
	port := flag.Int("port", 443, "approved loopback TLS port")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("expected enroll, rotate, once or run")
	}
	action := flag.Arg(0)
	if *ca != "" {
		raw, err := os.ReadFile(*ca)
		roots = x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(raw) {
			return invalid
		}
		client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	}
	dir, err := os.Stat(filepath.Dir(*state))
	if err != nil || dir.Mode().Perm()&0077 != 0 {
		return errors.New("use a private state directory (0700)")
	}
	lock, err := os.OpenFile(*state+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("agent state in use")
	}
	var i identity
	info, err := os.Lstat(*state)
	exists := err == nil
	if exists {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return invalid
		}
		raw, e := os.ReadFile(*state)
		if e != nil || json.Unmarshal(raw, &i) != nil || !validOrigin(i.Origin) || len(i.Seed) != 32 || (len(i.Pending) != 0 && len(i.Pending) != 32) {
			return invalid
		}
	} else if !errors.Is(err, os.ErrNotExist) || action != "enroll" {
		return invalid
	}
	if action == "enroll" {
		code, e := io.ReadAll(io.LimitReader(os.Stdin, 128))
		agent, grant, ok := strings.Cut(strings.TrimSpace(string(code)), ".")
		base := strings.TrimSuffix(*origin, "/")
		*host = strings.TrimSuffix(strings.ToLower(*host), ".")
		if e != nil || !ok || len(agent) != 36 || len(grant) != 43 || !validOrigin(base) || *host == "" || *port < 1 || *port > 65535 {
			return invalid
		}
		if exists {
			if agent != i.ID || base != i.Origin || *host != i.Host || *port != i.Port {
				return invalid
			}
			// Retrying enrollment never overwrites a working identity.
			if _, e = i.exchange(ctx, message{Action: "heartbeat"}); e == nil {
				return nil
			}
		} else {
			i = identity{Origin: base, ID: agent, Host: *host, Port: *port, Seed: newSeed()}
			if err = save(*state, i); err != nil {
				return err
			}
		}
		_, err = i.exchange(ctx, message{Action: "register", Grant: grant})
		return err
	}
	if action == "rotate" {
		return i.rotate(ctx, *state)
	}
	if action != "run" && action != "once" {
		return invalid
	}
	for ctx.Err() == nil {
		if len(i.Pending) > 0 {
			err = i.rotate(ctx, *state)
		} else {
			err = nil
		}
		if err == nil {
			err = i.poll(ctx)
		}
		if action == "once" {
			return err
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Agent check incomplete. Retrying in 30 seconds.")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(30 * time.Second):
		}
	}
	return nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
