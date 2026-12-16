// Package edge binds existing mainland CAS assets to Aliyun acceleration and OSS domains.
package edge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

type product struct{ endpoint, version, read, write string }

var products = map[string]product{
	"cdn":  {"https://cdn.aliyuncs.com/", "2018-05-10", "DescribeDomainCertificateInfo", "SetCdnDomainSSLCertificate"},
	"dcdn": {"https://dcdn.aliyuncs.com/", "2018-01-15", "DescribeDcdnDomainCertificateInfo", "SetDcdnDomainSSLCertificate"},
}
var numericID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
var ErrBinding = errors.New("unsupported edge binding")

type Target struct {
	Product, Host, Region, Bucket, Account string
}

func (t Target) ValidLocation() bool {
	if t.Product == "oss" {
		return bucketName.MatchString(t.Bucket) && regionName.MatchString(t.Region)
	}
	_, ok := products[t.Product]
	return ok && t.Region == "" && t.Bucket == ""
}

type Client struct {
	rpc       *aliyunrpc.Client
	transport http.RoundTripper
}

func New(client *http.Client) *Client {
	c := &Client{rpc: aliyunrpc.New(client)}
	if client != nil {
		c.transport = client.Transport
	}
	return c
}

type Binding struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Expiry  string `json:"expiry"`
	BoundAt string `json:"boundAt,omitempty"`
}

func (b Binding) Ready() bool { return b.Status == "success" }
func (b Binding) Same(other Binding) bool {
	return b.ID == other.ID && b.Kind == other.Kind && b.BoundAt == other.BoundAt
}

func (c *Client) Read(ctx context.Context, keys aliyunrpc.Credentials, t Target) (Binding, error) {
	if !t.ValidLocation() || t.Host == "" {
		return Binding{}, ErrBinding
	}
	if t.Product == "oss" {
		domains, err := c.Domains(ctx, keys, t)
		if err != nil {
			return Binding{}, err
		}
		binding, ok := domains[t.Host]
		if !ok {
			return Binding{}, ErrBinding
		}
		return binding, nil
	}
	service, host := t.Product, t.Host
	p := products[service]
	var response struct {
		CertInfos struct {
			CertInfo []struct {
				DomainName, CertType, CertRegion, ServerCertificateStatus, SSLProtocol, Status, CertExpireTime string
				CertID                                                                                         json.Number `json:"CertId"`
			}
		}
	}
	if err := c.rpc.Call(ctx, p.endpoint, p.version, p.read, keys, url.Values{"DomainName": {host}}, &response); err != nil {
		return Binding{}, err
	}
	if len(response.CertInfos.CertInfo) != 1 {
		return Binding{}, ErrBinding
	}
	item := response.CertInfos.CertInfo[0]
	protocol := item.ServerCertificateStatus
	if service == "dcdn" {
		protocol = item.SSLProtocol
	}
	if !strings.EqualFold(host, item.DomainName) || protocol != "on" || !numericID.MatchString(item.CertID.String()) ||
		(item.CertRegion != "" && item.CertRegion != "cn-hangzhou") || (item.CertType != "cas" && item.CertType != "upload" && item.CertType != "free") {
		return Binding{}, ErrBinding
	}
	return Binding{ID: item.CertID.String(), Kind: item.CertType, Status: item.Status, Expiry: item.CertExpireTime}, nil
}

func (c *Client) Set(ctx context.Context, keys aliyunrpc.Credentials, t Target, previous Binding, asset string) (string, error) {
	if !t.ValidLocation() || t.Host == "" || !numericID.MatchString(asset) {
		return "", ErrBinding
	}
	if t.Product == "oss" {
		return c.putCname(ctx, keys, t, previous, asset)
	}
	service, host := t.Product, t.Host
	p := products[service]
	var result struct {
		RequestID string `json:"RequestId"`
	}
	err := c.rpc.Call(ctx, p.endpoint, p.version, p.write, keys, url.Values{
		"DomainName": {host}, "CertType": {"cas"}, "CertRegion": {"cn-hangzhou"}, "CertId": {asset}, "SSLProtocol": {"on"},
	}, &result)
	return result.RequestID, err
}
