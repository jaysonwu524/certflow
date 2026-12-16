package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type PanelSample struct {
	Host   string `json:"host"`
	Origin Layer  `json:"origin"`
	Public Layer  `json:"public"`
}

type PanelDelivery struct {
	Attempt    int64         `json:"attempt"`
	Action     string        `json:"action"`
	Before     PanelScope    `json:"before"`
	Result     string        `json:"result"`
	Accepted   bool          `json:"accepted"`
	ObservedID int64         `json:"observedId"`
	Samples    []PanelSample `json:"samples"`
	Checked    *time.Time    `json:"checked"`
}

// Only the owner of the pinned, current certificate may deliver its key.
func (s *Store) PanelMaterial(ctx context.Context, p PanelPlan) (EdgeMaterial, error) {
	var m EdgeMaterial
	err := s.pool.QueryRow(ctx, `SELECT v.id,v.certificate_ciphertext,v.private_key_ciphertext,v.chain_ciphertext
 FROM certificates c JOIN certificate_versions v ON v.id=$3
 WHERE c.id=$1 AND c.owner_user_id=$2 AND `+validPanelCertificate, p.Certificate, actorID(ctx), p.Version).Scan(&m.Version, &m.Leaf, &m.Key, &m.Chain)
	return m, err
}

const panelWriteGuard = ` FROM panel_connections b JOIN users u ON u.id=b.owner_id
 JOIN certificates c ON c.owner_user_id=b.owner_id JOIN certificate_versions v ON v.id=$4
 WHERE p.panel_id=b.id AND b.owner_id=$1 AND p.id=$2 AND p.revision=$3 AND p.key_version=b.key_version
 AND b.failed_step='' AND u.status='active' AND u.deleted_at IS NULL AND c.id=p.certificate_id
 AND p.mode<>'observe' AND p.reason<>'sending' AND ` + validPanelCertificate + `
 AND (p.scope->'target'->>'renew')::boolean = ` + panelRenew

func (s *Store) EnablePanelFollow(ctx context.Context, p PanelPlan) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT id FROM panel_connections WHERE id=$1 AND owner_id=$2 FOR UPDATE`, p.Panel, actorID(ctx)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE panel_plans p SET following=true,revision=p.revision+1,updated_at=now()`+panelWriteGuard+`
 AND p.state='acknowledged' AND NOT p.following AND p.mode='follow' AND p.version_id=v.id AND `+panelRenew,
			actorID(ctx), p.ID, p.Revision, p.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrRecheck
		}
		return nil
	})
}

// The revision is consumed before any outbound mutation. Losing the response,
// the client or the process leaves only readback available for this intent.
func (s *Store) BeginPanelDelivery(ctx context.Context, p PanelPlan) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT id FROM panel_connections WHERE id=$1 AND owner_id=$2 FOR UPDATE`, p.Panel, actorID(ctx)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE panel_plans p SET revision=p.revision+1,updated_at=now(),delivery=$5,version_id=v.id,scope=$6,
 state='review',reason='sending',verified_at=NULL,following=false`+panelWriteGuard+`
 AND CASE $7::text
 WHEN 'deploy' THEN p.state='pending' AND p.delivery IS NULL AND p.version_id=v.id
 WHEN 'restore' THEN p.state IN ('pending','verified','acknowledged') AND p.delivery->>'result'='applied' AND p.version_id=v.id
 WHEN 'renew' THEN p.following AND p.version_id<>v.id AND v.created_at>(SELECT created_at FROM certificate_versions WHERE id=p.version_id)
 AND EXISTS (SELECT FROM workflow_executions e WHERE e.id=v.issued_by_execution_id AND e.certificate_id=c.id
 AND e.kind='renew' AND e.status='succeeded')
 ELSE false END`, actorID(ctx), p.ID, p.Revision, p.Version, p.Delivery, p.Scope, p.Delivery.Action)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrRecheck
		}
		_, err = tx.Exec(ctx, `INSERT INTO panel_attempts(plan_id,revision,version_id,receipt) VALUES($1,$2,$3,$4)`, p.ID, p.Delivery.Attempt, p.Version, p.Delivery)
		return err
	})
}

func (s *Store) FinishPanelDelivery(ctx context.Context, p PanelPlan) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE panel_plans p SET revision=p.revision+1,updated_at=now(),delivery=$4,scope=$5,
 state=$6,reason=$7,following=$8,verified_at=CASE WHEN $6 IN ('verified','acknowledged') THEN now() END
 FROM panel_connections b WHERE b.id=p.panel_id AND b.owner_id=$1 AND p.id=$2 AND p.revision=$3
 AND p.reason IN ('sending','unconfirmed','restore_failed') AND p.key_version=b.key_version`,
			actorID(ctx), p.ID, p.Revision, p.Delivery, p.Scope, p.State, p.Reason, p.Following)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrRecheck
		}
		_, err = tx.Exec(ctx, `UPDATE panel_attempts SET receipt=$3 WHERE plan_id=$1 AND revision=$2`, p.ID, p.Delivery.Attempt, p.Delivery)
		return err
	})
}

type PanelUpdate struct{ Owner, ID, Version string }

// A dead worker is never replaced by another writer for the same attempt.
func (s *Store) PanelUpdates(ctx context.Context) ([]PanelUpdate, error) {
	_, err := s.pool.Exec(ctx, `UPDATE panel_plans SET reason='unconfirmed',delivery=delivery||'{"result":"unknown"}'::jsonb,
 revision=revision+1,updated_at=now() WHERE reason='sending' AND updated_at<now()-interval '3 minutes'`)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT b.owner_id,p.id,p.version_id FROM panel_plans p
 JOIN panel_connections b ON b.id=p.panel_id JOIN certificates c ON c.id=p.certificate_id
 JOIN users u ON u.id=b.owner_id
 WHERE p.following AND u.status='active' AND u.deleted_at IS NULL
 AND (c.current_certificate_version_id IS DISTINCT FROM p.version_id OR NOT `+panelRenew+`)
 AND NOT EXISTS(SELECT FROM jobs j WHERE j.payload->>'certificate_id'=c.id::text AND j.kind IN ('issue','renew')
 AND j.status IN ('queued','running','waiting_user')) ORDER BY p.updated_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PanelUpdate])
}
