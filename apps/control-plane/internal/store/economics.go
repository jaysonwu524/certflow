package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Cohort struct {
	Week     string `json:"week"`
	Horizon  int    `json:"horizon"`
	Eligible int    `json:"eligible"`
	Missing  int    `json:"missing"`
	Retained int    `json:"retained"`
}

type UsageBand struct {
	Metric   string `json:"metric"`
	Band     string `json:"band"`
	Accounts int    `json:"accounts"`
	Units    int    `json:"units"`
}

type Growth struct {
	First           int `json:"first"`
	Returned        int `json:"returned"`
	Lost            int `json:"lost"`
	AddedSites      int `json:"addedSites"`
	LostSites       int `json:"lostSites"`
	ExistingSites   int `json:"existingSites"`
	ExistingTargets int `json:"existingTargets"`
	Expanding       int `json:"expanding"`
}

// Empty sources preserve the distinction between legacy amounts and
// amounts that an operator has checked against a record.
type CostSources struct {
	Fixed    string `json:"fixed"`
	Variable string `json:"variable"`
	Minutes  string `json:"minutes"`
	Hourly   string `json:"hourly"`
}

type CostInput struct {
	Sources  CostSources `json:"sources"`
	Month    string      `json:"month"`
	Revision int         `json:"revision"`
	Fixed    *int64      `json:"fixed"`
	Variable *int64      `json:"variable"`
	Minutes  *int64      `json:"minutes"`
	Hourly   *int64      `json:"hourly"`
}

func (c CostInput) ValidSources() bool {
	valid := func(amount *int64, source, record string) bool {
		return source == "" || (amount != nil && (source == record || source == "estimate"))
	}
	return valid(c.Fixed, c.Sources.Fixed, "bill") && valid(c.Variable, c.Sources.Variable, "bill") &&
		valid(c.Minutes, c.Sources.Minutes, "timesheet") && valid(c.Hourly, c.Sources.Hourly, "rate")
}

type MonthlyCost struct {
	CostInput
	Days        int    `json:"days"`
	Covered     int    `json:"covered"`
	AccountDays int64  `json:"accountDays"`
	Total       *int64 `json:"total"`
	PerAccount  *int64 `json:"perAccount"`
}

// Use historical membership, including owners who subsequently left.
// Group on the week of first observation, but check the exact anniversary.
const retentionSQL = `WITH first_seen AS (
 SELECT owner_id,min(day) AS first_day FROM operations_daily JOIN operations_closed_days USING(day)
 WHERE day<=$2::text::date GROUP BY owner_id
), due AS (
 SELECT owner_id,first_day+h AS day,h,date_trunc('week',first_day::timestamp)::date AS week
 FROM first_seen CROSS JOIN (VALUES(30),(90)) horizons(h)
 WHERE first_day+h BETWEEN $1::text::date AND $2::text::date
), cohorts AS (
 SELECT week,h,count(*) AS eligible,count(*) FILTER(WHERE c.day IS NULL) AS missing,
 count(d.owner_id) AS retained FROM due x LEFT JOIN operations_closed_days c USING(day)
 LEFT JOIN operations_daily d ON d.day=c.day AND d.owner_id=x.owner_id GROUP BY week,h
)
SELECT CASE WHEN eligible<5 THEN 'other' ELSE week::text END AS label,h,sum(eligible),sum(missing),sum(retained)
 FROM cohorts GROUP BY label,h ORDER BY h,label DESC`

const growthSQL = `WITH previous AS (
 SELECT * FROM operations_daily WHERE day=$1::text::date-1
), current_usage AS (
 SELECT * FROM operations_daily WHERE day=$2::text::date
), changes AS (
 SELECT p.owner_id IS NULL AS added,n.owner_id IS NULL AS lost,n.sites,p.sites AS old_sites,
 n.targets-p.targets AS delta,
 p.owner_id IS NULL AND EXISTS(SELECT FROM operations_daily x JOIN operations_closed_days USING(day)
 WHERE x.owner_id=n.owner_id AND x.day<$1::text::date-1) AS returning_owner
 FROM previous p FULL JOIN current_usage n USING(owner_id)
)
SELECT count(*) FILTER(WHERE added AND NOT returning_owner),count(*) FILTER(WHERE returning_owner),
 count(*) FILTER(WHERE lost),coalesce(sum(sites) FILTER(WHERE added),0),
 coalesce(sum(old_sites) FILTER(WHERE lost),0),coalesce(sum(sites-old_sites),0),coalesce(sum(delta),0),
 count(*) FILTER(WHERE sites>old_sites) FROM changes`

const distributionSQL = `WITH counts AS (
 SELECT metric,CASE WHEN units<=1 THEN units::text WHEN units<=5 THEN '2–5'
 WHEN units<=10 THEN '6–10' ELSE '11+' END AS band,count(*) AS accounts,sum(units) AS units
 FROM operations_daily CROSS JOIN LATERAL (VALUES ('sites',sites),('targets',targets)) x(metric,units)
 WHERE day=$1::text::date GROUP BY metric,band
)
SELECT metric, CASE WHEN accounts<5 THEN 'other' ELSE band END AS label,
 sum(accounts),sum(units) FROM counts GROUP BY metric,label ORDER BY metric,label`

func loadEconomics(ctx context.Context, tx pgx.Tx, out *Operations, end time.Time) error {
	rows, err := tx.Query(ctx, retentionSQL, out.Start, out.End)
	if err != nil {
		return err
	}
	out.Cohorts, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Cohort])
	if err != nil {
		return err
	}
	if out.Days[len(out.Days)-1].Managed != nil {
		rows, err = tx.Query(ctx, distributionSQL, out.End)
		if err != nil {
			return err
		}
		out.Distribution, err = pgx.CollectRows(rows, pgx.RowToStructByPos[UsageBand])
		if err != nil {
			return err
		}
	}
	if out.Days[0].Managed != nil && out.Days[len(out.Days)-1].Managed != nil {
		g := new(Growth)
		err = tx.QueryRow(ctx, growthSQL, out.Start, out.End).Scan(&g.First, &g.Returned, &g.Lost, &g.AddedSites, &g.LostSites, &g.ExistingSites, &g.ExistingTargets, &g.Expanding)
		if err != nil {
			return err
		}
		out.Growth = g
	}
	// Costs always use the last closed calendar month, including on rolling reports.
	return loadMonthlyCost(ctx, tx, &out.Cost, end)
}

func loadMonthlyCost(ctx context.Context, tx pgx.Tx, c *MonthlyCost, end time.Time) error {
	start := end.AddDate(0, -1, 0)
	c.Month = start.Format("2006-01")
	c.Days = end.AddDate(0, 0, -1).Day()
	err := tx.QueryRow(ctx, `SELECT count(DISTINCT c.day),count(d.owner_id)
 FROM operations_closed_days c LEFT JOIN operations_daily d USING(day)
 WHERE c.day>=$1::text::date AND c.day<$2::text::date`, start.Format(time.DateOnly), end.Format(time.DateOnly)).Scan(&c.Covered, &c.AccountDays)
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `SELECT revision,fixed,variable,minutes,hourly,sources FROM operations_costs WHERE month=$1::text::date`, start.Format(time.DateOnly)).Scan(&c.Revision, &c.Fixed, &c.Variable, &c.Minutes, &c.Hourly, &c.Sources)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if c.Fixed != nil && c.Variable != nil && c.Minutes != nil && c.Hourly != nil {
		total := *c.Fixed + *c.Variable + (*c.Minutes**c.Hourly+30)/60
		c.Total = &total
		if c.Covered == c.Days && c.AccountDays > 0 {
			share := (total*int64(c.Days) + c.AccountDays/2) / c.AccountDays
			c.PerAccount = &share
		}
	}
	return nil
}

// Optimistic concurrency also prevents two initial entries overwriting each other.
func (s *Store) SaveOperationsCost(ctx context.Context, c CostInput) (bool, error) {
	args := []any{c.Month + "-01", c.Fixed, c.Variable, c.Minutes, c.Hourly, c.Sources}
	stmt := `INSERT INTO operations_costs(month,fixed,variable,minutes,hourly,sources)
 VALUES($1::text::date,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`
	if c.Revision > 0 {
		stmt = `UPDATE operations_costs SET fixed=$2,variable=$3,minutes=$4,hourly=$5,sources=$6,revision=revision+1,updated_at=now()
 WHERE month=$1::text::date AND revision=$7`
		args = append(args, c.Revision)
	}
	tag, err := s.pool.Exec(ctx, stmt, args...)
	return tag.RowsAffected() == 1, err
}
