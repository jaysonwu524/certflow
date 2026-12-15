package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
)

// Emit only the most urgent current threshold after downtime.
func (s *Store) AlertExpiringCertificates(ctx context.Context) error {
	_, err := s.alertExpiringCertificates(ctx)
	return err
}

func (s *Store) alertExpiringCertificates(ctx context.Context) (int, error) {
	result, err := s.pool.Exec(ctx, `
 WITH due AS (
   SELECT v.id,c.owner_user_id,c.id AS cert_id,c.name,v.not_after,
          CASE WHEN v.not_after<=now() THEN 0 WHEN v.not_after<=now()+interval '1 day' THEN 1
               WHEN v.not_after<=now()+interval '3 days' THEN 3 WHEN v.not_after<=now()+interval '7 days' THEN 7
               WHEN v.not_after<=now()+interval '15 days' THEN 15 ELSE 30 END AS days
   FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
   WHERE c.deleted_at IS NULL AND c.owner_user_id IS NOT NULL AND c.status NOT IN ('disabled','revoked')
     AND v.revoked_at IS NULL AND v.not_after<=now()+interval '30 days'
 ), sent AS (
   INSERT INTO certificate_expiry_alerts(version_id,threshold_days)
   SELECT id,days FROM due ON CONFLICT DO NOTHING RETURNING version_id
 )
 SELECT certflow_emit_realtime_event(owner_user_id,'certificate.expiry','certificate',cert_id,
    CASE WHEN days=0 THEN 'expired' ELSE 'expiring' END,
    jsonb_build_object('certificateId',cert_id,'name',name,'days',days,'notAfter',not_after))
 FROM due JOIN sent ON sent.version_id=due.id`)
	return int(result.RowsAffected()), err
}

// Independent sites use six-hour checks. Existing ALB policies retain their
// own interval. The worker reads the listener before making a replacement.
func (s *Store) QueueSiteInspections(ctx context.Context) (int, error) {
	result, err := s.pool.Exec(ctx, `
 WITH due AS (
  SELECT c.id,d.deployment_target_id AS target_id,v.id AS version_id
  FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
  JOIN certificate_deployments d ON d.certificate_id=c.id AND d.enabled AND d.auto_deploy
  JOIN deployment_targets t ON t.id=d.deployment_target_id AND t.deleted_at IS NULL AND t.status='active'
  WHERE c.deleted_at IS NULL AND c.status NOT IN ('disabled','revoked') AND v.revoked_at IS NULL
    AND v.not_after>now() AND v.not_before<=now()
 AND NOT EXISTS(SELECT FROM takeover_claims tc WHERE tc.target_id=t.id AND (NOT tc.repair OR tc.switched_at IS NULL))
    AND NOT EXISTS(SELECT 1 FROM site_sync_pauses p WHERE p.certificate_id=c.id AND p.deployment_target_id=t.id)
    AND NOT EXISTS(SELECT 1 FROM certificate_site_links l WHERE l.certificate_id=c.id
        AND l.deployment_target_id=t.id AND l.task_id IS NOT NULL)
    AND NOT EXISTS(SELECT 1 FROM jobs WHERE kind='deploy' AND payload->>'certificate_id'=c.id::text
        AND payload->>'deployment_target_id'=t.id::text AND (status IN ('queued','running') OR updated_at>now()-interval '6 hours'))
  FOR UPDATE OF c SKIP LOCKED
 )
 INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,next_run_at)
 SELECT gen_random_uuid(),'deploy','queued',target_id::text,
 'inspection:'||version_id::text||':'||floor(extract(epoch from now())/21600)::text,
 jsonb_build_object('certificate_id',id,'deployment_target_id',target_id,'certificate_version_id',version_id,'trigger','inspection'),now()
 FROM due ON CONFLICT DO NOTHING`)
	return int(result.RowsAffected()), err
}

var ErrRollbackUnavailable = errors.New("previous certificate is no longer eligible for rollback")

// RollbackCertificate switches only to the immediately preceding valid version.
// The caller checks the encrypted leaf and key against the current domains.
func (s *Store) RollbackCertificate(ctx context.Context, certID, currentID, versionID string, validate func([]byte, []byte, []string) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(current_certificate_version_id::text,'') FROM certificates
 WHERE id=$1 AND owner_user_id=$2 AND deleted_at IS NULL AND status NOT IN ('disabled','revoked') FOR UPDATE`, certID, actorID(ctx)).Scan(&current); err != nil {
		return err
	}
	if current == "" || current != currentID {
		return ErrRollbackUnavailable
	}
	var previous string
	var leaf, key []byte
	var domains []string
	err = tx.QueryRow(ctx, `SELECT v.id,v.certificate_ciphertext,v.private_key_ciphertext,
 ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=v.certificate_id
 UNION SELECT t.config->>'hostname' FROM certificate_site_links l JOIN deployment_targets t ON t.id=l.deployment_target_id
 WHERE l.certificate_id=v.certificate_id AND l.auto_deploy AND COALESCE(t.config->>'hostname','')<>'')
 FROM certificate_versions v JOIN certificate_versions active ON active.id=$2
 WHERE v.certificate_id=$1 AND v.created_at<active.created_at AND v.revoked_at IS NULL
 AND v.not_before<=now() AND v.not_after>now() ORDER BY v.created_at DESC LIMIT 1 FOR UPDATE OF v`, certID, currentID).Scan(&previous, &leaf, &key, &domains)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRollbackUnavailable
	}
	if err != nil {
		return err
	}
	if previous != versionID || validate(leaf, key, domains) != nil {
		return ErrRollbackUnavailable
	}
	var busy bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE payload->>'certificate_id'=$1
 AND kind IN ('issue','renew','deploy','upload') AND status IN ('queued','running','waiting_user'))`, certID).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrAutomationRunInProgress
	}
	if _, err = tx.Exec(ctx, `UPDATE certificates SET current_certificate_version_id=$2,version=version+1,status='issued',
 updated_at=now() WHERE id=$1`, certID, versionID); err != nil {
		return err
	}
	if err = queueVersionDelivery(ctx, tx, certID, versionID, "rollback:"+id.New()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
