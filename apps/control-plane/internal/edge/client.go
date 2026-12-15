// Package edge binds existing mainland CAS assets to individual Aliyun acceleration domains.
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

type Client struct{ rpc *aliyunrpc.Client }

func New(client *http.Client) *Client { return &Client{rpc: aliyunrpc.New(client)} }

type Binding struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Expiry string `json:"expiry"`
}

func (b Binding) Ready() bool             { return b.Status == "success" }
func (b Binding) Same(other Binding) bool { return b.ID == other.ID && b.Kind == other.Kind }

func (c *Client) Read(ctx context.Context, keys aliyunrpc.Credentials, service, host string) (Binding, error) {
	p, ok := products[service]
	if !ok {
		return Binding{}, ErrBinding
	}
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

func (c *Client) Set(ctx context.Context, keys aliyunrpc.Credentials, service, host, asset string) (string, error) {
	p, ok := products[service]
	if !ok || !numericID.MatchString(asset) {
		return "", ErrBinding
	}
	var result struct {
		RequestID string `json:"RequestId"`
	}
	err := c.rpc.Call(ctx, p.endpoint, p.version, p.write, keys, url.Values{
		"DomainName": {host}, "CertType": {"cas"}, "CertRegion": {"cn-hangzhou"}, "CertId": {asset}, "SSLProtocol": {"on"},
	}, &result)
	return result.RequestID, err
}
