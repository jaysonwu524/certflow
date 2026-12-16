package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Activation struct {
	Entries        []ActivationEntry `json:"entries"`
	EntryStartedAt time.Time         `json:"entryStartedAt"`
	Pending        int               `json:"pending"`
	Unknown        int               `json:"unknown"`
	Eligible       int               `json:"eligible"`
	Issued         int               `json:"issued"`
	Delivered      int               `json:"delivered"`
	Verified       int               `json:"verified"`
	RenewalOnly    int               `json:"renewalOnly"`
	MedianHours    *float64          `json:"medianHours"`
}

type ActivationEntry struct {
	Entry       string `json:"entry"`
	Eligible    int    `json:"eligible"`
	Issued      int    `json:"issued"`
	Delivered   int    `json:"delivered"`
	Verified    int    `json:"verified"`
	RenewalOnly int    `json:"renewalOnly"`
}

type PilotReview struct {
	Months   int `json:"months"`
	Eligible int `json:"eligible"`
	Retained int `json:"retained"`
	Missing  int `json:"missing"`
	Owners   int `json:"owners"`
	Due      int `json:"due"`
	OnTime   int `json:"onTime"`
	Days     int `json:"days"`
}

type Allowance struct {
	Higher      int    `json:"higher"`
	Previous    *int   `json:"previous"`
	TopFive     int64  `json:"topFive"`
	Volume      int64  `json:"volume"`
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
 a.created_at>=s.started_at AS covered,
 CASE WHEN a.created_at<s.entry_started_at THEN 'history'
 ELSE coalesce(e.entry,'unrecorded') END AS entry
 FROM operations_accounts a CROSS JOIN operations_activation_start s
 LEFT JOIN operations_first_entry e ON e.owner_id=a.id
 AND e.entered_at BETWEEN a.created_at AND a.created_at+interval '168 hours'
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
SELECT coalesce(entry,'all'),count(*) FILTER(WHERE deadline>now()), count(*) FILTER(WHERE deadline<=now() AND NOT covered),
 count(*) FILTER(WHERE ready),count(issued) FILTER(WHERE ready),count(delivered) FILTER(WHERE ready),
 count(verified) FILTER(WHERE ready),
 count(*) FILTER(WHERE ready AND issued IS NOT NULL AND delivered IS NULL AND first_seen BETWEEN issued AND deadline),
 percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM delivered-created_at)/3600) FILTER(WHERE ready)
 FROM (SELECT *,covered AND deadline<=now() AS ready FROM milestones) x
 GROUP BY GROUPING SETS ((),(entry))
 HAVING grouping(entry)=1 OR bool_or(ready)
 ORDER BY 1`

// Seven distinct days above the allowance. Absent days are zero usage
// only after confirming that the entire month's closing samples exist.
const allowanceSQL = `WITH monthly AS (
 SELECT owner_id,metric,day>=$1::text::date AS current_month,
 coalesce((array_agg(units ORDER BY units DESC))[7],0) AS seventh,
 max(units) AS peak,sum(units) AS volume,bool_or(unmapped>0) AS uncertain
 FROM operations_daily d JOIN operations_closed_days USING(day)
 CROSS JOIN LATERAL (VALUES ('sites',sites),('targets',targets)) m(metric,units)
 WHERE day>=$3::text::date AND day<$2::text::date
 GROUP BY owner_id,metric,current_month
), ranked AS (
 SELECT *,row_number() OVER(PARTITION BY metric,current_month ORDER BY volume DESC) AS position
 FROM monthly
), coverage AS (
 SELECT count(*)=$1::text::date-$3::text::date AS complete
 FROM operations_closed_days WHERE day>=$3::text::date AND day<$1::text::date
)
SELECT count(*) FILTER(WHERE current_month AND seventh>10),
 CASE WHEN complete THEN count(*) FILTER(WHERE NOT current_month AND seventh>free) END,
 coalesce(sum(volume) FILTER(WHERE current_month AND position<=5),0),
 coalesce(sum(volume) FILTER(WHERE current_month),0),
 metric,free,count(*) FILTER(WHERE current_month),count(*) FILTER(WHERE current_month AND seventh>free),
 count(*) FILTER(WHERE current_month AND seventh>free AND EXISTS(
 SELECT FROM operations_daily p JOIN operations_closed_days USING(day)
 WHERE p.owner_id=u.owner_id AND p.day<$1::text::date)),
 count(*) FILTER(WHERE current_month AND peak>free AND seventh<=free),
 count(*) FILTER(WHERE current_month AND uncertain)
 FROM ranked u CROSS JOIN (VALUES (1),(3),(5)) q(free) CROSS JOIN coverage
 GROUP BY metric,free,complete HAVING bool_or(current_month) ORDER BY metric,free`

// Review the entire month of first observed management only after even
// the last possible joiner has reached day 90. Keep exits in the denominator.
const reviewSQL = `WITH joined AS (
 SELECT owner_id,min(day) AS first_day FROM operations_daily JOIN operations_closed_days USING(day)
 GROUP BY owner_id
), cohorts AS (
 SELECT *,date_trunc('month',first_day::timestamp)::date AS month FROM joined
)
SELECT count(DISTINCT month),count(*),count(d.owner_id),count(*) FILTER(WHERE c.day IS NULL),
 (SELECT count(*) FROM operations_closed_days WHERE day>=$1::text::date-90 AND day<$1::text::date)
 FROM cohorts a LEFT JOIN operations_closed_days c ON c.day=a.first_day+90
 LEFT JOIN operations_daily d ON d.owner_id=a.owner_id AND d.day=c.day
 WHERE (month+interval '1 month')::date+90 <= $1::text::date`

func loadReview(ctx context.Context, tx pgx.Tx, out *Operations) error {
	r := &out.Review
	now := out.AsOf.In(time.FixedZone("CST", 8*3600))
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if err := tx.QueryRow(ctx, reviewSQL, end.Format(time.DateOnly)).Scan(&r.Months, &r.Eligible, &r.Retained, &r.Missing, &r.Days); err != nil {
		return err
	}
	start := end.AddDate(0, 0, -90)
	if out.Start == start.Format(time.DateOnly) && out.End == end.AddDate(0, 0, -1).Format(time.DateOnly) {
		r.Owners, r.Due, r.OnTime = out.Owners, out.Due, out.OnTime
		return nil
	}
	return tx.QueryRow(ctx, operationsPeriod, start, end).Scan(nil, nil, &r.Owners, &r.Due, &r.OnTime, nil)
}

func loadAssessment(ctx context.Context, tx pgx.Tx, out *Operations, start, end time.Time) error {
	if err := loadReview(ctx, tx, out); err != nil {
		return err
	}
	a := &out.Activation
	if err := tx.QueryRow(ctx, "SELECT entry_started_at FROM operations_activation_start").Scan(&a.EntryStartedAt); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, activationSQL, start, end)
	if err != nil {
		return err
	}
	a.Entries = []ActivationEntry{}
	defer rows.Close()
	for rows.Next() {
		var row ActivationEntry
		var pending, unknown int
		var median *float64
		if err := rows.Scan(&row.Entry, &pending, &unknown, &row.Eligible, &row.Issued, &row.Delivered, &row.Verified, &row.RenewalOnly, &median); err != nil {
			return err
		}
		if row.Entry == "all" {
			a.Pending, a.Unknown, a.MedianHours = pending, unknown, median
			a.Eligible, a.Issued, a.Delivered, a.Verified, a.RenewalOnly = row.Eligible, row.Issued, row.Delivered, row.Verified, row.RenewalOnly
		} else {
			a.Entries = append(a.Entries, row)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return loadAllowances(ctx, tx, out)
}

func loadAllowances(ctx context.Context, tx pgx.Tx, out *Operations) error {
	if out.Cost.Covered != out.Cost.Days {
		return nil
	}
	month, err := time.Parse("2006-01", out.Cost.Month)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, allowanceSQL, month.Format(time.DateOnly), month.AddDate(0, 1, 0).Format(time.DateOnly), month.AddDate(0, -1, 0).Format(time.DateOnly))
	if err != nil {
		return err
	}
	out.Allowances, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Allowance])
	return err
}
