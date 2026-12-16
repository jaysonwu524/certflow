package onepanel

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type panelTransport func(*http.Request) (*http.Response, error)

func (f panelTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPagination(t *testing.T) {
	for _, mode := range []string{"complete", "changed", "missing", "duplicate", "truncated", "redirect", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			count := 0
			tr := panelTransport(func(r *http.Request) (*http.Response, error) {
				count++
				raw, err := io.ReadAll(r.Body)
				if err != nil || !strings.Contains(string(raw), fmt.Sprintf(`"page":%d,`, count)) {
					t.Fatal("incorrect page")
				}
				items := []string{}
				total := 51
				code := 200
				start, end := (count-1)*50+1, min(count*50, 51)
				if count == 2 {
					switch mode {
					case "changed":
						total = 52
					case "missing":
						end = 50
					case "duplicate":
						start, end = 1, 1
					case "redirect":
						code = 307
					}
				}
				for id := start; id <= end; id++ {
					items = append(items, fmt.Sprintf(`{"id":%d,"primaryDomain":"app-%d.example.org"}`, id, id))
				}
				out := fmt.Sprintf(`{"code":200,"data":{"total":%d,"items":[%s]}}`, total, strings.Join(items, ","))
				if count == 2 && mode == "truncated" {
					out = out[:len(out)-1]
				}
				if count == 2 && mode == "oversized" {
					out += strings.Repeat(" ", 4<<20)
				}
				return &http.Response{Request: r, StatusCode: code, Header: http.Header{"Location": {"https://elsewhere.example.org"}}, Body: io.NopCloser(strings.NewReader(out))}, nil
			})
			c := &client{remaining: 32 << 20, origin: "https://panel.example.org", key: []byte("mock"), http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
			got, err := pages(t.Context(), c, "search", "primary_domain", func(s Site) (int64, string) { return s.ID, s.Primary })
			if count != 2 || (mode == "complete" && (err != nil || len(got) != 51)) || (mode != "complete" && (err == nil || got != nil)) {
				t.Fatalf("calls=%d got=%d err=%v", count, len(got), err)
			}
		})
	}
}

func TestNoRedirectOrRetry(t *testing.T) {
	calls := 0
	tr := panelTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{Request: r, StatusCode: 307, Header: http.Header{"Location": {"https://elsewhere.example.org"}}, Body: http.NoBody}, nil
	})
	_, step := Discover(t.Context(), tr, "https://panel.example.org", []byte("mock"))
	if calls != 1 || step != "sites" {
		t.Fatalf("calls=%d step=%s", calls, step)
	}
}

func TestNodeNames(t *testing.T) {
	for _, nodes := range [][]string{{""}, {"local"}, {"east", "east"}, {" east"}, {"a@b"}, {"x,y"}, {"x\ny"}, {strings.Repeat("x", 129)}, {"1", "2", "3", "4", "5", "6", "7", "8", "9"}} {
		if ValidNodes(nodes) {
			t.Fatal("invalid node scope accepted", nodes)
		}
	}
	if !ValidNodes([]string{"杭州 2", "a+b"}) || !ValidNodes(nil) {
		t.Fatal("valid node scope rejected")
	}
}
