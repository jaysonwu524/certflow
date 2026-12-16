package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func validReview(c store.ReviewInput) bool {
	if _, err := time.Parse("2006-01", c.Month); err != nil {
		return false
	}
	if c.Revision < 0 || c.Revision > 2147483646 || c.Offer == "" || utf8.RuneCountInString(c.Offer) > 40 ||
		c.Benefits == "" || utf8.RuneCountInString(c.Benefits) > 160 {
		return false
	}
	if c.Metric == "addon" {
		if c.Free != 0 || c.Premium != nil {
			return false
		}
	} else if !slices.Contains([]string{"sites", "targets"}, c.Metric) || !slices.Contains([]int{1, 3, 5}, c.Free) {
		return false
	}
	if c.Price <= 0 || c.Price > 99999999 || c.Increment < 0 || c.Increment > 99999999 ||
		(c.Premium != nil && (*c.Premium < c.Price || *c.Premium > 99999999)) ||
		c.Discount < 0 || c.Discount >= 10000 || (!c.Annual && c.Discount != 0) || c.Conversion < 0 || c.Conversion > 10000 {
		return false
	}
	if c.Interviewed < 0 || c.Interviewed > 1000000 || c.Interested < 0 || c.Interested > c.Interviewed {
		return false
	}
	if (c.Interested == c.Interviewed) != (c.Objection == "none") {
		return false
	}
	return slices.Contains([]string{"none", "price", "benefits", "trust", "need", "unknown"}, c.Objection) &&
		slices.Contains([]string{"unknown", "clear", "open"}, c.Incidents) &&
		slices.Contains([]string{"observe", "revise", "discuss"}, c.Decision)
}

func (s *Server) operationReviews(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !requireAdmin(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if r.Method == http.MethodGet {
		offset := 0
		if value := r.URL.Query().Get("offset"); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 || n > 1000000 {
				writeError(w, 400, "invalid_offset", "Invalid offset.")
				return
			}
			offset = n
		}
		h, err := s.store.ReviewHistory(ctx, offset)
		if err != nil {
			writeError(w, 503, "reviews_unavailable", "Cannot read reviews.")
			return
		}
		writeJSON(w, 200, h)
		return
	}
	var input store.ReviewInput
	if !decodeBody(w, r, &input) {
		return
	}
	input.Offer = strings.TrimSpace(input.Offer)
	input.Benefits = strings.TrimSpace(input.Benefits)
	if !validReview(input) {
		writeError(w, 422, "invalid_review", "Check offer details and interview counts.")
		return
	}
	ok, err := s.store.RecordReview(ctx, input)
	var pg *pgconn.PgError
	if (errors.As(err, &pg) && pg.Code == "40001") || (err == nil && !ok) {
		writeError(w, 409, "stale_review", "Review or month changed. Refresh and retry.")
		return
	}
	if err != nil {
		writeError(w, 503, "reviews_unavailable", "Cannot save review.")
		return
	}
	w.WriteHeader(204)
}
