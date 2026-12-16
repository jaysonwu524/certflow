package store

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/regenbio/certflow/apps/control-plane/internal/onepanel"
)

type PanelScope struct {
	HTTPS  *onepanel.HTTPSSettings `json:"https,omitempty"`
	Shared []onepanel.Site         `json:"shared"`
	Site   onepanel.Site           `json:"site"`
	Source *onepanel.Certificate   `json:"source"`
	Target *PanelTarget            `json:"target"`
}

// The unit of authorization is one website. Other consumers of a shared
// certificate are disclosed and must stay on the original certificate.
func ScopeForSite(snap onepanel.Snapshot, siteID int64) PanelScope {
	var scope PanelScope
	for _, site := range snap.Sites {
		if site.ID == siteID {
			scope.Site = site
			break
		}
	}
	for i := range snap.Certificates {
		if slices.ContainsFunc(snap.Certificates[i].Websites, func(b onepanel.Binding) bool { return b.ID == siteID }) {
			scope.Source = &snap.Certificates[i]
			ids := make(map[int64]bool)
			for _, ref := range scope.Source.Websites {
				ids[ref.ID] = true
			}
			for _, other := range snap.Sites {
				if other.ID != siteID && ids[other.ID] {
					scope.Shared = append(scope.Shared, other)
				}
			}
			slices.SortFunc(scope.Shared, func(a, b onepanel.Site) int { return cmp.Compare(a.ID, b.ID) })
			break
		}
	}
	return scope
}

type PanelTarget struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Until       time.Time `json:"until"`
	Renew       bool      `json:"renew"`
}

type PanelPlan struct {
	Writable    bool           `json:"writable" db:"-"`
	Following   bool           `json:"following"`
	Delivery    *PanelDelivery `json:"delivery"`
	ID          string         `json:"id"`
	Panel       string         `json:"panel"`
	Origin      string         `json:"origin"`
	KeyVersion  int64          `json:"-"`
	SiteID      int64          `json:"siteId"`
	Mode        string         `json:"mode"`
	Certificate string         `json:"certificate"`
	Version     string         `json:"version"`
	Scope       PanelScope     `json:"scope"`
	State       string         `json:"state"`
	Reason      string         `json:"reason"`
	Revision    int64          `json:"revision"`
	Expires     time.Time      `json:"expires"`
	Updated     time.Time      `json:"updated"`
	Verified    *time.Time     `json:"verified"`
	Stale       bool           `json:"stale"`
}

const panelRenew = `(c.validation_mode='auto' AND EXISTS(SELECT FROM automation_tasks a
 WHERE a.certificate_id=c.id AND a.owner_user_id=c.owner_user_id AND a.action_type='renew_certificate'
 AND a.enabled AND a.deleted_at IS NULL))`

const validPanelCertificate = `c.deleted_at IS NULL AND c.status IN ('issued','expiring')
 AND v.id=c.current_certificate_version_id AND v.certificate_id=c.id AND v.revoked_at IS NULL
 AND now() BETWEEN v.not_before AND v.not_after
 AND NOT EXISTS(SELECT FROM jobs j WHERE j.payload->>'certificate_id'=c.id::text
 AND j.kind IN ('issue','renew') AND j.status IN ('queued','running','waiting_user'))`

const panelSelect = `SELECT p.following,p.delivery,p.id,p.panel_id,p.origin,p.key_version,p.site_id,p.mode,
 coalesce(p.certificate_id::text,''),coalesce(p.version_id::text,''),p.scope,p.state,p.reason,
 p.revision,p.expires_at,p.updated_at,p.verified_at,
 (p.key_version<>b.key_version OR b.failed_step<>'' OR
 (p.mode<>'observe' AND NOT EXISTS(SELECT FROM certificates c JOIN certificate_versions v ON v.id=p.version_id
 WHERE c.id=p.certificate_id AND c.owner_user_id=b.owner_id AND ` + validPanelCertificate + `
 AND (p.scope->'target'->>'renew')::boolean = ` + panelRenew + `)))
 FROM panel_plans p JOIN panel_connections b ON b.id=p.panel_id WHERE b.owner_id=$1 `

func (s *Store) PanelPlans(ctx context.Context) ([]PanelPlan, error) {
	rows, err := s.pool.Query(ctx, panelSelect+` AND p.state<>'preview' ORDER BY p.updated_at DESC`, actorID(ctx))
	if err != nil {
		return nil, err
	}
	plans, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PanelPlan])
	if err != nil || len(plans) == 0 {
		return plans, err
	}
	// A newer inventory can invalidate the last check even if the user
	// hasn't run another check from the workspace yet.
	panels, err := s.Panels(ctx)
	if err != nil {
		return nil, err
	}
	for _, panel := range panels {
		for i := range plans {
			p := &plans[i]
			if p.Panel != panel.ID || p.State == "stopped" || !panel.Checked.After(p.Updated) {
				continue
			}
			scope := ScopeForSite(panel.Snapshot, p.SiteID)
			scope.HTTPS = p.Scope.HTTPS
			scope.Target = p.Scope.Target
			if !reflect.DeepEqual(scope, p.Scope) {
				p.Stale = true
			}
		}
	}
	return plans, nil
}

func (s *Store) PanelPlan(ctx context.Context, id string) (PanelPlan, error) {
	rows, err := s.pool.Query(ctx, panelSelect+` AND p.id=$2 AND (p.state<>'preview' OR p.expires_at>now())`, actorID(ctx), id)
	if err != nil {
		return PanelPlan{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[PanelPlan])
}

func (s *Store) PlanConnection(ctx context.Context, id string) (origin string, generation int64, key []byte, err error) {
	err = s.pool.QueryRow(ctx, `SELECT origin,key_version,key_ciphertext FROM panel_connections WHERE owner_id=$1 AND id=$2`, actorID(ctx), id).Scan(&origin, &generation, &key)
	return
}

func (s *Store) PanelLeaf(ctx context.Context, id string) (PanelTarget, EdgeMaterial, error) {
	var t PanelTarget
	var m EdgeMaterial
	err := s.pool.QueryRow(ctx, `SELECT c.name,v.sha256_fingerprint,v.not_after,`+panelRenew+`,v.id,v.certificate_ciphertext,
 ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=c.id)
 FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 WHERE c.id=$1 AND c.owner_user_id=$2 AND `+validPanelCertificate, id, actorID(ctx)).Scan(&t.Name, &t.Fingerprint, &t.Until, &t.Renew, &m.Version, &m.Leaf, &m.Domains)
	t.Until = t.Until.UTC()
	return t, m, err
}

func (s *Store) PreviewPanel(ctx context.Context, p PanelPlan) (PanelPlan, error) {
	if _, err := s.pool.Exec(ctx, `DELETE FROM panel_plans WHERE state='preview' AND expires_at<=now()`); err != nil {
		return p, err
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO panel_plans(panel_id,origin,key_version,site_id,mode,certificate_id,version_id,scope)
 SELECT b.id,b.origin,b.key_version,$4,$5,NULLIF($6,'')::uuid,NULLIF($7,'')::uuid,$8
 FROM panel_connections b WHERE b.owner_id=$1 AND b.id=$2 AND b.key_version=$3
 AND NOT EXISTS(SELECT FROM panel_plans WHERE site_id=$4 AND state NOT IN ('preview','stopped')
 AND (panel_id=b.id OR (origin=b.origin AND mode<>'observe' AND $5<>'observe')))
 RETURNING id`, actorID(ctx), p.Panel, p.KeyVersion, p.SiteID, p.Mode, p.Certificate, p.Version, p.Scope).Scan(&p.ID)
	if err != nil {
		return p, err
	}
	return s.PanelPlan(ctx, p.ID)
}

// Lock local resources only after the external reads. The plan revision
// prevents slow reads from undoing a later pause or stop.
func (s *Store) TransitionPanel(ctx context.Context, p PanelPlan, state, reason string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		checked := state != "stopped" && state != "paused" && state != "review"
		var generation int64
		if err := tx.QueryRow(ctx, `SELECT key_version FROM panel_connections WHERE owner_id=$1 AND id=$2 FOR UPDATE`, actorID(ctx), p.Panel).Scan(&generation); err != nil {
			return err
		}
		if checked && generation != p.KeyVersion {
			return ErrRecheck
		}
		if checked && p.Mode != "observe" {
			var valid bool
			err := tx.QueryRow(ctx, `SELECT `+validPanelCertificate+` AND $4::boolean = `+panelRenew+`
 FROM certificates c JOIN certificate_versions v ON v.id=$3 WHERE c.id=$1 AND c.owner_user_id=$2
 FOR SHARE OF c,v`, p.Certificate, actorID(ctx), p.Version, p.Scope.Target.Renew).Scan(&valid)
			if err != nil {
				return err
			}
			if !valid {
				return ErrRecheck
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE panel_plans SET state=$4,reason=$5,revision=revision+1,updated_at=now(),
 following=following AND $4='acknowledged',delivery=$7,
 verified_at=CASE WHEN $4 IN ('verified','acknowledged') THEN now() END
 WHERE id=$1 AND panel_id=$2 AND revision=$3 AND state=$6 AND reason<>'sending'
 AND (state<>'preview' OR expires_at>now())
 AND ($4<>'acknowledged' OR state='acknowledged' OR verified_at>now()-interval '10 minutes')`, p.ID, p.Panel, p.Revision, state, reason, p.State, p.Delivery)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrRecheck
		}
		return nil
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrRecheck
	}
	return err
}
