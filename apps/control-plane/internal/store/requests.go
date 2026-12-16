package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/domain"
)

var ErrCertificateNameExists = errors.New("certificate name already exists")
var ErrRequestConflict = errors.New("request ID already used with different parameters")

// Reserve the key in the issuance transaction. Concurrent retries wait for
// the first commit, and a failed transaction releases its reservation.
func reserveRequest(ctx context.Context, tx pgx.Tx, input domain.CreateCertificateInput, certID string) (string, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	result, err := tx.Exec(ctx, `INSERT INTO certificate_requests(owner_id,request_id,digest,certificate_id)
 VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, actorID(ctx), input.RequestID, digest[:], certID)
	if err != nil || result.RowsAffected() == 1 {
		return "", err
	}
	var prior string
	err = tx.QueryRow(ctx, `SELECT certificate_id FROM certificate_requests WHERE owner_id=$1 AND request_id=$2 AND digest=$3`, actorID(ctx), input.RequestID, digest[:]).Scan(&prior)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrRequestConflict
	}
	return prior, err
}
