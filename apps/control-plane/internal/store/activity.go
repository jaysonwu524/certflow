package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Activity struct {
	ID            string    `json:"id"`
	CertificateID string    `json:"certificateId"`
	Certificate   string    `json:"certificate"`
	TargetID      string    `json:"targetId"`
	Site          string    `json:"site"`
	Kind          string    `json:"kind"`
	Status        string    `json:"status"`
	Attempt       int       `json:"attempt"`
	NextRun       time.Time `json:"nextRun"`
	UpdatedAt     time.Time `json:"updatedAt"`
	ErrorCode     string    `json:"errorCode"`
	Message       string    `json:"message"`
}

// A job completion and its incident event use the same transaction timestamp.
// A successful inspection alone does not imply recovery.
func (s *Store) WorkspaceActivity(ctx context.Context, certificateID, targetID, jobID string) ([]Activity, error) {
	rows, err := s.pool.Query(ctx, `
 WITH recent AS (
 SELECT j.id,j.kind,j.attempt,j.status,j.next_run_at,j.updated_at,c.id AS cert_id,c.name,
 COALESCE(j.payload->>'deployment_target_id','') AS target_id,c.owner_user_id
 FROM jobs j JOIN certificates c ON c.id::text=j.payload->>'certificate_id'
 WHERE c.deleted_at IS NULL AND (NULLIF($1,'') IS NULL OR c.owner_user_id=NULLIF($1,'')::uuid)
 AND ($2='' OR c.id::text=$2) AND ($3='' OR j.payload->>'deployment_target_id'=$3)
 AND ($4='' OR j.id::text=$4)
 ORDER BY j.updated_at DESC,j.id LIMIT 100
 )
 SELECT j.id,j.cert_id,j.name,j.target_id,COALESCE(t.name,''),j.kind,
 CASE WHEN j.status='queued' AND j.attempt>0 AND j.next_run_at>j.updated_at THEN 'retry'
 WHEN j.status='succeeded' AND EXISTS (
 SELECT 1 FROM realtime_events e WHERE e.topic='certificate.incident' AND e.status='recovered'
 AND e.resource_id=j.cert_id AND e.created_at=x.finished_at
 AND e.payload->>'targetId'=j.target_id
 AND e.payload->>'kind'=CASE WHEN j.kind='issue' THEN 'renew' ELSE j.kind END
 ) THEN 'recovered' ELSE j.status END,
 j.attempt,j.next_run_at,j.updated_at,COALESCE(x.error_code,''),COALESCE(x.error_message,'')
 FROM recent j
 LEFT JOIN deployment_targets t ON t.id::text=j.target_id AND t.owner_user_id=j.owner_user_id
 LEFT JOIN LATERAL (SELECT error_code,error_message,finished_at FROM workflow_executions WHERE job_id=j.id ORDER BY started_at DESC LIMIT 1) x ON true
 ORDER BY j.updated_at DESC,j.id`, ownerID(ctx), certificateID, targetID, jobID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Activity])
}
