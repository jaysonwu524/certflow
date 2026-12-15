package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
)

type BotSettings struct {
	Provider string          `json:"provider"`
	Revision int64           `json:"revision"`
	Signed   bool            `json:"signed"`
	Enabled  bool            `json:"enabled"`
	Renewals bool            `json:"renewals"`
	Paused   bool            `json:"paused"`
	History  json.RawMessage `json:"history"`
}

func (s *Store) Bots(ctx context.Context) ([]BotSettings, error) {
	rows, err := s.pool.Query(ctx, `
 SELECT provider,revision,signed,enabled,renewals,paused,
 COALESCE((SELECT jsonb_agg(entry ORDER BY entry.id DESC) FROM (
 SELECT d.id,d.status,d.attempts,d.error_code AS error,d.updated_at AS "updatedAt",
 CASE WHEN d.status='queued' THEN d.available_at END AS "nextAt",
 COALESCE(e.topic,'notification.test') AS topic
 FROM bot_deliveries d LEFT JOIN realtime_events e ON d.event_id=e.id
 WHERE d.owner_id=b.owner_id AND d.provider=b.provider
 ORDER BY d.id DESC LIMIT 10) entry),'[]')
 FROM notification_bots b WHERE owner_id=$1 ORDER BY provider`, actorID(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[BotSettings])
}

// URL and signing key are rotated together. The revision prevents a stale
// browser tab from testing or enabling a different destination.
func (s *Store) SaveBot(ctx context.Context, b BotSettings, destination []byte) (bool, error) {
	owner := actorID(ctx)
	if b.Revision == 0 {
		tag, err := s.pool.Exec(ctx, `INSERT INTO notification_bots(owner_id,provider,destination,signed,enabled,renewals)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, owner, b.Provider, destination, b.Signed, b.Enabled, b.Renewals)
		return tag.RowsAffected() == 1, err
	}
	changed := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notification_bots SET destination=COALESCE($4,destination),
 signed=CASE WHEN $4::bytea IS NULL THEN signed ELSE $5 END,
 enabled=$6,renewals=$7,revision=revision+1
 WHERE owner_id=$1 AND provider=$2 AND revision=$3`, owner, b.Provider, b.Revision, destination, b.Signed, b.Enabled, b.Renewals)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		changed = true
		_, err = tx.Exec(ctx, `UPDATE bot_deliveries SET status='cancelled',updated_at=now()
 WHERE owner_id=$1 AND provider=$2 AND status='queued'`, owner, b.Provider)
		return err
	})
	return changed, err
}

func (s *Store) QueueBotTest(ctx context.Context, provider string, revision int64) (bool, error) {
	owner := actorID(ctx)
	queued := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `SELECT 1 FROM notification_bots WHERE owner_id=$1 AND provider=$2 AND revision=$3 FOR UPDATE`, owner, provider, revision)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		tag, err = tx.Exec(ctx, `INSERT INTO bot_deliveries(owner_id,provider,revision)
 SELECT $1,$2,$3 WHERE NOT EXISTS (SELECT FROM bot_deliveries
 WHERE owner_id=$1 AND provider=$2 AND event_id IS NULL AND created_at>now()-interval '30 seconds')
 ON CONFLICT DO NOTHING`, owner, provider, revision)
		queued = tag.RowsAffected() == 1
		return err
	})
	return queued, err
}

type BotDelivery struct {
	ID          int64
	Provider    string
	Destination []byte
	Attempt     int
	Event       domain.RealtimeEvent
}

// Recheck the revision at claim time too. An event transaction can commit
// after a concurrent configuration change has already cancelled queued work.
func (s *Store) ClaimBotDelivery(ctx context.Context) (*BotDelivery, error) {
	for {
		var d BotDelivery
		var valid bool
		var payload []byte
		err := s.pool.QueryRow(ctx, `
 WITH candidate AS (
 SELECT q.id,b.destination,(b.revision=q.revision AND u.status='active' AND u.deleted_at IS NULL
 AND (q.event_id IS NULL OR (b.enabled AND NOT b.paused))) AS valid
 FROM bot_deliveries q JOIN notification_bots b USING(owner_id,provider) JOIN users u ON u.id=q.owner_id
 WHERE q.status IN ('queued','running') AND q.available_at<=now()
 ORDER BY q.available_at,q.id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
 ), claimed AS (
 UPDATE bot_deliveries d SET status=CASE WHEN c.valid THEN 'running' ELSE 'cancelled' END,
 attempts=attempts+c.valid::int,available_at=now()+interval '30 seconds',updated_at=now()
 FROM candidate c WHERE d.id=c.id RETURNING d.*,c.destination,c.valid)
 SELECT d.id,d.provider,d.destination,d.attempts,d.valid,d.owner_id::text,
 COALESCE(e.topic,'notification.test'),COALESCE(e.status,''),COALESCE(e.payload,'{}'),COALESCE(e.created_at,d.created_at)
 FROM claimed d LEFT JOIN realtime_events e ON e.id=d.event_id`).Scan(&d.ID, &d.Provider, &d.Destination, &d.Attempt, &valid,
			&d.Event.OwnerUserID, &d.Event.Topic, &d.Event.Status, &payload, &d.Event.CreatedAt)
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !valid {
			continue
		}
		if err = json.Unmarshal(payload, &d.Event.Payload); err != nil {
			return nil, err
		}
		return &d, nil
	}
}

func (s *Store) FinishBotDelivery(ctx context.Context, d BotDelivery, code string, permanent bool) error {
	status := "succeeded"
	if code != "" {
		status = "failed"
		if !permanent && d.Event.Topic != "notification.test" && d.Attempt < 5 {
			status = "queued"
		}
	}
	// Only the current lease may record a result. An old destination's
	// result cannot pause a replacement or clear its failure.
	_, err := s.pool.Exec(ctx, `WITH done AS (
 UPDATE bot_deliveries SET status=$3,error_code=$4,updated_at=now(),
 available_at=now()+$5::interval WHERE id=$1 AND attempts=$2 AND status='running'
 RETURNING owner_id,provider,revision,event_id,status)
 UPDATE notification_bots b SET paused=d.event_id IS NOT NULL
 FROM done d WHERE b.owner_id=d.owner_id AND b.provider=d.provider AND b.revision=d.revision
 AND ((d.event_id IS NULL AND d.status='succeeded') OR (d.event_id IS NOT NULL AND d.status='failed'))`,
		d.ID, d.Attempt, status, code, intervalLiteral(time.Duration(d.Attempt)*30*time.Second))
	return err
}
