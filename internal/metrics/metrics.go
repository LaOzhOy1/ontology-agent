// Package metrics exposes low-cardinality production metrics without adding a
// third-party metrics runtime.
package metrics

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sync/atomic"
)

var (
	idempotencyHits atomic.Uint64
	authDenials     atomic.Uint64
	staleRecoveries atomic.Uint64
	quotaDenials    atomic.Uint64
)

func IncIdempotencyHit() { idempotencyHits.Add(1) }
func IncAuthDenial()     { authDenials.Add(1) }
func AddStaleRecoveries(count int64) {
	if count > 0 {
		staleRecoveries.Add(uint64(count))
	}
}
func IncQuotaDenial() { quotaDenials.Add(1) }

type Handler struct {
	db *sql.DB
}

func NewHandler(db *sql.DB) *Handler {
	return &Handler{db: db}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var stats runStats
	if h.db != nil {
		var err error
		stats, err = loadRunStats(r.Context(), h.db)
		if err != nil {
			http.Error(w, "metrics query failed", http.StatusServiceUnavailable)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	writeCounter(w, "ontofly_idempotency_hits_total", idempotencyHits.Load())
	writeCounter(w, "ontofly_auth_denials_total", authDenials.Load())
	writeCounter(w, "ontofly_stale_run_recoveries_total", staleRecoveries.Load())
	writeCounter(w, "ontofly_quota_denials_total", quotaDenials.Load())
	if h.db == nil {
		return
	}
	writeGauge(w, "ontofly_runs_active", stats.Active)
	writeGauge(w, "ontofly_runs_running", stats.Running)
	writeGauge(w, "ontofly_runs_waiting_human", stats.WaitingHuman)
	writeGauge(w, "ontofly_runs_failures_total", stats.Failures)
	writeGauge(w, "ontofly_run_duration_seconds_count", stats.DurationCount)
	_, _ = fmt.Fprintf(w, "ontofly_run_duration_seconds_sum %.6f\n", stats.DurationSeconds)
}

type runStats struct {
	Active          int64
	Running         int64
	WaitingHuman    int64
	Failures        int64
	DurationCount   int64
	DurationSeconds float64
}

func loadRunStats(ctx context.Context, db *sql.DB) (runStats, error) {
	var stats runStats
	err := db.QueryRowContext(ctx, `
SELECT
	COALESCE(SUM(status IN ('queued', 'running', 'waiting_human')), 0),
	COALESCE(SUM(status = 'running'), 0),
	COALESCE(SUM(status = 'waiting_human'), 0),
	COALESCE(SUM(status = 'failed'), 0),
	COALESCE(SUM(completed_at IS NOT NULL AND started_at IS NOT NULL), 0),
	COALESCE(SUM(
		CASE WHEN completed_at IS NOT NULL AND started_at IS NOT NULL
		THEN TIMESTAMPDIFF(MICROSECOND, started_at, completed_at) / 1000000
		ELSE 0 END
	), 0)
FROM conversation_runs`).Scan(
		&stats.Active, &stats.Running, &stats.WaitingHuman, &stats.Failures,
		&stats.DurationCount, &stats.DurationSeconds,
	)
	return stats, err
}

func writeCounter(w http.ResponseWriter, name string, value uint64) {
	_, _ = fmt.Fprintf(w, "%s %d\n", name, value)
}

func writeGauge(w http.ResponseWriter, name string, value int64) {
	_, _ = fmt.Fprintf(w, "%s %d\n", name, value)
}
