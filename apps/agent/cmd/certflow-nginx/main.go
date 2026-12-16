// certflow-nginx operates on a single, locally configured Nginx prefix.
// It is deliberately separate from the networked, read-only agent.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

type change struct {
	ID       string `json:"request"`
	Revision string `json:"revision"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type journal struct {
	change
	State string `json:"state"`
}

var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var requestID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (c change) valid() bool {
	return requestID.MatchString(c.ID) && digest.MatchString(c.Revision) && digest.MatchString(c.From) && digest.MatchString(c.To) && c.From != c.To
}

const pending = ".certflow-pending.json"
const recovery = "recovery_required"
const applied = "verified"
const restored = "rolled_back"

func (s *site) current() string {
	dest, err := os.Readlink(s.path("current"))
	fp, ok := strings.CutPrefix(dest, "versions/")
	if err != nil || !ok || !digest.MatchString(fp) {
		return ""
	}
	return fp
}

func (s *site) switchLink(from, to string) bool {
	if !s.same() || s.current() != from || !s.version(to) {
		return false
	}
	temp, err := os.MkdirTemp(s.dir, ".switch-*")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(temp) }()
	link := filepath.Join(temp, "next")
	return os.Symlink("versions/"+to, link) == nil && os.Rename(link, s.path("current")) == nil && syncDir(s.dir) == nil
}

func (s *site) ready(fp string) bool {
	return digest.MatchString(fp) && s.current() == fp && s.version(fp) && s.handshake() == fp && s.same()
}

func (s *site) record(file string, c change, state string) bool {
	raw, err := json.Marshal(journal{c, state})
	return err == nil && write(s.path(file), raw) == nil
}

func receipt(c change) string { return ".certflow-done-" + c.ID + ".json" }

func (s *site) finish(c change, state string) string {
	if !s.record(receipt(c), c, state) || os.Remove(s.path(pending)) != nil || syncDir(s.dir) != nil {
		return recovery
	}
	return state
}

func (s *site) reload(fp string) bool {
	return s.current() == fp && s.same() && s.version(fp) && s.nginx("nginx.conf", "-t", "-q") &&
		s.same() && s.current() == fp && s.nginx("nginx.conf", "-s", "reload") && s.wait(fp) && s.ready(fp)
}

func (s *site) rollback(c change) string {
	if !s.record(pending, c, "restoring") {
		return recovery
	}
	switch s.current() {
	case c.To:
		if !s.switchLink(c.To, c.From) {
			return recovery
		}
	case c.From:
	default:
		return recovery
	}
	if !s.reload(c.From) {
		return recovery
	}
	return s.finish(c, restored)
}

func (s *site) resume(j journal) string {
	if !j.valid() || s.revision != j.Revision {
		return recovery
	}
	// Completion was synced but removing the intent was interrupted.
	if state := s.previous(j.change); state != "" {
		if state != applied && state != restored {
			return recovery
		}
		return s.finish(j.change, state)
	}
	switch j.State {
	case "switching":
		// A lost acknowledgement must never trigger another forward reload.
		if s.current() == j.To && s.wait(j.To) && s.ready(j.To) {
			return s.finish(j.change, applied)
		}
		if s.current() == j.From && s.ready(j.From) {
			return s.finish(j.change, restored)
		}
	case "restoring":
		// A crash may have interrupted the rollback before signalling the master.
	default:
		return recovery
	}
	return s.rollback(j.change)
}

func (s *site) previous(c change) string {
	if raw, err := read(s.path(receipt(c))); err == nil {
		var j journal
		if json.Unmarshal(raw, &j) != nil || j.change != c {
			return "request_conflict"
		}
		if j.State == applied && s.ready(c.To) {
			return applied
		}
		if j.State == restored && s.ready(c.From) {
			return restored
		}
		return "drift"
	} else if !errors.Is(err, os.ErrNotExist) {
		return "request_conflict"
	}
	return ""
}

func (s *site) apply(c change, input io.Reader) string {
	if !c.valid() || c.Revision != s.revision {
		return "invalid_request"
	}
	if state := s.previous(c); state != "" {
		return state
	}
	if !s.ready(c.From) {
		return "drift"
	}
	if err := s.stage(input, c.To); err != nil {
		if errors.Is(err, errConfig) {
			return "config_failed"
		}
		return "invalid_material"
	}
	if !s.ready(c.From) || !s.version(c.To) {
		return "drift"
	}
	if !s.record(pending, c, "switching") {
		return recovery
	}
	if !s.switchLink(c.From, c.To) {
		return recovery
	}
	if !s.reload(c.To) {
		return s.rollback(c)
	}
	return s.finish(c, applied)
}

type result struct {
	State    string `json:"state"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Revision string `json:"revision,omitempty"`
	From     string `json:"from,omitempty"`
}

func run(dir, action string, c change, input io.Reader) result {
	fail := func(state string) result { return result{State: state} }
	if !filepath.IsAbs(dir) || !privateDir(dir) || !privateDir(filepath.Join(dir, "versions")) || !privateDir(filepath.Join(dir, "logs")) {
		return fail("invalid_target")
	}
	lock, err := os.Open(dir)
	if err != nil {
		return fail("invalid_target")
	}
	defer func() { _ = lock.Close() }()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return fail("busy")
	}
	s, err := load(dir)
	if err != nil {
		return fail("invalid_target")
	}
	if raw, err := read(s.path(pending)); err == nil {
		var j journal
		if action != "recover" || json.Unmarshal(raw, &j) != nil {
			return fail(recovery)
		}
		return result{State: s.resume(j)}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(recovery)
	}
	switch action {
	case "plan":
		from := s.current()
		if !s.ready(from) {
			return fail("drift")
		}
		if !s.nginx("nginx.conf", "-t", "-q") {
			return fail("config_failed")
		}
		return result{State: "ready", Host: s.Host, Port: s.Port, Revision: s.revision, From: from}
	case "apply":
		return result{State: s.apply(c, input)}
	case "recover":
		return fail("no_pending_change")
	default:
		return fail("invalid_request")
	}
}

func main() {
	dir := flag.String("prefix", "", "absolute path to dedicated Nginx prefix")
	var c change
	flag.StringVar(&c.ID, "request", "", "unique 32-character lowercase hex request ID")
	flag.StringVar(&c.Revision, "revision", "", "target revision from plan")
	flag.StringVar(&c.From, "from", "", "current leaf SHA-256 from plan")
	flag.StringVar(&c.To, "to", "", "expected new leaf SHA-256")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "expected plan, apply or recover")
		os.Exit(2)
	}
	out := run(*dir, flag.Arg(0), c, os.Stdin)
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil || out.State != "ready" && out.State != applied {
		os.Exit(1)
	}
}
