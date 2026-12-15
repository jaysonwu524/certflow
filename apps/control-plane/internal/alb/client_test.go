package alb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

func TestPagination(t *testing.T) {
	for _, mode := range []string{"complete", "partial", "cycle", "truncated", "last-page-omits-total"} {
		count := 0
		err := pages(func(p url.Values) (string, int, int, error) {
			if p.Get("MaxResults") != "100" {
				t.Fatal(p)
			}
			if count == 0 {
				count = 100
				if mode == "truncated" {
					return "", 100, 101, nil
				}
				return "second", 100, 101, nil
			}
			if p.Get("NextToken") != "second" {
				t.Fatal(p)
			}
			count++
			switch mode {
			case "last-page-omits-total":
				return "", 0, 0, nil
			case "partial":
				return "", 0, 0, errors.New("limited")
			case "cycle":
				return "second", 1, 101, nil
			}
			return "", 1, 101, nil
		})
		if (err == nil) != (mode == "complete") || err == nil && count != 101 {
			t.Fatal(mode, count, err)
		}
	}
}

type testProvider func(*http.Request) (*http.Response, error)

func (send testProvider) RoundTrip(req *http.Request) (*http.Response, error) { return send(req) }

func TestFirstReplacement(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		lost, blocked       bool
		writes              int
	}{
		{"success", "old", "desired", false, false, 1},
		{"lost response", "old", "desired", true, false, 1},
		{"already applied", "desired", "", false, false, 0},
		{"manual change", "external", "", false, true, 0},
		{"inconsistent readback", "old", "external", false, true, 1},
		{"missing default", "old", "", false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, writes, records := tc.before, 0, 0
			transport := testProvider(func(req *http.Request) (*http.Response, error) {
				body := "{}"
				switch req.FormValue("Action") {
				case "GetListenerAttribute":
					body = fmt.Sprintf(`{"ListenerStatus":"Running","ListenerPort":443,"ListenerProtocol":"HTTPS","Certificates":[{"CertificateId":%q,"IsDefault":true},{"CertificateId":"other","IsDefault":false}]}`, current)
				case "UpdateListenerAttribute":
					writes++
					if req.FormValue("Certificates.1.CertificateId") != "desired" || req.FormValue("Certificates.2.CertificateId") != "other" {
						t.Fatal("unexpected binding change")
					}
					current = tc.after
					if tc.lost {
						return nil, context.DeadlineExceeded
					}
				default:
					t.Fatal("unexpected operation")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			c := &Client{rpc: aliyunrpc.New(&http.Client{Transport: transport})}
			err := c.ReplaceDefaultCertificate(t.Context(), Credentials{AccessKeyID: "test", AccessKeySecret: "test"}, "test", "listener", "desired", "old", func(actual string) error {
				records++
				if actual != current {
					t.Fatalf("recorded %q, observed %q", actual, current)
				}
				return nil
			})
			if (tc.blocked && !errors.Is(err, ErrBindingChanged)) || (!tc.blocked && err != nil) || writes != tc.writes || records != 1 {
				t.Fatalf("writes %d records %d error %v", writes, records, err)
			}
		})
	}
}
