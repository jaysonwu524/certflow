package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
)

type SiteCheck struct {
	ID                                   int64
	Token, Cert, Target                  string
	Host, Mode, Fingerprint              string
	Protocol, Region, Balancer, Listener string
	RemoteID, CredentialVersion          string
	Version                              string
	Leaf, Ciphertext                     []byte
	Domains                              []string
}

type Evidence struct {
	Address     string     `json:"address"`
	Status      string     `json:"status"`
	Fingerprint string     `json:"fingerprint,omitempty"`
	Until       *time.Time `json:"until,omitempty"`
}
type Layer struct {
	Status    string     `json:"status"`
	Total     int        `json:"total"`
	Matched   int        `json:"matched"`
	Addresses []Evidence `json:"addresses"`
}
type SiteReport struct {
	Binding string `json:"binding"`
	Origin  Layer  `json:"origin"`
	Public  Layer  `json:"public"`
}

func (s *Store) RequestSiteCheck(ctx context.Context, cert, target, mode string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var host string
		var domains []string
		err := tx.QueryRow(ctx, `SELECT coalesce(t.config->>'hostname',''),ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=c.id)
 FROM certificates c JOIN deployment_targets t ON t.owner_user_id=c.owner_user_id
 WHERE c.id::text=$1 AND t.id::text=$2 AND c.owner_user_id=$3 AND c.current_certificate_version_id IS NOT NULL
 AND c.deleted_at IS NULL AND t.deleted_at IS NULL AND t.status='active' AND c.status NOT IN ('disabled','revoked')
 AND EXISTS(SELECT FROM certificate_site_links l WHERE l.certificate_id=c.id AND l.deployment_target_id=t.id)
 FOR UPDATE OF c,t`, cert, target, actorID(ctx)).Scan(&host, &domains)
		if err != nil {
			return err
		}
		if mode == "off" {
			_, err = tx.Exec(ctx, "DELETE FROM site_check_plans WHERE certificate_id=$1 AND target_id=$2", cert, target)
			return err
		}
		if host == "" || !coversSite(domains, host) {
			return ErrSiteUnavailable
		}
		if mode != "" {
			_, err = tx.Exec(ctx, `INSERT INTO site_check_plans(certificate_id,target_id,mode) VALUES($1,$2,$3)
 ON CONFLICT(certificate_id,target_id) DO UPDATE SET mode=excluded.mode,revision=gen_random_uuid(),next_check=now(),since=NULL,misses=0
 WHERE site_check_plans.mode<>excluded.mode`, cert, target, mode)
			if err != nil {
				return err
			}
		}
		var ok bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM check_sources s WHERE certificate_id=$1 AND target_id=$2
 AND NOT EXISTS(SELECT FROM site_sync_pauses WHERE certificate_id=$1 AND deployment_target_id=$2))`, cert, target).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return ErrSiteUnavailable
		}
		_, err = tx.Exec(ctx, "SELECT enqueue_site_checks($1,$2)", cert, target)
		return err
	})
}

const validSource = `s.certificate_id=q.certificate_id AND s.target_id=q.target_id AND s.version_id=q.version_id
 AND s.revision=q.revision AND s.config_version=q.config_version AND s.owner_id=q.owner_id AND s.hostname=q.hostname
 AND NOT EXISTS(SELECT FROM site_sync_pauses WHERE certificate_id=q.certificate_id AND deployment_target_id=q.target_id)`

func (s *Store) ScheduleChecks(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE site_checks q SET completed_at=now(),superseded=true
 WHERE completed_at IS NULL AND (lease_until IS NULL OR lease_until<=now())
 AND NOT EXISTS(SELECT FROM check_sources s WHERE `+validSource+`)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SELECT enqueue_site_checks()")
		return err
	})
}

func (s *Store) ClaimSiteCheck(ctx context.Context) (SiteCheck, error) {
	var check SiteCheck
	check.Token = id.New()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialize the short reservation only. Handshakes run outside this lock.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('certflow.check.claim'))"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `WITH candidate AS (
 SELECT q.id FROM site_checks q JOIN check_sources s ON `+validSource+`
 WHERE q.completed_at IS NULL AND (q.lease_until IS NULL OR q.lease_until<=now())
 AND (SELECT count(*) FROM site_checks a WHERE a.owner_id=q.owner_id AND a.completed_at IS NULL AND a.lease_until>now())<2
 ORDER BY q.id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
 ), claimed AS (
 UPDATE site_checks SET token=$1,lease_until=now()+interval '90 seconds' WHERE id IN (SELECT id FROM candidate)
 RETURNING *)
 SELECT q.id,q.certificate_id,q.target_id,q.hostname,q.mode,v.sha256_fingerprint,q.version_id,v.certificate_ciphertext,
 coalesce(t.config->>'listener_protocol',''),coalesce(t.config->>'region_id',''),coalesce(t.config->>'load_balancer_id',''),coalesce(t.config->>'listener_id',''),
 coalesce(asset.remote_certificate_id,''),coalesce(cv.id::text,''),cv.credentials_ciphertext,
 ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=q.certificate_id)
 FROM claimed q JOIN certificate_versions v ON v.id=q.version_id
 JOIN deployment_targets t ON t.id=q.target_id
 LEFT JOIN cloud_credentials cc ON cc.id=t.cloud_credential_id AND cc.status='active' AND cc.provider='aliyun'
 AND cc.owner_user_id=q.owner_id AND cc.deleted_at IS NULL
 LEFT JOIN cloud_credential_versions cv ON cv.id=cc.current_version_id AND cv.retired_at IS NULL
 LEFT JOIN certificate_cloud_assets asset ON asset.certificate_version_id=q.version_id AND asset.cloud_credential_id=cc.id`, check.Token).Scan(
			&check.ID, &check.Cert, &check.Target, &check.Host, &check.Mode, &check.Fingerprint, &check.Version, &check.Leaf, &check.Protocol, &check.Region, &check.Balancer, &check.Listener, &check.RemoteID, &check.CredentialVersion, &check.Ciphertext, &check.Domains)
	})
	return check, err
}

func (c SiteCheck) Covered() bool { return coversSite(c.Domains, c.Host) }

func (s *Store) CompleteSiteCheck(ctx context.Context, c SiteCheck, r SiteReport) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT c.id FROM certificates c JOIN deployment_targets t ON t.id=$2 WHERE c.id=$1 FOR SHARE OF c,t`, c.Cert, c.Target); err != nil {
			return err
		}
		var stale bool
		err := tx.QueryRow(ctx, `UPDATE site_checks q SET completed_at=now(),report=$3,
 superseded=NOT EXISTS(SELECT FROM check_sources s WHERE `+validSource+`)
 WHERE id=$1 AND token=$2 AND completed_at IS NULL AND lease_until>now() RETURNING superseded`, c.ID, c.Token, r).Scan(&stale)
		if err != nil {
			return err
		}
		if stale {
			_, err = tx.Exec(ctx, "SELECT enqueue_site_checks($1,$2)", c.Cert, c.Target)
			return err
		}
		return finishEvidence(ctx, tx, c, r)
	})
}

func finishEvidence(ctx context.Context, tx pgx.Tx, c SiteCheck, r SiteReport) error {
	different := r.Binding == "mismatch"
	complete := r.Binding == "verified"
	for _, layer := range []Layer{r.Origin, r.Public} {
		if layer.Status == "different" && c.Mode == "unknown" {
			continue
		}
		different = different || layer.Status == "partial" || layer.Status == "mismatch" || layer.Status == "invalid"
		complete = complete && (layer.Status == "verified" || layer.Status == "independent")
	}
	var alert bool
	err := tx.QueryRow(ctx, `UPDATE site_check_plans SET
 since=CASE WHEN $3 THEN NULL ELSE coalesce(since,now()) END,
 misses=CASE WHEN $3 OR $4 THEN 0 ELSE misses+1 END,
 next_check=CASE WHEN $3 THEN now()+interval '6 hours'
 WHEN since IS NULL THEN now()+interval '1 minute'
 WHEN since>now()-interval '5 minutes' THEN since+interval '5 minutes'
 WHEN since>now()-interval '15 minutes' THEN since+interval '15 minutes'
 ELSE now()+interval '6 hours' END
 WHERE certificate_id=$1 AND target_id=$2
 RETURNING coalesce(since<=now()-interval '15 minutes' AND ($4 OR misses>=2),false)`, c.Cert, c.Target, complete, different).Scan(&alert)
	if err != nil {
		return err
	}
	if !alert && !complete {
		return nil
	}
	statement := `INSERT INTO certificate_incidents(certificate_id,operation,target_key) VALUES($1,'verification',$2) ON CONFLICT DO NOTHING`
	status := "failed"
	if complete {
		statement = "DELETE FROM certificate_incidents WHERE certificate_id=$1 AND operation='verification' AND target_key=$2"
		status = "recovered"
	}
	result, err := tx.Exec(ctx, statement, c.Cert, c.Target)
	if err != nil || result.RowsAffected() == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT certflow_emit_realtime_event(c.owner_user_id,'certificate.incident','certificate',c.id,$3,
 jsonb_build_object('kind','verification','certificateId',c.id,'targetId',t.id,'name',c.name,'site',t.name,'status',$3::text))
 FROM certificates c JOIN deployment_targets t ON t.id=$2 WHERE c.id=$1`, c.Cert, c.Target, status)
	return err
}
