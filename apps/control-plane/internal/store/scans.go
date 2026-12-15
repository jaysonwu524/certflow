package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Each policy is isolated in its own transaction. A rejected row stays due for
// the next scan but cannot starve the rest of the current batch.
func (s *Store) scanPolicies(ctx context.Context, run func(context.Context, pgx.Tx, []string, *string) (int, error)) (int, error) {
	failed := []string{}
	count := 0
	var first error
	for {
		var taskID string
		var queued int
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			var err error
			queued, err = run(ctx, tx, failed, &taskID)
			return err
		})
		if taskID == "" {
			if err != nil {
				return count, errors.Join(first, err)
			}
			if first != nil {
				return count, fmt.Errorf("%d policies failed: %w", len(failed), first)
			}
			return count, nil
		}
		if err != nil {
			if first == nil {
				first = err
			}
			failed = append(failed, taskID)
			continue
		}
		count += queued
	}
}

func (s *Store) Scan(ctx context.Context, stage string) (int, error) {
	var started time.Time
	err := s.pool.QueryRow(ctx, `UPDATE scheduler_stages SET started_at=now() WHERE stage=$1 RETURNING started_at`, stage).Scan(&started)
	if err != nil {
		return 0, err
	}
	var count int
	switch stage {
	case "renewal":
		count, err = s.queueDueRenewalAutomationTasks(ctx)
	case "delivery":
		count, err = s.queueDueDeliveryAutomationTasks(ctx)
	case "inspection":
		count, err = s.QueueSiteInspections(ctx)
	case "expiry":
		count, err = s.alertExpiringCertificates(ctx)
	default:
		return 0, errors.New("unknown scheduler stage")
	}
	code := ""
	if err != nil {
		code = "scan_failed"
		var dbErr *pgconn.PgError
		if errors.As(err, &dbErr) {
			code = dbErr.Code
		}
	}
	// Late completion on another replica cannot overwrite the newer scan.
	_, recordErr := s.pool.Exec(ctx, `UPDATE scheduler_stages SET finished_at=now(),affected=$3,error_code=$4,
 failures=CASE WHEN $4='' THEN 0 ELSE failures+1 END,
 succeeded_at=CASE WHEN $4='' THEN now() ELSE succeeded_at END
 WHERE stage=$1 AND started_at=$2`, stage, started, count, code)
	return count, errors.Join(err, recordErr)
}
