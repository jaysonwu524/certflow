package store

import (
	"context"
	_ "embed"
	"time"
)

type WorkspaceQuery struct {
	Search, Filter, Selected string
	Page                     int
}

type WorkspaceSite struct {
	Check          *CheckSummary `json:"check"`
	Paused         bool          `json:"paused"`
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Hostname       string        `json:"hostname"`
	Region         string        `json:"region"`
	Listener       string        `json:"listener"`
	Advanced       bool          `json:"advanced"`
	Direct         bool          `json:"direct"`
	AutoDeploy     bool          `json:"autoDeploy"`
	SyncStatus     string        `json:"syncStatus"`
	Verification   string        `json:"verification"`
	ErrorCode      string        `json:"errorCode"`
	LastError      string        `json:"lastError"`
	DeployedAt     *time.Time    `json:"deployedAt"`
	InstalledUntil *time.Time    `json:"installedUntil"`
	CheckedAt      *time.Time    `json:"checkedAt"`
}

type WorkspaceCertificate struct {
	IncidentID      string          `json:"incidentId"`
	CanManage       bool            `json:"canManage"`
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Domains         []string        `json:"domains"`
	Status          string          `json:"status"`
	KeyAlgorithm    string          `json:"keyAlgorithm"`
	ValidationMode  string          `json:"validationMode"`
	ErrorCode       string          `json:"errorCode"`
	LastError       string          `json:"lastError"`
	NotBefore       *time.Time      `json:"notBefore"`
	NotAfter        *time.Time      `json:"notAfter"`
	RenewBeforeDays int             `json:"renewBeforeDays"`
	NextCheck       *time.Time      `json:"nextCheck"`
	AdvancedRenewal bool            `json:"advancedRenewal"`
	WaitingDNS      bool            `json:"waitingDNS"`
	Attention       bool            `json:"attention"`
	Expiring        bool            `json:"expiring"`
	Sites           []WorkspaceSite `json:"sites"`
}

type WorkspaceSnapshot struct {
	AsOf     time.Time `json:"asOf"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
	Counts   struct {
		All       int `json:"all"`
		Expiring  int `json:"expiring"`
		Attention int `json:"attention"`
	} `json:"counts"`
	Data []WorkspaceCertificate `json:"data"`
}

//go:embed workspace.sql
var workspaceSQL string

// Workspace reads counts, selection and site evidence from the same database snapshot.
func (s *Store) Workspace(ctx context.Context, q WorkspaceQuery) (WorkspaceSnapshot, error) {
	out := WorkspaceSnapshot{PageSize: 20}
	err := s.pool.QueryRow(ctx, workspaceSQL, ownerID(ctx), q.Search, q.Filter, q.Selected, max(1, q.Page), out.PageSize, actorID(ctx)).Scan(
		&out.AsOf, &out.Counts.All, &out.Counts.Attention, &out.Counts.Expiring, &out.Page, &out.Data)
	return out, err
}

type CheckSummary struct {
	Mode    string      `json:"mode"`
	Pending bool        `json:"pending"`
	Expired bool        `json:"expired"`
	Checked *time.Time  `json:"checked"`
	Next    *time.Time  `json:"next"`
	Report  *SiteReport `json:"report"`
}
