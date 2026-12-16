package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxBytes = 1 << 20

var errInvalid = errors.New("invalid local target or material")
var errConfig = errors.New("candidate configuration rejected")

func fingerprint(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func privateDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0700
}

func read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > maxBytes {
		return nil, errInvalid
	}
	return os.ReadFile(path)
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

func write(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

type target struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Nginx   string `json:"nginx"`
	LocalCA bool   `json:"localCA"`
}

type site struct {
	target
	dir, revision string
	config        []byte
	roots         *x509.CertPool
}

func (s *site) path(name string) string { return filepath.Join(s.dir, name) }

func load(dir string) (*site, error) {
	s := &site{dir: dir}
	data, err := read(s.path("target.json"))
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&s.target) != nil || d.Decode(&struct{}{}) != io.EOF || !filepath.IsAbs(s.Nginx) || s.Port < 1 || s.Port > 65535 ||
		len(s.Host) > 253 || net.ParseIP(s.Host) != nil || !strings.Contains(s.Host, ".") {
		return nil, errInvalid
	}
	for _, label := range strings.Split(s.Host, ".") {
		if !dnsLabel.MatchString(label) {
			return nil, errInvalid
		}
	}
	var ca []byte
	if s.LocalCA {
		ca, err = read(s.path("ca.pem"))
		s.roots = x509.NewCertPool()
		if err != nil || !s.roots.AppendCertsFromPEM(ca) {
			return nil, errInvalid
		}
	}
	s.config, err = read(s.path("nginx.conf"))
	if err != nil {
		return nil, err
	}
	// A dedicated, operator-owned prefix with one site and no include files.
	// The staging copy lives beside nginx.conf, preserving all relative paths.
	clean := comments.ReplaceAllString(string(s.config), "")
	if strings.Count(clean, "current/") != 2 || forbidden.MatchString(clean) || len(serverBlock.FindAllString(clean, -1)) != 1 {
		return nil, errInvalid
	}
	for directive, value := range map[string]string{
		"pid": "logs/nginx.pid", "server_name": s.Host,
		"listen":          "127.0.0.1:" + strconv.Itoa(s.Port) + " ssl",
		"ssl_certificate": "current/fullchain.pem", "ssl_certificate_key": "current/key.pem",
	} {
		re := regexp.MustCompile(`(?:^|[;{}])\s*` + directive + `\s+([^;]+);`)
		if got := re.FindStringSubmatch(clean); len(got) != 2 || strings.TrimSpace(got[1]) != value || len(regexp.MustCompile(`\b`+directive+`\s+`).FindAllString(clean, -1)) != 1 {
			return nil, errInvalid
		}
	}
	s.revision = fingerprint([]byte(fingerprint(data) + fingerprint(s.config) + fingerprint(ca)))
	return s, nil
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var comments = regexp.MustCompile(`#[^\n]*`)
var forbidden = regexp.MustCompile(`\b(include|load_module)\s`)
var serverBlock = regexp.MustCompile(`\bserver\s*\{`)

func (s *site) same() bool {
	fresh, err := load(s.dir)
	return err == nil && fresh.revision == s.revision
}

func (s *site) nginx(config string, args ...string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, s.Nginx, append([]string{"-p", s.dir + "/", "-c", config, "-e", "stderr"}, args...)...)
	c.Dir = s.dir
	c.Env = []string{"LANG=C"}
	return c.Run() == nil
}

func (s *site) preflight(versionDir string) bool {
	f, err := os.CreateTemp(s.dir, ".check-*.conf")
	if err != nil {
		return false
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(bytes.ReplaceAll(s.config, []byte("current/"), []byte("versions/"+filepath.Base(versionDir)+"/")))
	return f.Close() == nil && err == nil && s.nginx(filepath.Base(f.Name()), "-t", "-q")
}

func (s *site) handshake() string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12, RootCAs: s.roots}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port)))
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	return fingerprint(conn.(*tls.Conn).ConnectionState().PeerCertificates[0].Raw)
}

// Require fresh handshakes across several accepts during graceful worker turnover.
func (s *site) wait(fp string) bool {
	consecutive := 0
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		if s.handshake() == fp {
			consecutive++
			if consecutive == 3 {
				return true
			}
		} else {
			consecutive = 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func (s *site) valid(chain, key []byte, fp string) bool {
	pair, err := tls.X509KeyPair(chain, key)
	if err != nil || fingerprint(pair.Certificate[0]) != fp {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.IsCA {
		return false
	}
	intermediates := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		cert, err := x509.ParseCertificate(der)
		if err != nil || !cert.IsCA {
			return false
		}
		intermediates.AddCert(cert)
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: s.roots, Intermediates: intermediates, DNSName: s.Host})
	return err == nil
}

func (s *site) version(fp string) bool {
	dir := s.path("versions/" + fp)
	if !privateDir(dir) {
		return false
	}
	chain, err := read(filepath.Join(dir, "fullchain.pem"))
	if err != nil {
		return false
	}
	key, err := read(filepath.Join(dir, "key.pem"))
	return err == nil && s.valid(chain, key, fp)
}

// Only the local process reads this bounded stream. Persist canonical PEM,
// never the raw input, in a new private directory on the same filesystem.
func (s *site) stage(input io.Reader, fp string) error {
	raw, err := io.ReadAll(io.LimitReader(input, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return errInvalid
	}
	var chain, key []byte
	for len(bytes.TrimSpace(raw)) > 0 {
		block, rest := pem.Decode(raw)
		if block == nil || len(block.Headers) > 0 || key != nil {
			return errInvalid
		}
		switch block.Type {
		case "CERTIFICATE":
			chain = append(chain, pem.EncodeToMemory(block)...)
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY":
			key = pem.EncodeToMemory(block)
		default:
			return errInvalid
		}
		raw = rest
	}
	if !s.valid(chain, key, fp) {
		return errInvalid
	}
	dest := s.path("versions/" + fp)
	if _, err = os.Lstat(dest); err == nil {
		// Never overwrite a previous version, including during explicit rollback.
		if !s.version(fp) {
			return errInvalid
		}
		cert, e := read(filepath.Join(dest, "fullchain.pem"))
		if e != nil || !bytes.Equal(cert, chain) {
			return errInvalid
		}
		if !s.preflight(dest) {
			return errConfig
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temp, err := os.MkdirTemp(s.path("versions"), ".candidate-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	if err = write(filepath.Join(temp, "fullchain.pem"), chain); err != nil {
		return err
	}
	if err = write(filepath.Join(temp, "key.pem"), key); err != nil {
		return err
	}
	if !s.preflight(temp) {
		return errConfig
	}
	if err = os.Rename(temp, dest); err != nil {
		return err
	}
	return syncDir(s.path("versions"))
}
