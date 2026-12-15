package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
)

var ErrSiteUnavailable = errors.New("site unavailable or listener already bound")
var ErrManualRenewal = errors.New("automatic renewal requires automatic DNS")

// The certificate row is locked by the caller. Reuse existing policies and
// their intervals. Re-enabling a certificate only needs one active policy.
func (s *Store) setRenewal(ctx context.Context, tx pgx.Tx, certID, name string, enabled bool) error {
	result, err := tx.Exec(ctx, `UPDATE automation_tasks SET enabled=$2, updated_at=now(),
 next_run_at=CASE WHEN $2 AND NOT enabled THEN now() ELSE next_run_at END
 WHERE id IN (SELECT id FROM automation_tasks WHERE certificate_id=$1 AND action_type='renew_certificate'
 AND owner_user_id=$3 AND deleted_at IS NULL ORDER BY enabled DESC,created_at LIMIT CASE WHEN $2 THEN 1 END)`, certID, enabled, actorID(ctx))
	if err != nil {
		return err
	}
	if !enabled {
		// Stop queued automatic renewals. Leave explicit requests and in-flight orders alone.
		_, err = tx.Exec(ctx, `
			WITH cancelled AS (
				UPDATE jobs j SET status='cancelled', cancel_requested_at=now(), updated_at=now()
				FROM automation_runs r JOIN automation_tasks a ON a.id=r.automation_task_id
				WHERE j.automation_run_id=r.id AND r.trigger_type='scheduler' AND j.kind='renew'
				  AND j.status='queued' AND a.certificate_id=$1 AND a.owner_user_id=$2 AND NOT a.enabled
				RETURNING j.automation_run_id
			), stopped AS (
				UPDATE automation_runs SET status='cancelled',finished_at=now(),updated_at=now()
				WHERE id IN (SELECT automation_run_id FROM cancelled)
				RETURNING certificate_id
			)
			UPDATE certificates SET status='issued',updated_at=now()
			WHERE id IN (SELECT certificate_id FROM stopped) AND status='renewing'
				AND current_certificate_version_id IS NOT NULL`, certID, actorID(ctx))
		return err
	}
	if result.RowsAffected() > 0 {
		return nil
	}
	taskID := id.New()
	err = s.createAutomationTaskTx(ctx, tx, taskID, domain.CreateAutomationTaskInput{
		Name: name + " · " + taskID[:8], CertificateID: certID, ActionType: "renew_certificate", Enabled: true, IntervalMinutes: 1440,
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE automation_tasks SET lifecycle_managed=true WHERE id=$1`, taskID)
	return err
}

func lockAvailableListener(ctx context.Context, tx pgx.Tx, targetID string) error {
	var listener string
	err := tx.QueryRow(ctx, `SELECT t.config->>'listener_id' FROM deployment_targets t
 JOIN cloud_credentials cc ON cc.id=t.cloud_credential_id AND cc.status='active' AND cc.deleted_at IS NULL
 WHERE t.id=$1 AND t.owner_user_id=$2 AND t.status='active' AND t.deleted_at IS NULL FOR UPDATE OF t`, targetID, actorID(ctx)).Scan(&listener)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSiteUnavailable
	}
	if err != nil {
		return err
	}
	// Aliyun replaces a listener's default certificate for every hostname.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('listener'),hashtext($1))`, listener); err != nil {
		return err
	}
	var occupied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM certificate_site_links l JOIN deployment_targets t ON t.id=l.deployment_target_id
		WHERE t.config->>'listener_id'=$1 AND t.deleted_at IS NULL
	)`, listener).Scan(&occupied); err != nil {
		return err
	}
	if occupied {
		return ErrSiteUnavailable
	}
	return nil
}

func bindSite(ctx context.Context, tx pgx.Tx, certID, targetID string) error {
	if err := lockAvailableListener(ctx, tx, targetID); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT INTO certificate_deployments(id,certificate_id,deployment_target_id,owner_user_id)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (certificate_id,deployment_target_id) DO UPDATE SET enabled=true, auto_deploy=true, updated_at=now()
		WHERE certificate_deployments.owner_user_id=EXCLUDED.owner_user_id`, id.New(), certID, targetID, actorID(ctx))
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrSiteUnavailable
	}
	return nil
}

func (s *Store) ChangeLifecycle(ctx context.Context, certID, action, targetID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var name, mode, versionID string
	if err = tx.QueryRow(ctx, `SELECT name,validation_mode,COALESCE(current_certificate_version_id::text,'')
 FROM certificates WHERE id=$1 AND owner_user_id=$2 AND deleted_at IS NULL FOR UPDATE`, certID, actorID(ctx)).Scan(&name, &mode, &versionID); err != nil {
		return err
	}
	switch action {
	case "enable", "disable":
		if mode != "auto" && action == "enable" {
			return ErrManualRenewal
		}
		if err = s.setRenewal(ctx, tx, certID, name, action == "enable"); err != nil {
			return err
		}
	case "attach", "detach", "sync":
		if targetID == "" {
			return ErrSiteUnavailable
		}
		var busy bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE kind='deploy' AND status IN ('queued','running')
 AND payload->>'certificate_id'=$1 AND payload->>'deployment_target_id'=$2)`, certID, targetID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrAutomationRunInProgress
		}
		if action == "attach" {
			if err = bindSite(ctx, tx, certID, targetID); err != nil {
				return err
			}
		}
		if action == "detach" {
			if _, err = tx.Exec(ctx, `UPDATE certificate_deployments SET enabled=false,updated_at=now() WHERE certificate_id=$1 AND deployment_target_id=$2 AND owner_user_id=$3`, certID, targetID, actorID(ctx)); err != nil {
				return err
			}
			// Retire an empty legacy policy without deleting its runs or the shared site.
			if _, err = tx.Exec(ctx, `
                WITH removed AS (
                    DELETE FROM automation_task_targets t USING automation_tasks a
                    WHERE a.id=t.automation_task_id AND a.certificate_id=$1 AND t.deployment_target_id=$2
                      AND a.owner_user_id=$3 AND a.action_type='deploy_alb' AND a.enabled AND t.enabled AND a.deleted_at IS NULL
                    RETURNING t.automation_task_id
                )
                UPDATE automation_tasks a SET deleted_at=now(),enabled=false
                WHERE a.id IN (SELECT automation_task_id FROM removed) AND NOT EXISTS (
                    SELECT 1 FROM automation_task_targets t WHERE t.automation_task_id=a.id AND t.deployment_target_id<>$2
                )`, certID, targetID, actorID(ctx)); err != nil {
				return err
			}
		} else if versionID != "" {
			result, err := tx.Exec(ctx, `INSERT INTO jobs(id,kind,status,idempotency_scope,idempotency_key,payload,automation_task_id,next_run_at)
 SELECT $1::uuid,'deploy','queued',$2,'sync:'||$1::text,jsonb_build_object('certificate_id',$3::text,'deployment_target_id',$2::text,'certificate_version_id',$4::text),task_id,now()
 FROM certificate_site_links WHERE certificate_id=$3::uuid AND deployment_target_id=$2::uuid AND owner_user_id=$5 ORDER BY task_id NULLS FIRST LIMIT 1`, id.New(), targetID, certID, versionID, actorID(ctx))
			if err != nil {
				return err
			}
			if result.RowsAffected() == 0 {
				return ErrSiteUnavailable
			}
		} else if action == "sync" {
			return ErrSiteUnavailable
		}
	default:
		return ErrSiteUnavailable
	}
	return tx.Commit(ctx)
}

func (s *Store) certificateSites(ctx context.Context, certID string) ([]domain.CertificateDeploymentReference, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (deployment_target_id)
 link_id,deployment_target_id,target_name,auto_deploy,hostname,sync_status,error_message,error_code,
 deployed_at,fingerprint,verification,checked_at
 FROM certificate_site_health WHERE certificate_id=$1 AND ($2='' OR owner_user_id=$2::uuid)
 ORDER BY deployment_target_id,auto_deploy DESC,task_id NULLS FIRST`, certID, ownerID(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sites := []domain.CertificateDeploymentReference{}
	for rows.Next() {
		item := domain.CertificateDeploymentReference{Enabled: true}
		if err := rows.Scan(&item.ID, &item.TargetID, &item.TargetName, &item.AutoDeploy, &item.Hostname, &item.Status, &item.LastError, &item.ErrorCode, &item.LastDeployedAt, &item.Fingerprint, &item.Verification, &item.VerifiedAt); err != nil {
			return nil, err
		}
		sites = append(sites, item)
	}
	return sites, rows.Err()
}
