package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Interview counts apply to one specific offer, not to the entire funnel.
// Price and support are cents. Conversion and discount are basis points.
type ReviewInput struct {
	Month       string `json:"month"`
	Revision    int    `json:"revision"`
	Offer       string `json:"offer"`
	Benefits    string `json:"benefits"`
	Metric      string `json:"metric"`
	Free        int    `json:"free"`
	Annual      bool   `json:"annual"`
	Price       int    `json:"price"`
	Premium     *int   `json:"premium"`
	Discount    int    `json:"discount"`
	Conversion  int    `json:"conversion"`
	Increment   int    `json:"increment"`
	Interviewed int    `json:"interviewed"`
	Interested  int    `json:"interested"`
	Objection   string `json:"objection"`
	Incidents   string `json:"incidents"`
	Decision    string `json:"decision"`
}

type ReviewSnapshot struct {
	Input  ReviewInput `json:"input"`
	AsOf   time.Time   `json:"asOf"`
	Review PilotReview `json:"review"`
	Cost   MonthlyCost `json:"cost"`
	Usage  *Allowance  `json:"usage"`
}

type ReviewHistory struct {
	Items []ReviewSnapshot `json:"items"`
}

func (s *Store) ReviewHistory(ctx context.Context, offset int) (ReviewHistory, error) {
	var h ReviewHistory
	rows, err := s.pool.Query(ctx, `SELECT snapshot FROM operations_reviews
 ORDER BY month DESC,revision DESC LIMIT 13 OFFSET $1`, offset)
	if err != nil {
		return h, err
	}
	h.Items, err = pgx.CollectRows(rows, pgx.RowTo[ReviewSnapshot])
	return h, err
}

// Refresh evidence on the server. A late writer cannot overwrite another
// review or a previous month's results.
func (s *Store) RecordReview(ctx context.Context, in ReviewInput) (bool, error) {
	var saved bool
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var o Operations
		if err := tx.QueryRow(ctx, "SELECT now()").Scan(&o.AsOf); err != nil {
			return err
		}
		now := o.AsOf.In(time.FixedZone("CST", 8*3600))
		end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		if end.AddDate(0, -1, 0).Format("2006-01") != in.Month {
			return nil
		}
		if err := loadMonthlyCost(ctx, tx, &o.Cost, end); err != nil {
			return err
		}
		if err := loadReview(ctx, tx, &o); err != nil {
			return err
		}
		if err := loadAllowances(ctx, tx, &o); err != nil {
			return err
		}
		in.Revision++
		snap := ReviewSnapshot{Input: in, AsOf: o.AsOf, Cost: o.Cost, Review: o.Review}
		for _, a := range o.Allowances {
			if in.Metric == "addon" {
				snap.Usage = &Allowance{Metric: "addon", Accounts: a.Accounts, Candidates: a.Accounts}
				break
			}
			if a.Metric == in.Metric && a.Free == in.Free {
				snap.Usage = &a
				break
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO operations_reviews(month,revision,snapshot)
 SELECT $1::text::date,$2::integer,$3::jsonb
 WHERE $2::integer=1+coalesce((SELECT max(revision) FROM operations_reviews WHERE month=$1::text::date),0)
 ON CONFLICT DO NOTHING`, in.Month+"-01", in.Revision, snap)
		saved = tag.RowsAffected() == 1
		return err
	})
	return saved, err
}
