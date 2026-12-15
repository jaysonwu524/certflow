package edge

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

func TestOSS(t *testing.T) {
	target := Target{Product: "oss", Bucket: "test-bucket", Account: "1234", Region: "cn-shanghai", Host: "img.example.org"}
	keys := aliyunrpc.Credentials{AccessKeyID: "test", AccessKeySecret: "test"}
	const cname = `<Cname><Domain>img.example.org</Domain><Status>Enabled</Status><LastModified>2026-01-01T00:00:00Z</LastModified>%s</Cname>`
	const cert = `<Certificate><Type>CAS</Type><CertId>800-cn-hangzhou</CertId><Status>Enabled</Status><ValidEndDate>Oct 7 23:59:59 2026 GMT</ValidEndDate></Certificate>`
	wrap := func(item string) string {
		return "<ListCnameResult><Bucket>test-bucket</Bucket><Owner>1234</Owner>" + item + "</ListCnameResult>"
	}
	current := fmt.Sprintf(cname, cert)
	valid := wrap(current)
	body := valid
	var writes []string
	code := 200
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "test-bucket.oss-cn-shanghai.aliyuncs.com" || r.URL.Path != "/" || !r.URL.Query().Has("cname") || !strings.HasPrefix(r.Header.Get("Authorization"), "OSS4-HMAC-SHA256 Credential=test/") || !strings.Contains(r.Header.Get("Authorization"), "/cn-shanghai/oss/aliyun_v4_request") {
			t.Fatalf("unexpected OSS request %v", r.URL)
		}
		out := body
		if r.Method == "POST" && r.URL.Query().Get("comp") == "add" {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			writes = append(writes, string(b))
			out = ""
		} else if r.Method != "GET" || r.URL.Query().Has("comp") {
			t.Fatal("unexpected method")
		}
		return &http.Response{Request: r, StatusCode: code, Header: http.Header{"X-Oss-Request-Id": {"ref"}, "Location": {"https://elsewhere.example.org/"}}, Body: io.NopCloser(strings.NewReader(out))}, nil
	})
	c := New(&http.Client{Transport: tr})
	read := func() (Binding, error) { return c.Read(t.Context(), keys, target) }
	old, err := read()
	if err != nil || old.ID != "800" || old.Kind != "cas" || old.Expiry == "" || !old.Ready() || old.BoundAt == "" {
		t.Fatalf("%+v %v", old, err)
	}
	for _, bad := range []string{
		"", wrap(""), wrap(current + current),
		strings.Replace(valid, "1234", "2345", 1),
		strings.Replace(valid, "test-bucket", "wrong", 1),
		strings.Replace(valid, "img.", "other.", 1),
		strings.Replace(valid, "Enabled", "Disabled", 1),
		strings.Replace(valid, "CAS", "Upload", 1),
		strings.Replace(valid, "hangzhou", "other", 1),
		strings.Replace(valid, "800-", "", 1),
		strings.Replace(valid, "<Certificate>", "<IsWildCard>true</IsWildCard><Certificate>", 1),
		wrap(fmt.Sprintf(cname, "<Certificate/>")),
		wrap(fmt.Sprintf(cname, strings.Replace(cert, "Enabled", "Disabled", 1))),
	} {
		body = bad
		if _, err := read(); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	body = wrap(fmt.Sprintf(cname, ""))
	first, err := read()
	if err != nil || first.Kind != "none" || !first.Ready() || first.Same(old) {
		t.Fatal("missing initial binding")
	}
	set := func(b Binding) (string, error) { return c.Set(t.Context(), keys, target, b, "901") }
	for _, b := range []Binding{old, first} {
		if ref, err := set(b); err != nil || ref != "ref" {
			t.Fatalf("write: %v %v", ref, err)
		}
	}
	if len(writes) != 2 {
		t.Fatal(writes)
	}
	for i, xml := range writes {
		want := "<PreviousCertId>800-cn-hangzhou</PreviousCertId><Force>false</Force>"
		if i == 1 {
			want = "<Force>true</Force>"
		}
		if xml != "<BucketCnameConfiguration><Cname><Domain>img.example.org</Domain><CertificateConfiguration><CertId>901-cn-hangzhou</CertId>"+want+"</CertificateConfiguration></Cname></BucketCnameConfiguration>" {
			t.Fatalf("unexpected payload %s", xml)
		}
	}
	if _, err := set(Binding{}); err == nil {
		t.Fatal("missing baseline")
	}
	for _, status := range []int{307, 503} {
		code = status
		if _, err := set(old); err == nil {
			t.Fatalf("accepted %d", code)
		}
	}
	if len(writes) != 4 {
		t.Fatal("retried a write")
	}
}

func TestOSSLocation(t *testing.T) {
	for _, loc := range [][2]string{{"cn-hangzhou", "ab"}, {"cn-hangzhou", "TEST"}, {"cn-beijing", "-bad"}, {"oss-cn-shanghai", "bucket"}, {"cn-beijing.example.org", "bucket"}, {"cn-shanghai", "bucket.example.org"}, {"cn-shanghai", "a/a"}, {"", "name"}} {
		if (Target{Product: "oss", Region: loc[0], Bucket: loc[1]}).ValidLocation() {
			t.Fatal(loc)
		}
	}
}

func TestOSSOwnerName(t *testing.T) {
	target := Target{Product: "oss", Bucket: "test-bucket", Account: "1234", Region: "cn-shanghai", Host: "img.example.org"}
	keys := aliyunrpc.Credentials{AccessKeyID: "test", AccessKeySecret: "test"}
	const info = `<BucketInfo><Bucket><Name>test-bucket</Name><Location>oss-cn-shanghai</Location><Owner><ID>1234</ID><DisplayName>owner</DisplayName></Owner></Bucket></BucketInfo>`
	metadata := info
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		body := `<ListCnameResult><Bucket>test-bucket</Bucket><Owner>owner</Owner><Cname><Domain>img.example.org</Domain><Status>Enabled</Status></Cname></ListCnameResult>`
		if r.Method != "GET" {
			t.Fatal("unexpected write")
		}
		if r.URL.Query().Has("bucketInfo") {
			body = metadata
		} else if !r.URL.Query().Has("cname") {
			t.Fatal("unexpected request")
		}
		return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	c := New(&http.Client{Transport: tr})
	if _, err := c.Read(t.Context(), keys, target); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", strings.Replace(info, "1234", "4321", 1), strings.Replace(info, "owner", "other", 1), strings.Replace(info, "shanghai", "hangzhou", 1), strings.Replace(info, "test-bucket", "other", 1)} {
		metadata = bad
		if _, err := c.Read(t.Context(), keys, target); err == nil {
			t.Fatal("wrong owner or bucket")
		}
	}
}
