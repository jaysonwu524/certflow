package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/edge"
)

type EdgeChoice struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

type EdgeVersion struct {
	ID      string    `json:"id"`
	Asset   string    `json:"asset"`
	Updated time.Time `json:"updated"`
}

type EdgePlan struct {
	Checked           *time.Time    `json:"checked"`
	Stale             bool          `json:"stale"`
	Current           bool          `json:"current"`
	History           []EdgeVersion `json:"history"`
	ID                string        `json:"id"`
	Owner             string        `json:"-"`
	Certificate       string        `json:"certificate"`
	Name              string        `json:"name"`
	Version           string        `json:"version"`
	Fingerprint       string        `json:"fingerprint"`
	Until             time.Time     `json:"until"`
	Credential        string        `json:"credential"`
	CredentialVersion string        `json:"-"`
	Account           string        `json:"account"`
	Product           string        `json:"product"`
	Host              string        `json:"host"`
	Region            string        `json:"region,omitempty"`
	Bucket            string        `json:"bucket,omitempty"`
	Follow            bool          `json:"follow"`
	Baseline          edge.Binding  `json:"baseline"`
	Observed          *edge.Binding `json:"observed"`
	Desired           string        `json:"desired"`
	Request           string        `json:"request"`
	Sample            *Layer        `json:"sample"`
	State             string        `json:"state"`
	Reason            string        `json:"reason"`
	Expires           time.Time     `json:"expires"`
	Updated           time.Time     `json:"updated"`
	Busy              bool          `json:"busy"`
	Token             string        `json:"-"`
}

func (p EdgePlan) Target() edge.Target {
	return edge.Target{Product: p.Product, Host: p.Host, Region: p.Region, Bucket: p.Bucket, Account: p.Account}
}

type EdgeMaterial struct {
	Version, Fingerprint, Remote string
	Leaf, Key, Chain             []byte
	Domains                      []string
}

const edgeColumns = `SELECT p.checked_at,coalesce(p.checked_at<=now()-interval '12 hours',false),
 p.version_id IS NOT DISTINCT FROM c.current_certificate_version_id,
 coalesce((SELECT jsonb_agg(h ORDER BY h.updated DESC) FROM (
 SELECT version_id AS id,desired AS asset,updated_at AS updated FROM edge_versions
 WHERE plan_id=p.id ORDER BY edge_versions.id DESC LIMIT 10) h),'[]'),
 p.id,p.owner_id,p.certificate_id,c.name,p.version_id,v.sha256_fingerprint,v.not_after,
 p.credential_id,p.credential_version,p.account,p.product,p.hostname,p.region,p.bucket,p.follow,p.baseline,p.observed,
 p.desired,p.provider_request,p.sample,p.state,p.reason,p.expires_at,p.updated_at,
 coalesce(p.lease_until>now(),false),coalesce(p.token::text,'')
 `
const edgeJoins = ` p JOIN certificates c ON c.id=p.certificate_id JOIN certificate_versions v ON v.id=p.version_id `
const edgeSelect = edgeColumns + ` FROM edge_plans` + edgeJoins

func (s *Store) EdgePlans(ctx context.Context) ([]EdgePlan, []EdgeChoice, error) {
	rows, err := s.pool.Query(ctx, edgeSelect+`WHERE p.owner_id=$1 AND p.state<>'preview'
 ORDER BY (p.state='cancelled'),p.updated_at DESC`, actorID(ctx))
	if err != nil {
		return nil, nil, err
	}
	plans, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EdgePlan])
	if err != nil {
		return nil, nil, err
	}
	choices, err := s.IssuedChoices(ctx)
	return plans, choices, err
}

func (s *Store) IssuedChoices(ctx context.Context) ([]EdgeChoice, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id,c.name,ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=c.id ORDER BY position)
 FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 WHERE c.owner_user_id=$1 AND c.deleted_at IS NULL AND c.status IN ('issued','expiring','renewing')
 AND v.revoked_at IS NULL AND now() BETWEEN v.not_before AND v.not_after ORDER BY c.name`, actorID(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EdgeChoice])
}

func (s *Store) EdgeMaterial(ctx context.Context, p EdgePlan) (EdgeMaterial, error) {
	var m EdgeMaterial
	err := s.pool.QueryRow(ctx, `SELECT v.id,v.sha256_fingerprint,coalesce(a.remote_certificate_id,''),
 v.certificate_ciphertext,v.private_key_ciphertext,v.chain_ciphertext,
 ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=c.id)
 FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id AND v.certificate_id=c.id
 JOIN users u ON u.id=c.owner_user_id AND u.status='active' AND u.deleted_at IS NULL
 JOIN cloud_credentials cc ON cc.id=$3 AND cc.owner_user_id=u.id AND cc.deleted_at IS NULL AND cc.status='active'
 LEFT JOIN certificate_cloud_assets a ON a.certificate_version_id=v.id AND a.cloud_credential_id=cc.id
 WHERE c.id=$1 AND c.owner_user_id=$2 AND c.deleted_at IS NULL AND c.status IN ('issued','expiring','renewing')
 AND cc.current_version_id=$4 AND v.revoked_at IS NULL AND now() BETWEEN v.not_before AND v.not_after`,
		p.Certificate, p.Owner, p.Credential, p.CredentialVersion).Scan(&m.Version, &m.Fingerprint, &m.Remote, &m.Leaf, &m.Key, &m.Chain, &m.Domains)
	return m, err
}

func (s *Store) PreviewEdge(ctx context.Context, p EdgePlan) (EdgePlan, error) {
	err := s.pool.QueryRow(ctx, `INSERT INTO edge_plans(owner_id,certificate_id,version_id,credential_id,credential_version,account,product,hostname,follow,baseline,region,bucket)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 WHERE NOT EXISTS(
 SELECT FROM edge_plans WHERE account=$6 AND product=$7 AND hostname=$8 AND state NOT IN ('preview','cancelled'))
 RETURNING id`, actorID(ctx), p.Certificate, p.Version, p.Credential, p.CredentialVersion, p.Account, p.Product, p.Host, p.Follow, p.Baseline, p.Region, p.Bucket).Scan(&p.ID)
	if err != nil {
		return EdgePlan{}, err
	}
	return s.EdgePlan(ctx, p.ID)
}

func (s *Store) EdgePlan(ctx context.Context, id string) (EdgePlan, error) {
	rows, err := s.pool.Query(ctx, edgeSelect+`WHERE p.id=$1 AND p.owner_id=$2 AND (p.state<>'preview' OR p.expires_at>now())`, id, actorID(ctx))
	if err != nil {
		return EdgePlan{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[EdgePlan])
}

// Reservation conflicts across owners or credentials are resolved by the
// unique index. A repeated confirmation never requeues an existing plan.
func (s *Store) ChangeEdge(ctx context.Context, id, action string) error {
	var sql string
	switch action {
	case "confirm":
		sql = `UPDATE edge_plans p SET state='queued',next_at=now(),updated_at=now()
 WHERE p.state='preview' AND p.expires_at>now() AND ` + edgeValid
	case "cancel":
		sql = `UPDATE edge_plans p SET state='cancelled',token=NULL,updated_at=now()
 WHERE state NOT IN ('preview','cancelled') AND (lease_until IS NULL OR lease_until<=now())`
	case "check":
		sql = `UPDATE edge_plans p SET state='checking',sample=NULL,checked_at=NULL,deadline=now()+interval '15 minutes',next_at=now(),updated_at=now()
 WHERE state='active' AND ` + edgeValid
	default:
		return ErrRecheck
	}
	tag, err := s.pool.Exec(ctx, sql+" AND p.id=$1 AND p.owner_id=$2", id, actorID(ctx))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRecheck
	}
	return nil
}

const edgeValid = `EXISTS (SELECT FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 JOIN cloud_credentials cc ON cc.id=p.credential_id AND cc.owner_user_id=c.owner_user_id
 JOIN users u ON u.id=c.owner_user_id AND u.status='active' AND u.deleted_at IS NULL
 WHERE c.id=p.certificate_id AND c.owner_user_id=p.owner_id AND c.deleted_at IS NULL AND c.status IN ('issued','expiring','renewing')
 AND cc.current_version_id=p.credential_version AND cc.status='active' AND cc.deleted_at IS NULL
 AND v.id=p.version_id AND v.revoked_at IS NULL AND now() BETWEEN v.not_before AND v.not_after)`

// Archive the last accepted binding and queue a newer version atomically.
// A rollback is not an implicit authorization to downgrade an edge domain.
func (s *Store) ScheduleEdges(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM edge_plans WHERE state='preview' AND expires_at<=now()`); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `WITH changed AS (
 SELECT p.*,v.id AS next_version,v.created_at>old.created_at AS newer
 FROM edge_plans p JOIN certificates c ON c.id=p.certificate_id
 JOIN certificate_versions old ON old.id=p.version_id
 JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 WHERE p.state='active' AND p.follow AND v.id<>old.id
 FOR UPDATE OF p SKIP LOCKED
 ), archived AS (
 INSERT INTO edge_versions(plan_id,version_id,baseline,desired,provider_request,observed,sample,updated_at)
 SELECT id,version_id,baseline,desired,provider_request,observed,sample,updated_at FROM changed)
 UPDATE edge_plans p SET state=CASE WHEN x.newer THEN 'queued' ELSE 'review' END,
 reason=CASE WHEN x.newer THEN '' ELSE 'rollback' END,version_id=CASE WHEN x.newer THEN x.next_version ELSE x.version_id END,
 baseline=CASE WHEN x.newer THEN x.observed ELSE x.baseline END,desired='',observed=NULL,sample=NULL,checked_at=NULL,
 provider_request='',deadline=NULL,next_at=now(),updated_at=now()
 FROM changed x WHERE p.id=x.id`)
	return err
}

func (s *Store) ClaimEdge(ctx context.Context) (EdgePlan, error) {
	rows, err := s.pool.Query(ctx, `WITH next AS (
 SELECT id FROM edge_plans WHERE state IN ('queued','checking') AND next_at<=now()
 AND (lease_until IS NULL OR lease_until<=now()) ORDER BY next_at,id LIMIT 1 FOR UPDATE SKIP LOCKED
 ), claimed AS (
 UPDATE edge_plans SET token=gen_random_uuid(),lease_until=now()+interval '2 minutes'
 WHERE id IN (SELECT id FROM next) RETURNING *)
 `+edgeColumns+" FROM claimed"+edgeJoins)
	if err != nil {
		return EdgePlan{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[EdgePlan])
}

// Persist intent before the binding update. An expired worker can only be
// replaced by a reader, even if the provider lost the HTTP response.
func (s *Store) BeginEdgeSwitch(ctx context.Context, p EdgePlan, asset string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE edge_plans p SET state='checking',desired=$3,deadline=now()+interval '15 minutes',updated_at=now()
 WHERE id=$1 AND token=$2 AND lease_until>now() AND state='queued' AND `+edgeValid, p.ID, p.Token, asset)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRecheck
	}
	return nil
}

func (s *Store) FinishEdge(ctx context.Context, p EdgePlan) error {
	_, err := s.pool.Exec(ctx, `UPDATE edge_plans SET token=NULL,lease_until=NULL,
 state=CASE WHEN $3='checking' AND deadline<=now() THEN 'review' ELSE $3 END,
 reason=CASE WHEN $3='checking' AND deadline<=now() THEN 'timeout' ELSE $4 END,
 observed=$5,sample=$6,provider_request=$7,
 checked_at=CASE WHEN $3='active' THEN now() END,updated_at=now(),next_at=now()+interval '30 seconds'
 WHERE id=$1 AND token=$2 AND lease_until>now()`, p.ID, p.Token, p.State, p.Reason, p.Observed, p.Sample, p.Request)
	return err
}
