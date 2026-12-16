package edge

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"
	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
var regionName = regexp.MustCompile(`^[a-z]{2}-[a-z0-9][a-z0-9-]{0,45}[a-z0-9]$`)

const casSuffix = "-cn-hangzhou"

func (c *Client) ossClient(keys aliyunrpc.Credentials, region string) *oss.Client {
	httpClient := &http.Client{Transport: c.transport, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cfg := (&oss.Config{}).WithRegion(region).
		WithEndpoint("https://oss-" + region + ".aliyuncs.com").
		WithSignatureVersion(oss.SignatureVersionV4).
		WithCredentialsProvider(credentials.NewStaticCredentialsProvider(keys.AccessKeyID, keys.AccessKeySecret)).
		WithHttpClient(httpClient).WithEnabledRedirect(false).WithRetryMaxAttempts(1)
	return oss.NewClient(cfg)
}

// Domains returns only unambiguous exact bindings, never wildcard CNAMEs.
// A missing Certificate on an enabled CNAME is eligible for first installation.
func (c *Client) Domains(ctx context.Context, keys aliyunrpc.Credentials, t Target) (map[string]Binding, error) {
	if t.Product != "oss" || !t.ValidLocation() || t.Account == "" {
		return nil, ErrBinding
	}
	client := c.ossClient(keys, t.Region)
	res, err := client.ListCname(ctx, &oss.ListCnameRequest{Bucket: &t.Bucket})
	if err != nil || oss.ToString(res.Bucket) != t.Bucket || !matchesOwner(ctx, client, t, oss.ToString(res.Owner)) {
		return nil, ErrBinding
	}
	domains := make(map[string]Binding)
	seen := make(map[string]bool)
	for _, item := range res.Cnames {
		host := strings.ToLower(oss.ToString(item.Domain))
		if host == "" || strings.Contains(host, "*") || oss.ToBool(item.IsWildCard) {
			continue
		}
		if seen[host] {
			delete(domains, host)
			continue
		}
		seen[host] = true
		if oss.ToString(item.Status) != "Enabled" {
			continue
		}
		b := Binding{Kind: "none", Status: "success", BoundAt: oss.ToString(item.LastModified)}
		if cert := item.Certificate; cert != nil {
			id, ok := strings.CutSuffix(oss.ToString(cert.CertId), casSuffix)
			if !ok || !numericID.MatchString(id) || oss.ToString(cert.Type) != "CAS" || oss.ToString(cert.Status) != "Enabled" {
				continue
			}
			b.Kind, b.ID, b.Expiry = "cas", id, oss.ToString(cert.ValidEndDate)
		}
		domains[host] = b
	}
	return domains, nil
}

// ListCname may report the owner's display name. Resolve it against
// the bucket metadata instead of trusting a name as an account ID.
func matchesOwner(ctx context.Context, client *oss.Client, t Target, owner string) bool {
	if owner == t.Account {
		return true
	}
	if owner == "" || numericID.MatchString(owner) {
		return false
	}
	info, err := client.GetBucketInfo(ctx, &oss.GetBucketInfoRequest{Bucket: &t.Bucket})
	if err != nil {
		return false
	}
	b := info.BucketInfo
	return oss.ToString(b.Name) == t.Bucket && oss.ToString(b.Location) == "oss-"+t.Region &&
		b.Owner != nil && oss.ToString(b.Owner.ID) == t.Account && oss.ToString(b.Owner.DisplayName) == owner
}

func (c *Client) putCname(ctx context.Context, keys aliyunrpc.Credentials, t Target, previous Binding, asset string) (string, error) {
	if !previous.Ready() || t.Account == "" {
		return "", ErrBinding
	}
	config := &oss.CertificateConfiguration{CertId: oss.Ptr(asset + casSuffix)}
	switch {
	case previous.Kind == "cas" && numericID.MatchString(previous.ID):
		config.PreviousCertId = oss.Ptr(previous.ID + casSuffix)
		config.Force = oss.Ptr(false)
	case previous.Kind == "none" && previous.ID == "":
		// OSS requires Force for a first install. The API requires explicit
		// acknowledgement of this race before a first install can be queued.
		config.Force = oss.Ptr(true)
	default:
		return "", ErrBinding
	}
	res, err := c.ossClient(keys, t.Region).PutCname(ctx, &oss.PutCnameRequest{
		Bucket: &t.Bucket, BucketCnameConfiguration: &oss.BucketCnameConfiguration{
			Cname: &oss.Cname{Domain: &t.Host, CertificateConfiguration: config},
		},
	})
	if err != nil {
		return "", err
	}
	return res.Headers.Get("x-oss-request-id"), nil
}
