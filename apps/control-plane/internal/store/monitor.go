package store

import (
	"context"
	_ "embed"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed monitor.sql
var evaluateSQL string

type MonitorStage struct {
	Stage    string     `json:"stage"`
	Started  *time.Time `json:"startedAt"`
	Finished *time.Time `json:"finishedAt"`
	Success  *time.Time `json:"succeededAt"`
	Failures int        `json:"failures"`
	Affected int        `json:"affected"`
	Code     string     `json:"errorCode"`
}

type MonitorIncident struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	Component     string     `json:"component"`
	Name          string     `json:"name"`
	CertificateID string     `json:"certificateId"`
	Severity      string     `json:"severity"`
	Opened        time.Time  `json:"openedAt"`
	Closed        *time.Time `json:"closedAt"`
	Resolution    string     `json:"resolution"`
}

type Monitoring struct {
	Stages    []MonitorStage    `json:"stages"`
	Incidents []MonitorIncident `json:"incidents"`
	Heartbeat *time.Time        `json:"heartbeat"`
	Worker    *time.Time        `json:"worker"`
	Leased    int               `json:"leased"`
	Oldest    float64           `json:"oldestDueSeconds"`
}

func (s *Store) WorkerProgress(ctx context.Context, instance string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO service_progress(instance_id,worker_poll) VALUES($1,now())
 ON CONFLICT(instance_id) DO UPDATE SET worker_poll=now()`, instance)
	return err
}

func (s *Store) MonitorTick(ctx context.Context, instance string, evaluate bool) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO service_progress(instance_id,heartbeat) VALUES($1,now())
 ON CONFLICT(instance_id) DO UPDATE SET heartbeat=now()`, instance)
	if err != nil || !evaluate {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtext('certflow.monitor'))").Scan(&locked); err != nil || !locked {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM service_progress WHERE greatest(heartbeat,worker_poll)<now()-interval '1 day'"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, evaluateSQL)
		return err
	})
}

func (s *Store) Monitoring(ctx context.Context, cert, incident string) (Monitoring, error) {
	var result Monitoring
	owner := ownerID(ctx)
	if owner == "" {
		rows, err := s.pool.Query(ctx, `SELECT stage,started_at,finished_at,succeeded_at,failures,affected,error_code FROM scheduler_stages ORDER BY stage`)
		if err != nil {
			return result, err
		}
		result.Stages, err = pgx.CollectRows(rows, pgx.RowToStructByPos[MonitorStage])
		if err != nil {
			return result, err
		}
		err = s.pool.QueryRow(ctx, `SELECT max(heartbeat),max(worker_poll),
 (SELECT count(*) FROM jobs WHERE status='running' AND lease_expires_at>now()),
 (SELECT greatest(0,extract(epoch FROM now()-min(next_run_at))) FROM jobs WHERE status='queued')
 FROM service_progress`).Scan(&result.Heartbeat, &result.Worker, &result.Leased, &result.Oldest)
		if err != nil {
			return result, err
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id,kind,component,name,coalesce(certificate_id::text,''),severity,
 opened_at,closed_at,coalesce(resolution,'') FROM monitor_incidents
 WHERE (NULLIF($1,'') IS NULL OR owner_id=NULLIF($1,'')::uuid) AND ($2='' OR certificate_id::text=$2)
 AND ($3='' OR id::text=$3)
 ORDER BY (closed_at IS NULL) DESC,coalesce(closed_at,opened_at) DESC LIMIT 100`, owner, cert, incident)
	if err != nil {
		return result, err
	}
	result.Incidents, err = pgx.CollectRows(rows, pgx.RowToStructByPos[MonitorIncident])
	return result, err
}

type IncidentCount struct {
	Kind, Severity string
	Count          int
}

func (s *Store) OpenIncidentCounts(ctx context.Context) ([]IncidentCount, error) {
	rows, err := s.pool.Query(ctx, "SELECT kind,severity,count(*) FROM monitor_incidents WHERE closed_at IS NULL GROUP BY kind,severity")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IncidentCount])
}
