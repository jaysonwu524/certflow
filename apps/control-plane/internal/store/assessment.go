package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Activation struct {
	Pending     int      `json:"pending"`
	Unknown     int      `json:"unknown"`
	Eligible    int      `json:"eligible"`
	Issued      int      `json:"issued"`
	Delivered   int      `json:"delivered"`
	Verified    int      `json:"verified"`
	RenewalOnly int      `json:"renewalOnly"`
	MedianHours *float64 `json:"medianHours"`
}

type Allowance struct {
	Metric      string `json:"metric"`
	Free        int    `json:"free"`
	Accounts    int    `json:"accounts"`
	Candidates  int    `json:"candidates"`
	Established int    `json:"established"`
	Transient   int    `json:"transient"`
	Unmapped    int    `json:"unmapped"`
}

// Use a complete 168-hour window per registration. Only attribute a
// deployment to its own issued version, even for multi-certificate accounts.
const activationSQL = `WITH registrations AS (
 SELECT a.id,a.created_at,a.created_at+interval '168 hours' AS deadline,
 a.created_at>=s.started_at AS covered
 FROM operations_accounts a CROSS JOIN operations_activation_start s
 WHERE a.created_at>=$1 AND a.created_at<$2
), milestones AS (
 SELECT a.*,m.issued,m.delivered,m.verified,o.first_seen
 FROM registrations a LEFT JOIN operations_renewal_only o ON o.owner_id=a.id
 LEFT JOIN LATERAL (
 SELECT min(v.created_at) AS issued,min(d.delivered_at) AS delivered,
 min(d.public_verified_at) FILTER(WHERE d.public_verified_at BETWEEN d.delivered_at AND a.deadline) AS verified
 FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id
 JOIN workflow_executions e ON e.id=v.issued_by_execution_id AND e.kind='issue' AND e.status='succeeded'
 LEFT JOIN operations_delivery d ON d.version_id=v.id AND d.owner_id=a.id AND NOT d.manual
 AND d.delivered_at BETWEEN v.created_at AND a.deadline
 WHERE c.owner_user_id=a.id AND v.created_at BETWEEN a.created_at AND a.deadline
 ) m ON true
)
SELECT count(*) FILTER(WHERE deadline>now()), count(*) FILTER(WHERE deadline<=now() AND NOT covered),
 count(*) FILTER(WHERE ready),count(issued) FILTER(WHERE ready),count(delivered) FILTER(WHERE ready),
 count(verified) FILTER(WHERE ready),
 count(*) FILTER(WHERE ready AND issued IS NOT NULL AND delivered IS NULL AND first_seen BETWEEN issued AND deadline),
 percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM delivered-created_at)/3600) FILTER(WHERE ready)
 FROM (SELECT *,covered AND deadline<=now() AS ready FROM milestones) x`

// Seven distinct days above the allowance. Absent days are zero usage
// only after confirming that the entire month's closing samples exist.
const allowanceSQL = `WITH usage AS (
 SELECT owner_id,metric,free,count(*) FILTER(WHERE units>free) AS over_days,
 bool_or(unmapped>0) AS uncertain
 FROM operations_daily d JOIN operations_closed_days USING(day)
 CROSS JOIN LATERAL (VALUES ('sites',sites),('targets',targets)) m(metric,units)
 CROSS JOIN (VALUES (1),(3),(5)) q(free)
 WHERE day>=$1::text::date AND day<$2::text::date
 GROUP BY owner_id,metric,free
)
SELECT metric,free,count(*),count(*) FILTER(WHERE over_days>=7),
 count(*) FILTER(WHERE over_days>=7 AND EXISTS(SELECT FROM operations_daily p JOIN operations_closed_days USING(day)
 WHERE p.owner_id=u.owner_id AND p.day<$1::text::date)),
 count(*) FILTER(WHERE over_days BETWEEN 1 AND 6),count(*) FILTER(WHERE uncertain)
 FROM usage u GROUP BY metric,free ORDER BY metric,free`

func loadAssessment(ctx context.Context, tx pgx.Tx, out *Operations, start, end time.Time) error {
	a := &out.Activation
	if err := tx.QueryRow(ctx, activationSQL, start, end).Scan(&a.Pending, &a.Unknown, &a.Eligible, &a.Issued, &a.Delivered, &a.Verified, &a.RenewalOnly, &a.MedianHours); err != nil {
		return err
	}
	if out.Cost.Covered != out.Cost.Days {
		return nil
	}
	month, err := time.Parse("2006-01", out.Cost.Month)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, allowanceSQL, month.Format(time.DateOnly), month.AddDate(0, 1, 0).Format(time.DateOnly))
	if err != nil {
		return err
	}
	out.Allowances, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Allowance])
	return err
}
