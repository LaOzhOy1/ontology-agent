// Package runtimecleanup removes expired workflow runtime data without
// touching durable user-visible conversation history.
package runtimecleanup

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	defaultBatchSize  = 500
	defaultMaxBatches = 10
	maxBatchSize      = 5000
	maxBatches        = 1000
)

// Options controls one bounded cleanup pass.
type Options struct {
	DryRun      bool
	BatchSize   int
	MaxBatches  int
	Now         time.Time
	TraceBefore time.Time
	AuditBefore time.Time
}

// TableResult reports cleanup work for one runtime table.
type TableResult struct {
	Table      string `json:"table"`
	Candidates int64  `json:"candidates"`
	Deleted    int64  `json:"deleted"`
}

// Result reports one complete cleanup pass.
type Result struct {
	DryRun     bool          `json:"dry_run"`
	Cutoff     time.Time     `json:"cutoff"`
	BatchSize  int           `json:"batch_size"`
	MaxBatches int           `json:"max_batches"`
	Tables     []TableResult `json:"tables"`
	DurationMS int64         `json:"duration_ms"`
}

// MySQLCleaner removes only expirable engine state. Durable Chat and Builder
// content is intentionally absent from this table list.
type MySQLCleaner struct {
	db *sql.DB
}

func NewMySQLCleaner(db *sql.DB) *MySQLCleaner {
	return &MySQLCleaner{db: db}
}

func (c *MySQLCleaner) Cleanup(ctx context.Context, options Options) (Result, error) {
	options = normalizeOptions(options)
	startedAt := time.Now()
	result := Result{
		DryRun: options.DryRun, Cutoff: options.Now,
		BatchSize: options.BatchSize, MaxBatches: options.MaxBatches,
		Tables: make([]TableResult, 0, len(cleanupTables)),
	}
	rowLimit := int64(options.BatchSize) * int64(options.MaxBatches)
	for _, table := range cleanupTables {
		candidates, err := c.countCandidates(ctx, table, options.Now, rowLimit)
		if err != nil {
			return Result{}, err
		}
		tableResult := TableResult{Table: table, Candidates: candidates}
		if !options.DryRun {
			deleted, err := c.deleteBatches(ctx, table, options)
			if err != nil {
				return Result{}, err
			}
			tableResult.Deleted = deleted
		}
		result.Tables = append(result.Tables, tableResult)
	}
	for _, retention := range []struct {
		table  string
		column string
		before time.Time
	}{
		{table: "trace_events", column: "created_at", before: options.TraceBefore},
		{table: "audit_events", column: "created_at", before: options.AuditBefore},
	} {
		if retention.before.IsZero() {
			continue
		}
		tableResult, err := c.cleanupRetentionTable(ctx, retention.table, retention.column, retention.before, options)
		if err != nil {
			return Result{}, err
		}
		result.Tables = append(result.Tables, tableResult)
	}
	result.DurationMS = time.Since(startedAt).Milliseconds()
	return result, nil
}

func (c *MySQLCleaner) cleanupRetentionTable(
	ctx context.Context,
	table, column string,
	before time.Time,
	options Options,
) (TableResult, error) {
	rowLimit := int64(options.BatchSize) * int64(options.MaxBatches)
	countQuery := fmt.Sprintf(`
SELECT COUNT(*) FROM (
	SELECT 1 FROM %s WHERE %s < ? ORDER BY %s LIMIT ?
) AS candidates`, table, column, column)
	var candidates int64
	if err := c.db.QueryRowContext(ctx, countQuery, before.UTC(), rowLimit).Scan(&candidates); err != nil {
		return TableResult{}, fmt.Errorf("count retained %s: %w", table, err)
	}
	result := TableResult{Table: table, Candidates: candidates}
	if options.DryRun {
		return result, nil
	}
	deleteQuery := fmt.Sprintf(
		"DELETE FROM %s WHERE %s < ? ORDER BY %s LIMIT ?",
		table, column, column,
	)
	for range options.MaxBatches {
		dbResult, err := c.db.ExecContext(ctx, deleteQuery, before.UTC(), options.BatchSize)
		if err != nil {
			return TableResult{}, fmt.Errorf("delete retained %s: %w", table, err)
		}
		rows, err := dbResult.RowsAffected()
		if err != nil {
			return TableResult{}, fmt.Errorf("count deleted retained %s: %w", table, err)
		}
		result.Deleted += rows
		if rows < int64(options.BatchSize) {
			break
		}
	}
	return result, nil
}

var cleanupTables = []string{
	"session_messages",
	"chat_variables",
	"run_snapshots",
}

func (c *MySQLCleaner) countCandidates(
	ctx context.Context,
	table string,
	cutoff time.Time,
	limit int64,
) (int64, error) {
	query := fmt.Sprintf(`
SELECT COUNT(*)
FROM (
	SELECT 1
	FROM %s
	WHERE expires_at IS NOT NULL AND expires_at <= ?
	ORDER BY expires_at
	LIMIT ?
) AS candidates`, table)
	var count int64
	if err := c.db.QueryRowContext(ctx, query, cutoff, limit).Scan(&count); err != nil {
		return 0, fmt.Errorf("count expired %s: %w", table, err)
	}
	return count, nil
}

func (c *MySQLCleaner) deleteBatches(
	ctx context.Context,
	table string,
	options Options,
) (int64, error) {
	query := fmt.Sprintf(`
DELETE FROM %s
WHERE expires_at IS NOT NULL AND expires_at <= ?
ORDER BY expires_at
LIMIT ?`, table)
	var deleted int64
	for range options.MaxBatches {
		result, err := c.db.ExecContext(ctx, query, options.Now, options.BatchSize)
		if err != nil {
			return deleted, fmt.Errorf("delete expired %s: %w", table, err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return deleted, fmt.Errorf("count deleted %s: %w", table, err)
		}
		deleted += rows
		if rows < int64(options.BatchSize) {
			break
		}
	}
	return deleted, nil
}

func normalizeOptions(options Options) Options {
	if options.BatchSize < 1 {
		options.BatchSize = defaultBatchSize
	}
	if options.BatchSize > maxBatchSize {
		options.BatchSize = maxBatchSize
	}
	if options.MaxBatches < 1 {
		options.MaxBatches = defaultMaxBatches
	}
	if options.MaxBatches > maxBatches {
		options.MaxBatches = maxBatches
	}
	if options.Now.IsZero() {
		options.Now = time.Now().UTC()
	} else {
		options.Now = options.Now.UTC()
	}
	if !options.TraceBefore.IsZero() {
		options.TraceBefore = options.TraceBefore.UTC()
	}
	if !options.AuditBefore.IsZero() {
		options.AuditBefore = options.AuditBefore.UTC()
	}
	return options
}
