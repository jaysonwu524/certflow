package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/onepanel"
)

type Panel struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Origin     string            `json:"origin"`
	Revision   int64             `json:"revision"`
	Snapshot   onepanel.Snapshot `json:"snapshot"`
	Checked    time.Time         `json:"checked"`
	Attempted  time.Time         `json:"attempted"`
	FailedStep string            `json:"failedStep"`
}

func (s *Store) Panels(ctx context.Context) ([]Panel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,name,origin,revision,snapshot,checked_at,attempted_at,failed_step
 FROM panel_connections WHERE owner_id=$1 ORDER BY name,id`, actorID(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Panel])
}

func (s *Store) PanelAccess(ctx context.Context, id string, revision int64) (origin string, ciphertext []byte, err error) {
	err = s.pool.QueryRow(ctx, `SELECT origin,key_ciphertext FROM panel_connections
 WHERE owner_id=$1 AND id=$2 AND revision=$3`, actorID(ctx), id, revision).Scan(&origin, &ciphertext)
	return
}

// A late refresh must not replace a newer snapshot or revive a deleted connection.
func (s *Store) SavePanel(ctx context.Context, p Panel, ciphertext []byte) (bool, error) {
	if p.Revision == 0 {
		tag, err := s.pool.Exec(ctx, `INSERT INTO panel_connections(id,owner_id,name,origin,key_ciphertext,snapshot)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(owner_id,origin) DO NOTHING`, p.ID, actorID(ctx), p.Name, p.Origin, ciphertext, p.Snapshot)
		return tag.RowsAffected() == 1, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE panel_connections SET revision=revision+1,attempted_at=now(),failed_step=$4,
 checked_at=CASE WHEN $4='' THEN now() ELSE checked_at END,
 snapshot=CASE WHEN $4='' THEN $5::jsonb ELSE snapshot END,
 key_ciphertext=coalesce($6,key_ciphertext)
 WHERE owner_id=$1 AND id=$2 AND revision=$3`, actorID(ctx), p.ID, p.Revision, p.FailedStep, p.Snapshot, ciphertext)
	return tag.RowsAffected() == 1, err
}

func (s *Store) RemovePanel(ctx context.Context, id string, revision int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM panel_connections WHERE owner_id=$1 AND id=$2 AND revision=$3`, actorID(ctx), id, revision)
	return tag.RowsAffected() == 1, err
}
