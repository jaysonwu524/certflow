package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
)

var ErrRecheck = errors.New("takeover preview expired or configuration changed")

type Listener struct {
	ID       string `json:"id"`
	Balancer string `json:"balancer"`
	Name     string `json:"name"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Status   string `json:"status"`
	Occupied bool   `json:"occupied,omitempty"`
	Missing  int    `json:"missing,omitempty"`
}
type Inventory struct {
	FailedRead string     `json:"failedRead,omitempty"`
	Account    string     `json:"account"`
	Version    string     `json:"version"`
	Region     string     `json:"region"`
	Complete   bool       `json:"complete"`
	At         time.Time  `json:"at"`
	Entries    []Listener `json:"entries"`
}
type Baseline struct {
	Listener
	Default     string     `json:"default"`
	Domains     []string   `json:"domains"`
	Fingerprint string     `json:"fingerprint"`
	Until       *time.Time `json:"until"`
}
type TakeoverSpec struct {
	Credential string                        `json:"credential"`
	Version    string                        `json:"version"`
	Account    string                        `json:"account"`
	Region     string                        `json:"region"`
	Mode       string                        `json:"mode"`
	Repair     bool                          `json:"repair"`
	Host       string                        `json:"host"`
	Sites      []Baseline                    `json:"sites"`
	Input      domain.CreateCertificateInput `json:"input"`
	Start      *time.Time                    `json:"start"`
	Reuse      string                        `json:"reuse"`
	References string                        `json:"references"`
}
type SwitchResult struct {
	Observed string `json:"observed"`
	Blocked  bool   `json:"blocked"`
	Switched bool   `json:"switched"`
}
type TakeoverPlan struct {
	ID      string                  `json:"id"`
	Owner   string                  `json:"-"`
	Digest  string                  `json:"digest"`
	State   string                  `json:"state"`
	Spec    TakeoverSpec            `json:"spec"`
	Expires time.Time               `json:"expires"`
	Cert    string                  `json:"cert"`
	Next    *time.Time              `json:"next"`
	Results map[string]SwitchResult `json:"results,omitempty"`
}

func (s *Store) Inventory(ctx context.Context, credential, region string) (Inventory, error) {
	var inv Inventory
	err := s.pool.QueryRow(ctx, `SELECT i.account,i.version_id,i.region,i.complete AND i.version_id=c.current_version_id AND c.status='active',
 i.scanned_at,coalesce((SELECT jsonb_agg(item || jsonb_build_object('occupied',
 EXISTS(SELECT FROM takeover_claims WHERE listener=item->>'id') OR EXISTS(
 SELECT FROM certificate_site_links l JOIN deployment_targets t ON t.id=l.deployment_target_id
 WHERE t.deleted_at IS NULL AND t.config->>'listener_id'=item->>'id'))) FROM jsonb_array_elements(i.entries) item),'[]')
 FROM alb_inventory i JOIN cloud_credentials c ON c.id=i.credential_id AND c.owner_user_id=i.owner_id AND c.deleted_at IS NULL
 WHERE i.owner_id=$1 AND i.credential_id=$2 AND i.region=$3`, actorID(ctx), credential, region).Scan(
		&inv.Account, &inv.Version, &inv.Region, &inv.Complete, &inv.At, &inv.Entries)
	return inv, err
}

func (s *Store) SaveInventory(ctx context.Context, credential string, inv Inventory) error {
	if !inv.Complete {
		_, err := s.pool.Exec(ctx, `UPDATE alb_inventory SET complete=false WHERE owner_id=$1 AND credential_id=$2 AND region=$3`, actorID(ctx), credential, inv.Region)
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var prior []Listener
		err := tx.QueryRow(ctx, `SELECT entries FROM alb_inventory WHERE owner_id=$1 AND credential_id=$2 AND region=$3 AND account=$4 FOR UPDATE`, actorID(ctx), credential, inv.Region, inv.Account).Scan(&prior)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		inv.Entries = slices.Clone(inv.Entries)
		found := map[string]bool{}
		for _, l := range inv.Entries {
			found[l.ID] = true
		}
		for _, l := range prior {
			if !found[l.ID] {
				l.Missing = min(2, l.Missing+1)
				inv.Entries = append(inv.Entries, l)
			}
		}
		if inv.Entries == nil {
			inv.Entries = []Listener{}
		}
		_, err = tx.Exec(ctx, `INSERT INTO alb_inventory(owner_id,credential_id,region,version_id,account,entries,complete)
 VALUES($1,$2,$3,$4,$5,$6,true) ON CONFLICT(owner_id,credential_id,region) DO UPDATE SET
 version_id=excluded.version_id,account=excluded.account,entries=excluded.entries,complete=true,scanned_at=now()`,
			actorID(ctx), credential, inv.Region, inv.Version, inv.Account, inv.Entries)
		return err
	})
}

const planColumns = `id,owner_id,digest,state,spec,expires_at,coalesce(certificate_id::text,''),next_check`

func (s *Store) Plans(ctx context.Context, plan string) ([]TakeoverPlan, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+planColumns+`,
 (SELECT jsonb_object_agg(listener,jsonb_build_object('observed',coalesce(observed,''),'blocked',observed IS NOT NULL AND switched_at IS NULL,'switched',switched_at IS NOT NULL))
 FROM takeover_claims t WHERE t.plan_id=p.id AND t.target_id IS NOT NULL)
 FROM takeover_plans p WHERE owner_id=$1 AND
 (($2='' AND state NOT IN ('preview','cancelled')) OR id::text=$2) ORDER BY created_at DESC`, actorID(ctx), plan)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TakeoverPlan])
}

func references(ctx context.Context, tx pgx.Tx, s TakeoverSpec) (string, error) {
	var version string
	if err := tx.QueryRow(ctx, `SELECT current_version_id FROM cloud_credentials WHERE id=$1 AND owner_user_id=$2 AND status='active' AND deleted_at IS NULL FOR SHARE`, s.Credential, actorID(ctx)).Scan(&version); err != nil || version != s.Version {
		return "", ErrRecheck
	}
	if s.Mode == "observe" {
		return version, nil
	}
	var refs string
	if s.Mode == "reuse" {
		err := tx.QueryRow(ctx, `SELECT v.id FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 WHERE c.id=$1 AND c.owner_user_id=$2 AND c.deleted_at IS NULL AND c.status='issued' AND v.revoked_at IS NULL
 AND v.not_before<=now() AND v.not_after>now() AND lower(v.sha256_fingerprint)=$3 FOR UPDATE OF c,v`, s.Reuse, actorID(ctx), s.Sites[0].Fingerprint).Scan(&refs)
		if err != nil {
			return "", ErrRecheck
		}
		return refs, nil
	}
	if err := validateCertificateReferences(ctx, tx, s.Input, actorID(ctx)); err != nil {
		return "", err
	}
	err := tx.QueryRow(ctx, `SELECT md5(concat_ws('|',a.id,a.config_version,d.config_version,d.allowed_zones,d.verified_credential_version_id))
 FROM acme_accounts a JOIN dns_accounts d ON d.owner_user_id=a.owner_user_id
 JOIN cloud_credentials cc ON cc.id=d.cloud_credential_id AND cc.current_version_id=d.verified_credential_version_id
 WHERE a.id=$1 AND d.id=$2 AND a.owner_user_id=$3 AND a.status='active' AND d.status='active' AND cc.status='active'
 AND a.deleted_at IS NULL AND d.deleted_at IS NULL AND cc.deleted_at IS NULL FOR SHARE OF a,d,cc`, s.Input.AcmeAccountID, s.Input.DefaultDNSAccountID, actorID(ctx)).Scan(&refs)
	return refs, err
}

func (s *Store) PreviewTakeover(ctx context.Context, spec TakeoverSpec) (TakeoverPlan, error) {
	var plan TakeoverPlan
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		refs, err := references(ctx, tx, spec)
		if err != nil {
			return err
		}
		spec.References = refs
		payload, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		plan.ID = id.New()
		plan.Digest = fmt.Sprintf("%x", sha256.Sum256(append(payload, plan.ID...)))
		plan.State = "preview"
		plan.Spec = spec
		return tx.QueryRow(ctx, `INSERT INTO takeover_plans(id,owner_id,credential_id,region,spec,digest,state) VALUES($1,$2,$3,$4,$5,$6,'preview') RETURNING expires_at`,
			plan.ID, actorID(ctx), spec.Credential, spec.Region, payload, plan.Digest).Scan(&plan.Expires)
	})
	return plan, err
}

func (s *Store) CommitTakeover(ctx context.Context, planID, digest string, scheduled bool) (TakeoverPlan, error) {
	var p TakeoverPlan
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var valid, due bool
		err := tx.QueryRow(ctx, "SELECT "+planColumns+`,expires_at>now(),coalesce((spec->>'start')::timestamptz<=now(),false)
 FROM takeover_plans WHERE owner_id=$1 AND id::text=$2 AND digest=$3 FOR UPDATE`, actorID(ctx), planID, digest).Scan(&p.ID, &p.Owner, &p.Digest, &p.State, &p.Spec, &p.Expires, &p.Cert, &p.Next, &valid, &due)
		if err != nil {
			return err
		}
		if !scheduled && p.State != "preview" {
			return nil
		}
		if scheduled && (p.State != "waiting" && p.State != "observing") {
			return ErrRecheck
		}
		if !scheduled || due {
			var complete bool
			var listeners []string
			for _, site := range p.Spec.Sites {
				listeners = append(listeners, site.ID)
			}
			if err := tx.QueryRow(ctx, `SELECT complete AND version_id=$4 AND account=$5 AND
 $6::text[] <@ ARRAY(SELECT e->>'id' FROM jsonb_array_elements(entries) e WHERE coalesce((e->>'missing')::int,0)=0)
 FROM alb_inventory WHERE owner_id=$1 AND credential_id=$2 AND region=$3 FOR SHARE`, p.Owner, p.Spec.Credential, p.Spec.Region, p.Spec.Version, p.Spec.Account, listeners).Scan(&complete); err != nil || !complete {
				return ErrRecheck
			}
		}
		if !scheduled && !valid {
			return ErrRecheck
		}
		spec := p.Spec
		refs, err := references(ctx, tx, spec)
		if err != nil || refs != spec.References {
			return ErrRecheck
		}
		if spec.Mode == "observe" {
			p.State = "observing"
			return tx.QueryRow(ctx, "UPDATE takeover_plans SET state=$2,next_check=now()+interval '6 hours',updated_at=now() WHERE id=$1 RETURNING next_check", p.ID, p.State).Scan(&p.Next)
		}
		if !scheduled {
			for _, site := range spec.Sites {
				if err := reserveListener(ctx, tx, site.ID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO takeover_claims(listener,plan_id,baseline,repair) VALUES($1,$2,$3,$4)`, site.ID, p.ID, site.Default, spec.Repair); err != nil {
					return err
				}
			}
		}
		if spec.Mode == "window" && !due {
			p.State = "waiting"
			return tx.QueryRow(ctx, "UPDATE takeover_plans SET state=$2,next_check=least(now()+interval '6 hours',$3),updated_at=now() WHERE id=$1 RETURNING next_check", p.ID, p.State, spec.Start).Scan(&p.Next)
		}
		if spec.Mode == "window" && !scheduled {
			return ErrRecheck
		}
		// Convert every reservation to a binding in one transaction. Other writers
		// use the same listener locks, including legacy automation tasks.
		var targets []string
		for _, site := range spec.Sites {
			res, err := tx.Exec(ctx, "DELETE FROM takeover_claims WHERE listener=$1 AND plan_id=$2", site.ID, p.ID)
			if err != nil || res.RowsAffected() != 1 {
				return ErrRecheck
			}
			target := id.New()
			config := map[string]string{"hostname": spec.Host, "region_id": spec.Region, "load_balancer_id": site.Balancer, "listener_id": site.ID, "listener_protocol": "HTTPS"}
			if _, err := tx.Exec(ctx, `INSERT INTO deployment_targets(id,name,type,cloud_credential_id,config,status,owner_user_id)
 VALUES($1,$2,'aliyun_alb',$3,$4,'active',$5)`, target, site.Name+" · "+site.ID+" · "+p.ID[:8], spec.Credential, config, p.Owner); err != nil {
				return err
			}
			targets = append(targets, target)
		}
		if spec.Mode == "reuse" {
			p.Cert = spec.Reuse
			for _, target := range targets {
				if err := bindSite(ctx, tx, p.Cert, target, true); err != nil {
					return err
				}
			}
		} else {
			input := spec.Input
			input.DeploymentTargetIDs = targets
			p.Cert, err = s.createCertificateTx(ctx, tx, input)
			if err != nil {
				return err
			}
		}
		for index, site := range spec.Sites {
			target := targets[index]
			if _, err := tx.Exec(ctx, `INSERT INTO takeover_claims(listener,plan_id,baseline,repair,target_id,switched_at,observed)
 VALUES($1,$2,$3,$4,$5,CASE WHEN $6 THEN now() END,CASE WHEN $6 THEN $3 END)`, site.ID, p.ID, site.Default, spec.Repair, target, spec.Mode == "reuse"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO site_check_plans(certificate_id,target_id,mode) VALUES($1,$2,'unknown')`, p.Cert, target); err != nil {
				return err
			}
			if spec.Mode == "reuse" {
				if _, err := tx.Exec(ctx, `INSERT INTO certificate_cloud_assets(id,certificate_id,certificate_version_id,cloud_credential_id,remote_certificate_id)
 VALUES(gen_random_uuid(),$1,$2,$3,$4) ON CONFLICT DO NOTHING`, p.Cert, spec.References, spec.Credential, site.Default); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "SELECT enqueue_site_checks($1,$2)", p.Cert, target); err != nil {
					return err
				}
			}
		}
		p.State = "accepted"
		p.Next = nil
		_, err = tx.Exec(ctx, "UPDATE takeover_plans SET state=$2,certificate_id=$3,next_check=NULL,updated_at=now() WHERE id=$1", p.ID, p.State, p.Cert)
		return err
	})
	return p, err
}

func (s *Store) CancelTakeover(ctx context.Context, plan string) error {
	result, err := s.pool.Exec(ctx, `WITH cancelled AS (UPDATE takeover_plans SET state='cancelled',next_check=NULL,updated_at=now()
 WHERE owner_id=$1 AND id::text=$2 AND state IN ('waiting','review','observing') RETURNING id),
 released AS (DELETE FROM takeover_claims WHERE plan_id IN(SELECT id FROM cancelled) AND target_id IS NULL)
 SELECT id FROM cancelled`, actorID(ctx), plan)
	if err == nil && result.RowsAffected() == 0 {
		return ErrRecheck
	}
	return err
}

func (s *Store) ExpireTakeoverPreviews(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM takeover_plans WHERE state='preview' AND created_at<now()-interval '24 hours'`)
	return err
}

func (s *Store) DueTakeover(ctx context.Context) (TakeoverPlan, error) {
	row := s.pool.QueryRow(ctx, `UPDATE takeover_plans SET next_check=now()+interval '5 minutes' WHERE id=(
 SELECT id FROM takeover_plans WHERE state IN ('waiting','observing') AND next_check<=now()
 ORDER BY next_check LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING `+planColumns)
	var p TakeoverPlan
	err := row.Scan(&p.ID, &p.Owner, &p.Digest, &p.State, &p.Spec, &p.Expires, &p.Cert, &p.Next)
	return p, err
}
func (s *Store) ReviewTakeover(ctx context.Context, plan string) error {
	_, err := s.pool.Exec(ctx, `WITH stale AS(UPDATE takeover_plans SET state='review',next_check=NULL,updated_at=now()
 WHERE id=$1 AND owner_id=$2 AND state IN ('waiting','observing') RETURNING *)
 SELECT certflow_emit_realtime_event(owner_id,'takeover.review','takeover',id,'failed',jsonb_build_object('name',spec->>'host')) FROM stale`, plan, actorID(ctx))
	return err
}

func (s *Store) Reusable(ctx context.Context, fingerprint string) (string, error) {
	var cert string
	err := s.pool.QueryRow(ctx, `SELECT c.id FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 WHERE c.owner_user_id=$1 AND c.deleted_at IS NULL AND c.status='issued' AND v.revoked_at IS NULL
 AND v.not_before<=now() AND v.not_after>now() AND lower(v.sha256_fingerprint)=$2 LIMIT 1`, actorID(ctx), fingerprint).Scan(&cert)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return cert, err
}

func (b Baseline) Same(other Baseline) bool {
	return b.ID == other.ID && b.Balancer == other.Balancer && b.Port == other.Port && b.Protocol == other.Protocol && b.Status == other.Status && b.Default == other.Default &&
		b.Fingerprint == other.Fingerprint && slices.Equal(b.Domains, other.Domains) && ((b.Until == nil && other.Until == nil) || (b.Until != nil && other.Until != nil && b.Until.Equal(*other.Until)))
}

// FirstSwitch protects the first replacement even when the original issue
// failed and delivery is retried from a different job.
type FirstSwitch struct {
	Plan, Expected, Version string
	Blocked                 bool
	Domains                 []string
}

func (s *Store) FirstSwitch(ctx context.Context, target string) (FirstSwitch, error) {
	var guard FirstSwitch
	err := s.pool.QueryRow(ctx, `SELECT p.id,t.baseline,p.spec->>'version',t.observed IS NOT NULL,ARRAY(SELECT jsonb_array_elements_text(p.spec#>'{input,domains}'))
 FROM takeover_claims t JOIN takeover_plans p ON p.id=t.plan_id WHERE t.target_id=$1 AND t.switched_at IS NULL`, target).Scan(&guard.Plan, &guard.Expected, &guard.Version, &guard.Blocked, &guard.Domains)
	if errors.Is(err, pgx.ErrNoRows) {
		return guard, nil
	}
	return guard, err
}
func (s *Store) RecordSwitch(ctx context.Context, target, desired, observed string) error {
	_, err := s.pool.Exec(ctx, `WITH changed AS(
 UPDATE takeover_claims SET observed=$3,switched_at=CASE WHEN $2=$3 THEN now() END
 WHERE target_id=$1 AND switched_at IS NULL AND observed IS NULL RETURNING plan_id,listener)
 INSERT INTO takeover_changes(plan_id,listener,expected,observed) SELECT plan_id,listener,$2,$3 FROM changed`, target, desired, observed)
	return err
}

// CompatibilityReport intentionally includes disabled links. Reading the report
// cannot modify a policy, run interval, target or listener reservation.
type LegacyBinding struct {
	Cert     string `json:"cert"`
	Name     string `json:"name"`
	Site     string `json:"site"`
	Listener string `json:"listener"`
	Task     string `json:"task"`
	Minutes  int    `json:"minutes"`
	Enabled  bool   `json:"enabled"`
	Conflict bool   `json:"conflict"`
}

func (s *Store) CompatibilityReport(ctx context.Context) ([]LegacyBinding, error) {
	rows, err := s.pool.Query(ctx, `WITH links AS (
 SELECT certificate_id cert,deployment_target_id target,'' task,0 minutes,enabled FROM certificate_deployments WHERE owner_user_id=$1
 UNION ALL SELECT a.certificate_id,att.deployment_target_id,a.id::text,a.interval_minutes,a.enabled AND att.enabled
 FROM automation_tasks a JOIN automation_task_targets att ON att.automation_task_id=a.id
 WHERE a.owner_user_id=$1 AND a.deleted_at IS NULL AND a.action_type='deploy_alb')
 SELECT c.id,c.name,t.name,coalesce(t.config->>'listener_id',''),l.task,l.minutes,l.enabled AND t.status='active',
 EXISTS(SELECT FROM certificate_site_links b JOIN deployment_targets d ON d.id=b.deployment_target_id
 WHERE d.config->>'listener_id'=t.config->>'listener_id' AND d.deleted_at IS NULL AND b.certificate_id<>c.id)
 FROM links l JOIN certificates c ON c.id=l.cert JOIN deployment_targets t ON t.id=l.target
 WHERE c.deleted_at IS NULL AND c.owner_user_id=$1 AND t.owner_user_id=$1 AND t.deleted_at IS NULL
 AND NOT EXISTS(SELECT FROM takeover_claims tc WHERE tc.target_id=t.id) ORDER BY c.name,t.name,l.task`, actorID(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LegacyBinding])
}
