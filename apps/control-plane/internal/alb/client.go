// Package alb provides the small, explicit Aliyun ALB surface CertFlow needs.
package alb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/regenbio/certflow/apps/control-plane/internal/aliyunrpc"
)

var ErrBindingChanged = errors.New("listener binding changed")

const apiVersion = "2020-06-16"

type Client struct{ rpc *aliyunrpc.Client }
type Credentials = aliyunrpc.Credentials

type Region struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type LoadBalancer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	DNSName string `json:"dnsName"`
}
type Listener struct {
	LoadBalancerID string `json:"loadBalancerId"`
	ID             string `json:"id"`
	Port           int    `json:"port"`
	Protocol       string `json:"protocol"`
	Description    string `json:"description"`
	Status         string `json:"status"`
}

func New() *Client { return &Client{rpc: aliyunrpc.New(nil)} }

func (c *Client) ListRegions(ctx context.Context, credentials Credentials) ([]Region, error) {
	var response struct {
		Regions []struct {
			RegionID  string `json:"RegionId"`
			LocalName string `json:"LocalName"`
		} `json:"Regions"`
	}
	if err := c.rpc.Call(ctx, endpoint("cn-hangzhou"), apiVersion, "DescribeRegions", credentials, nil, &response); err != nil {
		return nil, err
	}
	regions := make([]Region, 0, len(response.Regions))
	for _, region := range response.Regions {
		regions = append(regions, Region{ID: region.RegionID, Name: region.LocalName})
	}
	return regions, nil
}

func (c *Client) GetLoadBalancer(ctx context.Context, credentials Credentials, regionID, loadBalancerID string) (LoadBalancer, error) {
	var response struct {
		LoadBalancerID     string `json:"LoadBalancerId"`
		LoadBalancerName   string `json:"LoadBalancerName"`
		LoadBalancerStatus string `json:"LoadBalancerStatus"`
		DNSName            string `json:"DNSName"`
	}
	if err := c.rpc.Call(ctx, endpoint(regionID), apiVersion, "GetLoadBalancerAttribute", credentials, url.Values{"LoadBalancerId": {loadBalancerID}}, &response); err != nil {
		return LoadBalancer{}, err
	}
	return LoadBalancer{ID: response.LoadBalancerID, Name: response.LoadBalancerName, Status: response.LoadBalancerStatus, DNSName: response.DNSName}, nil
}

func (c *Client) ListLoadBalancers(ctx context.Context, credentials Credentials, regionID string) ([]LoadBalancer, error) {
	type page struct {
		NextToken     string `json:"NextToken"`
		TotalCount    int    `json:"TotalCount"`
		LoadBalancers []struct {
			ID     string `json:"LoadBalancerId"`
			Name   string `json:"LoadBalancerName"`
			Status string `json:"LoadBalancerStatus"`
			DNS    string `json:"DNSName"`
		} `json:"LoadBalancers"`
	}

	items := make([]LoadBalancer, 0)
	err := pages(func(params url.Values) (string, int, int, error) {
		var response page
		if err := c.rpc.Call(ctx, endpoint(regionID), apiVersion, "ListLoadBalancers", credentials, params, &response); err != nil {
			return "", 0, 0, err
		}
		for _, item := range response.LoadBalancers {
			items = append(items, LoadBalancer{ID: item.ID, Name: item.Name, Status: item.Status, DNSName: item.DNS})
		}
		return response.NextToken, len(response.LoadBalancers), response.TotalCount, nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (c *Client) ListListeners(ctx context.Context, credentials Credentials, regionID, loadBalancerID string) ([]Listener, error) {
	type page struct {
		NextToken  string `json:"NextToken"`
		TotalCount int    `json:"TotalCount"`
		Listeners  []struct {
			LoadBalancerID      string `json:"LoadBalancerId"`
			ListenerID          string `json:"ListenerId"`
			ListenerPort        int    `json:"ListenerPort"`
			ListenerProtocol    string `json:"ListenerProtocol"`
			ListenerDescription string `json:"ListenerDescription"`
			ListenerStatus      string `json:"ListenerStatus"`
		} `json:"Listeners"`
	}
	// ListListeners currently accepts no reliable flattened list parameter in
	// all ALB regions, so query the region and filter by the requested ALB ID.

	listeners := make([]Listener, 0)
	err := pages(func(params url.Values) (string, int, int, error) {
		var response page
		if err := c.rpc.Call(ctx, endpoint(regionID), apiVersion, "ListListeners", credentials, params, &response); err != nil {
			return "", 0, 0, err
		}
		for _, listener := range response.Listeners {
			if loadBalancerID != "" && listener.LoadBalancerID != loadBalancerID {
				continue
			}
			listeners = append(listeners, Listener{LoadBalancerID: listener.LoadBalancerID, ID: listener.ListenerID, Port: listener.ListenerPort, Protocol: listener.ListenerProtocol, Description: listener.ListenerDescription, Status: listener.ListenerStatus})
		}
		return response.NextToken, len(response.Listeners), response.TotalCount, nil
	})
	if err != nil {
		return nil, err
	}
	return listeners, nil
}

func (c *Client) ReplaceDefaultCertificate(ctx context.Context, credentials Credentials, regionID, listenerID, certificateID, expected string, record func(string) error) error {
	listener, err := c.ReadListener(ctx, credentials, regionID, listenerID)
	if err != nil {
		return err
	}
	if expected != "" {
		current := listener.DefaultID()
		if current == certificateID && current != "" {
			return record(current)
		}
		if current != expected || listener.Protocol != "HTTPS" || listener.Port != 443 || (!strings.EqualFold(listener.Status, "running") && !strings.EqualFold(listener.Status, "active")) {
			if err := record(current); err != nil {
				return err
			}
			return ErrBindingChanged
		}
	}
	if listener.Protocol != "HTTPS" && listener.Protocol != "QUIC" {
		return fmt.Errorf("listener does not support certificates")
	}
	params := url.Values{"ListenerId": {listenerID}}
	defaultFound := false
	for index, existing := range listener.Certificates {
		position := fmt.Sprintf("Certificates.%d.", index+1)
		params.Set(position+"CertificateId", existing.ID)
		isDefault := existing.Default
		if existing.Default {
			if existing.ID == certificateID {
				return nil
			}
			params.Set(position+"CertificateId", certificateID)
			defaultFound = true
			isDefault = true
		}
		params.Set(position+"IsDefault", fmt.Sprintf("%t", isDefault))
	}
	if !defaultFound {
		params.Set("Certificates.1.CertificateId", certificateID)
		params.Set("Certificates.1.IsDefault", "true")
	}
	err = c.rpc.Call(ctx, endpoint(regionID), apiVersion, "UpdateListenerAttribute", credentials, params, nil)
	if expected == "" {
		return err
	}
	// Even if the provider response was lost, read back before deciding to retry.
	live, readErr := c.ReadListener(ctx, credentials, regionID, listenerID)
	if readErr != nil {
		return readErr
	}
	current := live.DefaultID()
	if err != nil && current == expected {
		return err
	}
	if saveErr := record(current); saveErr != nil {
		return saveErr
	}
	if current != certificateID {
		return ErrBindingChanged
	}
	return nil
}

// DefaultID returns an empty ID when the default is missing or ambiguous.
func (l ListenerEvidence) DefaultID() string {
	current := ""
	for _, cert := range l.Certificates {
		if !cert.Default {
			continue
		}
		if current != "" || strings.TrimSpace(cert.ID) == "" {
			return ""
		}
		current = cert.ID
	}
	return current
}

func endpoint(regionID string) string {
	return "https://alb." + strings.TrimSpace(regionID) + ".aliyuncs.com/"
}

// ReadListener returns only observed attributes. The check worker does not
// need the permission to change the binding.
type ListenerEvidence struct {
	Status         string `json:"ListenerStatus"`
	LoadBalancerID string `json:"LoadBalancerId"`
	Protocol       string `json:"ListenerProtocol"`
	Port           int    `json:"ListenerPort"`
	Certificates   []struct {
		ID      string `json:"CertificateId"`
		Default bool   `json:"IsDefault"`
	} `json:"Certificates"`
}

func (c *Client) ReadListener(ctx context.Context, credentials Credentials, region, listener string) (ListenerEvidence, error) {
	var result ListenerEvidence
	err := c.rpc.Call(ctx, endpoint(region), apiVersion, "GetListenerAttribute", credentials, url.Values{"ListenerId": {listener}}, &result)
	return result, err
}

// ALB uses opaque NextToken cursors. Never treat a truncated response as
// a complete inventory or keep paging on a repeated token.
func pages(read func(url.Values) (string, int, int, error)) error {
	seen := map[string]bool{}
	params := url.Values{"MaxResults": {"100"}}
	count, expected := 0, 0
	for {
		next, n, total, err := read(params)
		if err != nil {
			return err
		}
		if total > 0 {
			if expected != 0 && total != expected {
				return fmt.Errorf("ALB inventory changed during scan")
			}
			expected = total
		}
		count += n
		if next == "" {
			if expected > 0 && expected != count {
				return fmt.Errorf("incomplete ALB inventory")
			}
			return nil
		}
		if seen[next] {
			return fmt.Errorf("repeated ALB cursor")
		}
		seen[next] = true
		params.Set("NextToken", next)
	}
}
