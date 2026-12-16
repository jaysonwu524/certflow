package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Compare against the snapshot just written, under the sampler lock. Never
// infer an intraday transition from an older daily closing balance.
const sampleMembership = `WITH prior AS (
 SELECT last_sample FROM operations_sampling ORDER BY day DESC LIMIT 1
), coverage AS (
 INSERT INTO operations_sampling(day,last_sample,continuous)
 SELECT $1,now(),coalesce((SELECT now()-last_sample <= interval '15 minutes' FROM prior),false)
 ON CONFLICT(day) DO UPDATE SET last_sample=excluded.last_sample,
 continuous=operations_sampling.continuous AND excluded.continuous
 RETURNING continuous
), previous AS (
 SELECT DISTINCT ON (owner_id) owner_id,change,observed_at
 FROM operations_membership ORDER BY owner_id,observed_at DESC
), current_owners AS (
 SELECT owner_id FROM operations_daily WHERE day=$1
)
INSERT INTO operations_membership(owner_id,observed_at,change,same_day)
SELECT owner_id,now(),
 CASE WHEN c.owner_id IS NULL THEN
     CASE WHEN EXISTS(SELECT FROM operations_exclusions x WHERE x.owner_id=p.owner_id)
          THEN 'excluded' ELSE 'left' END
 WHEN NOT EXISTS(SELECT FROM prior) OR p.change='excluded' THEN 'baseline'
 WHEN p.change='left' THEN 'returned' ELSE 'first' END,
 coalesce(p.change='left' AND (p.observed_at AT TIME ZONE 'Asia/Shanghai')::date=$1,false)
FROM previous p FULL JOIN current_owners c USING(owner_id)
WHERE (c.owner_id IS NOT NULL) IS DISTINCT FROM coalesce(p.change IN ('baseline','first','returned'),false)`

type MembershipDay struct {
	Day      string `json:"day"`
	Complete bool   `json:"complete"`
	First    int    `json:"first"`
	Left     int    `json:"left"`
	Returned int    `json:"returned"`
	SameDay  int    `json:"sameDay"`
}

func membershipHistory(ctx context.Context, tx pgx.Tx, start, end string) ([]MembershipDay, error) {
	rows, err := tx.Query(ctx, `SELECT s.day::text,s.continuous AND d.day IS NOT NULL,
 count(*) FILTER(WHERE m.change='first'),count(*) FILTER(WHERE m.change='left'),
 count(*) FILTER(WHERE m.change='returned'),count(*) FILTER(WHERE m.same_day)
 FROM operations_sampling s LEFT JOIN operations_closed_days d USING(day)
 LEFT JOIN operations_membership m ON m.observed_at>=s.day::timestamp AT TIME ZONE 'Asia/Shanghai'
 AND m.observed_at<(s.day+1)::timestamp AT TIME ZONE 'Asia/Shanghai'
 AND NOT EXISTS(SELECT FROM operations_exclusions x WHERE x.owner_id=m.owner_id)
 WHERE s.day BETWEEN $1::text::date AND $2::text::date
 GROUP BY s.day,d.day ORDER BY s.day DESC`, start, end)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[MembershipDay])
}
