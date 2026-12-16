package store

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

type DeliveryStats struct {
	Paused            int    `json:"paused"`
	Detached          int    `json:"detached"`
	Late              int    `json:"late"`
	Product           string `json:"product"`
	Mature            int    `json:"mature"`
	Automatic         int    `json:"automatic"`
	Manual            int    `json:"manual"`
	Pending           int    `json:"pending"`
	Versions          int    `json:"versions"`
	Complete          int    `json:"complete"`
	Previous          int    `json:"previous"`
	PreviousAutomatic int    `json:"previousAutomatic"`
}

type Operations struct {
	Membership            []MembershipDay     `json:"membership"`
	OldestIncidentMinutes *int64              `json:"oldestIncidentMinutes"`
	OpenIncidents         int                 `json:"openIncidents"`
	ManualRenewals        int                 `json:"manualRenewals"`
	Review                PilotReview         `json:"review"`
	Activation            Activation          `json:"activation"`
	Allowances            []Allowance         `json:"allowances"`
	Distribution          []UsageBand         `json:"distribution"`
	Cohorts               []Cohort            `json:"cohorts"`
	Growth                *Growth             `json:"growth"`
	Cost                  MonthlyCost         `json:"cost"`
	Invalid               int                 `json:"invalid"`
	Unscheduled           int                 `json:"unscheduled"`
	Unresolved            int                 `json:"unresolved"`
	Delivery              []DeliveryStats     `json:"delivery"`
	AsOf                  time.Time           `json:"asOf"`
	Enabled               int                 `json:"enabled"`
	LoggedIn              int                 `json:"loggedIn"`
	Excluded              int                 `json:"excluded"`
	Managed               int                 `json:"managed"`
	RenewalOnly           int                 `json:"renewalOnly"`
	Sites                 int                 `json:"sites"`
	Unmapped              int                 `json:"unmapped"`
	Targets               int                 `json:"targets"`
	Urgent                int                 `json:"urgent"`
	AtRisk                int                 `json:"atRisk"`
	Incidents             int                 `json:"incidents"`
	Start                 string              `json:"start"`
	End                   string              `json:"end"`
	Registered            int                 `json:"registered"`
	Renewed               int                 `json:"renewed"`
	Owners                int                 `json:"owners"`
	Due                   int                 `json:"due"`
	OnTime                int                 `json:"onTime"`
	FirstDay              *string             `json:"firstDay"`
	Products              []OperationsProduct `json:"products"`
	Days                  []OperationsDay     `json:"days"`
}
type OperationsProduct struct {
	Product string `json:"product"`
	Targets int    `json:"targets"`
	Aligned int    `json:"aligned"`
}
type OperationsDay struct {
	Day     string `json:"day"`
	Managed *int   `json:"managed"`
	Sites   *int   `json:"sites"`
	Targets *int   `json:"targets"`
}

func (s *Store) RunOperations(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		work, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := s.SampleOperations(work)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("sample operations", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sample separately from renewal workers, even on an idle installation.
func (s *Store) SampleOperations(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(391127843)").Scan(&locked); err != nil || !locked {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO operations_due(version_id,certificate_id,owner_id,observed_at,due_at)
 SELECT version_id,id,owner_id,now(),not_after FROM operations_certificates
 WHERE renew AND valid AND not_after<=now()+renew_before_days*interval '1 day'
 ON CONFLICT DO NOTHING`); err != nil {
			return err
		}
		// A scheduled renewal can finish between samples. Its run still
		// identifies the original version, including when a job is retried.
		if _, err := tx.Exec(ctx, `INSERT INTO operations_due(version_id,certificate_id,owner_id,observed_at,due_at)
 SELECT v.id,c.id,c.owner_user_id,min(r.created_at),v.not_after
 FROM automation_runs r JOIN automation_tasks a ON a.id=r.automation_task_id
 JOIN certificates c ON c.id=r.certificate_id JOIN operations_accounts u ON u.id=c.owner_user_id
 JOIN certificate_versions v ON v.id=r.certificate_version_id AND v.certificate_id=c.id
 WHERE r.trigger_type='scheduler' AND a.action_type='renew_certificate' AND c.validation_mode='auto'
 AND r.created_at >= (SELECT max(sampled_at) FROM operations_days) - interval '10 minutes'
 AND r.created_at BETWEEN v.not_before AND v.not_after
 GROUP BY v.id,c.id
 ON CONFLICT DO NOTHING`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO operations_renewal_only(owner_id,first_seen)
 SELECT DISTINCT c.owner_id,now() FROM operations_certificates c JOIN operations_accounts a ON a.id=c.owner_id
 WHERE a.created_at>=now()-interval '168 hours' AND c.valid AND c.renew
 AND NOT EXISTS(SELECT FROM operations_targets t WHERE t.owner_id=c.owner_id)
 AND NOT EXISTS(SELECT FROM operations_delivery d WHERE d.owner_id=c.owner_id)
 ON CONFLICT DO NOTHING`); err != nil {
			return err
		}
		var day string
		if err := tx.QueryRow(ctx, `INSERT INTO operations_days(day,sampled_at)
 VALUES((now() AT TIME ZONE 'Asia/Shanghai')::date,now())
 ON CONFLICT(day) DO UPDATE SET sampled_at=excluded.sampled_at
 WHERE operations_days.sampled_at<excluded.sampled_at RETURNING day::text`).Scan(&day); err != nil {
			if err == pgx.ErrNoRows {
				return nil
			}
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM operations_daily WHERE day=$1", day); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO operations_daily(day,owner_id,targets,sites,unmapped)
 SELECT $1,owner_id,targets,sites,unmapped FROM operations_usage`, day)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, sampleMembership, day)
		return err
	})
}

const operationsLive = `WITH usage AS MATERIALIZED(SELECT * FROM operations_usage),
 open_events AS (SELECT i.operation,i.opened_at FROM certificate_incidents i
 JOIN operations_certificates c ON c.id=i.certificate_id WHERE i.operation IN ('renew','deploy','verification')),
 expiring AS (SELECT c.owner_id,
 CASE WHEN NOT c.valid THEN 'invalid' WHEN NOT c.renew THEN 'unscheduled'
 WHEN EXISTS(SELECT FROM certificate_incidents i WHERE i.certificate_id=c.id AND i.operation='renew') THEN 'unresolved' END AS reason
 FROM operations_certificates c
 WHERE c.not_after>now() AND c.not_after<=now()+interval '7 days'
 ), risk AS (SELECT * FROM expiring WHERE reason IS NOT NULL)
SELECT now(), count(*),count(*) FILTER(WHERE u.last_login_at>=now()-interval '30 days'),
 (SELECT count(*) FROM users WHERE status='active' AND deleted_at IS NULL)-count(*),
 count(x.owner_id),
 count(*) FILTER(WHERE x.owner_id IS NULL AND EXISTS(SELECT FROM operations_certificates c WHERE c.owner_id=u.id AND c.valid AND c.renew)),
 coalesce(sum(x.sites),0),coalesce(sum(x.unmapped),0),coalesce(sum(x.targets),0),
 (SELECT count(*) FROM risk),(SELECT count(DISTINCT owner_id) FROM risk),
 (SELECT count(*) FROM risk WHERE reason='invalid'),(SELECT count(*) FROM risk WHERE reason='unscheduled'),
 (SELECT count(*) FROM risk WHERE reason='unresolved'),
 (SELECT count(*) FROM open_events WHERE operation='deploy'),
 (SELECT count(*) FROM open_events),
 (SELECT floor(extract(epoch FROM now()-min(opened_at))/60)::bigint FROM open_events),
 (SELECT min(day)::text FROM operations_closed_days)
FROM operations_accounts u LEFT JOIN usage x ON x.owner_id=u.id`

const operationsPeriod = `WITH renewals AS MATERIALIZED (
 SELECT v.id,v.created_at,v.certificate_id,u.id AS owner_id,r.certificate_version_id AS prior,r.trigger_type
 FROM certificate_versions v JOIN certificates c ON c.id=v.certificate_id
 JOIN operations_accounts u ON u.id=c.owner_user_id
 JOIN workflow_executions e ON e.id=v.issued_by_execution_id AND e.kind='renew' AND e.status='succeeded'
 JOIN jobs j ON j.id=e.job_id AND j.kind='renew'
 JOIN automation_runs r ON r.id=j.automation_run_id AND r.certificate_id=v.certificate_id
 WHERE v.created_at>=$1::timestamptz-interval '91 days' AND v.created_at<$2
 AND r.trigger_type IN ('manual','scheduler') AND v.created_at BETWEEN v.not_before AND v.not_after
), due AS (
 SELECT d.* FROM operations_due d JOIN operations_accounts a ON a.id=d.owner_id
 WHERE due_at>=$1 AND due_at<$2
)
SELECT (SELECT count(*) FROM operations_accounts WHERE created_at>=$1 AND created_at<$2),
 (SELECT count(*) FROM renewals WHERE created_at>=$1 AND trigger_type='scheduler'),
 (SELECT count(DISTINCT owner_id) FROM renewals WHERE created_at>=$1 AND trigger_type='scheduler'),
 count(*), count(*) FILTER(WHERE first_success.trigger_type='scheduler'),
 count(*) FILTER(WHERE first_success.trigger_type='manual')
 FROM due d LEFT JOIN LATERAL (
 SELECT r.trigger_type FROM renewals r WHERE r.prior=d.version_id AND r.certificate_id=d.certificate_id
 AND r.created_at BETWEEN d.observed_at AND d.due_at
 ORDER BY r.created_at,r.trigger_type DESC LIMIT 1
 ) first_success ON true`

// Compare equally long issuance periods. Only closed 24h windows
// contribute to either rate, even if a newer version already succeeded.
const operationsDelivery = `WITH samples AS (
 SELECT product,version_id,issued_at >= $1 AS current_period,
 delivered_at IS NULL AND detached_at IS NOT NULL AS detached,
 delivered_at IS NULL AND detached_at IS NULL AND paused_at IS NOT NULL AS paused,
 issued_at + interval '24 hours' <= now() AS mature,
 coalesce(delivered_at <= issued_at + interval '24 hours', false) AS timely, delivered_at>issued_at+interval '24 hours' AS late,manual
 FROM operations_delivery d JOIN operations_accounts a ON a.id=d.owner_id
 WHERE issued_at >= $1::timestamptz-($2::timestamptz-$1::timestamptz) AND issued_at < $2
), versions AS (
 SELECT coalesce(product,'all') AS product,version_id,current_period,mature,
 count(*) FILTER(WHERE paused) AS paused,count(*) FILTER(WHERE detached) AS detached,
 count(*) AS targets,count(*) FILTER(WHERE timely AND NOT manual) AS automatic,
 count(*) FILTER(WHERE timely AND manual) AS assisted, count(*) FILTER(WHERE late) AS late
 FROM samples GROUP BY GROUPING SETS ((product,version_id,current_period,mature),(version_id,current_period,mature))
)
SELECT coalesce(sum(paused) FILTER(WHERE current_period AND mature),0),
 coalesce(sum(detached) FILTER(WHERE current_period AND mature),0),
 coalesce(sum(late) FILTER(WHERE current_period AND mature),0), product,
 coalesce(sum(targets) FILTER(WHERE current_period AND mature),0),
 coalesce(sum(automatic) FILTER(WHERE current_period AND mature),0),
 coalesce(sum(assisted) FILTER(WHERE current_period AND mature),0),
 coalesce(sum(targets) FILTER(WHERE current_period AND NOT mature),0),
 count(*) FILTER(WHERE current_period AND mature),
 count(*) FILTER(WHERE current_period AND mature AND targets=automatic),
 coalesce(sum(targets) FILTER(WHERE NOT current_period AND mature),0),
 coalesce(sum(automatic) FILTER(WHERE NOT current_period AND mature),0)
 FROM versions GROUP BY product ORDER BY product<>'all',product`

func (s *Store) AdminOperations(ctx context.Context, period string) (Operations, error) {
	var out Operations
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, operationsLive).Scan(&out.AsOf, &out.Enabled, &out.LoggedIn, &out.Excluded, &out.Managed, &out.RenewalOnly, &out.Sites, &out.Unmapped, &out.Targets, &out.Urgent, &out.AtRisk, &out.Invalid, &out.Unscheduled, &out.Unresolved, &out.Incidents, &out.OpenIncidents, &out.OldestIncidentMinutes, &out.FirstDay); err != nil {
			return err
		}
		zone := time.FixedZone("CST", 8*3600)
		now := out.AsOf.In(zone)
		end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
		monthEnd := end.AddDate(0, 0, 1-end.Day())
		start := end.AddDate(0, 0, -30)
		switch period {
		case "7":
			start = end.AddDate(0, 0, -7)
		case "90":
			start = end.AddDate(0, 0, -90)
		case "month":
			end = monthEnd
			start = end.AddDate(0, -1, 0)
		}
		out.Start, out.End = start.Format(time.DateOnly), end.AddDate(0, 0, -1).Format(time.DateOnly)
		if err := tx.QueryRow(ctx, operationsPeriod, start, end).Scan(&out.Registered, &out.Renewed, &out.Owners, &out.Due, &out.OnTime, &out.ManualRenewals); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, operationsDelivery, start, end)
		if err != nil {
			return err
		}
		out.Delivery, err = pgx.CollectRows(rows, pgx.RowToStructByPos[DeliveryStats])
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT product,count(*),count(*) FILTER(WHERE aligned)
 FROM operations_targets GROUP BY product ORDER BY count(*) DESC,product`)
		if err != nil {
			return err
		}
		out.Products, err = pgx.CollectRows(rows, pgx.RowToStructByPos[OperationsProduct])
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `WITH dates AS (SELECT $1::text::date + n AS day FROM generate_series(-1,$2::text::date-$1::text::date) n)
 SELECT dates.day::text,CASE WHEN d.day IS NOT NULL THEN count(x.owner_id) END,
 CASE WHEN d.day IS NOT NULL THEN coalesce(sum(x.sites),0) END,
 CASE WHEN d.day IS NOT NULL THEN coalesce(sum(x.targets),0) END
 FROM dates LEFT JOIN operations_closed_days d ON dates.day=d.day
 LEFT JOIN operations_daily x ON x.day=d.day GROUP BY dates.day,d.day ORDER BY dates.day`, out.Start, out.End)
		if err != nil {
			return err
		}
		out.Days, err = pgx.CollectRows(rows, pgx.RowToStructByPos[OperationsDay])
		if err != nil {
			return err
		}
		out.Membership, err = membershipHistory(ctx, tx, out.Start, out.End)
		if err != nil {
			return err
		}
		if err := loadEconomics(ctx, tx, &out, monthEnd); err != nil {
			return err
		}
		return loadAssessment(ctx, tx, &out, start, end)
	})
	return out, err
}
