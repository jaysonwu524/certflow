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

type PanelAccess struct {
	Origin     string
	Generation int64
	Ciphertext []byte
	Nodes      []string
}

// A zero revision is used by plans, which pin the connection key version.
func (s *Store) PanelAccess(ctx context.Context, id string, revision int64) (PanelAccess, error) {
	var access PanelAccess
	err := s.pool.QueryRow(ctx, `SELECT origin,key_version,key_ciphertext,
 ARRAY(SELECT item->>'name' FROM jsonb_array_elements(snapshot->'nodes') AS item)
 FROM panel_connections WHERE owner_id=$1 AND id=$2 AND ($3::bigint=0 OR revision=$3)`, actorID(ctx), id, revision).Scan(&access.Origin, &access.Generation, &access.Ciphertext, &access.Nodes)
	return access, err
}

// A late refresh must not replace a newer snapshot or revive a deleted connection.
func (s *Store) SavePanel(ctx context.Context, p Panel, ciphertext []byte) (bool, error) {
	if p.Revision == 0 {
		tag, err := s.pool.Exec(ctx, `INSERT INTO panel_connections(id,owner_id,name,origin,key_ciphertext,snapshot)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(owner_id,origin) DO NOTHING`, p.ID, actorID(ctx), p.Name, p.Origin, ciphertext, p.Snapshot)
		return tag.RowsAffected() == 1, err
	}
	var saved bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if ciphertext != nil {
			if _, err := tx.Exec(ctx, `SELECT id FROM panel_connections WHERE id=$1 AND owner_id=$2 FOR UPDATE`, p.ID, actorID(ctx)); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE panel_connections SET revision=revision+1,attempted_at=now(),failed_step=$4,
 checked_at=CASE WHEN $4='' THEN now() ELSE checked_at END,
 snapshot=CASE WHEN $4='' THEN $5::jsonb ELSE snapshot END,
 key_ciphertext=coalesce($6,key_ciphertext),key_version=key_version+CASE WHEN $6 IS NULL THEN 0 ELSE 1 END
 WHERE owner_id=$1 AND id=$2 AND revision=$3
 AND ($6::bytea IS NULL OR NOT EXISTS(SELECT FROM panel_plans WHERE panel_id=$2 AND (reason='sending' OR following)))`, actorID(ctx), p.ID, p.Revision, p.FailedStep, p.Snapshot, ciphertext)
		saved = tag.RowsAffected() == 1
		return err
	})
	return saved, err
}

func (s *Store) RemovePanel(ctx context.Context, id string, revision int64) (bool, error) {
	var removed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialize with confirmation, then check reservations in a fresh statement.
		if _, err := tx.Exec(ctx, `SELECT id FROM panel_connections WHERE owner_id=$1 AND id=$2 FOR UPDATE`, actorID(ctx), id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM panel_connections WHERE owner_id=$1 AND id=$2 AND revision=$3
 AND NOT EXISTS(SELECT FROM panel_plans WHERE panel_id=$2 AND state NOT IN ('preview','stopped'))`, actorID(ctx), id, revision)
		removed = tag.RowsAffected() == 1
		return err
	})
	return removed, err
}

// PanelScopeAt reads the exact inventory shown to the caller. An incomplete
// refresh requires explicit recovery before checking compatibility.
func (s *Store) PanelScopeAt(ctx context.Context, id string, revision, site int64) (PanelScope, error) {
	var snap onepanel.Snapshot
	err := s.pool.QueryRow(ctx, `SELECT snapshot FROM panel_connections
 WHERE owner_id=$1 AND id=$2 AND revision=$3 AND failed_step=''`, actorID(ctx), id, revision).Scan(&snap)
	if err != nil {
		return PanelScope{}, err
	}
	scope := ScopeForSite(snap, site)
	if scope.Site.ID == 0 {
		return PanelScope{}, pgx.ErrNoRows
	}
	return scope, nil
}
