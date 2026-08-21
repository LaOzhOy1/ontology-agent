// Command cleanup-runtime removes expired engine state from MySQL.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"ontofly/internal/runtimecleanup"
	dbmysql "ontofly/pkg/mysql"
)

func main() {
	var (
		dsn = flag.String(
			"mysql-dsn", os.Getenv("ONTOAGENT_MYSQL_DSN"),
			"MySQL DSN (defaults to ONTOAGENT_MYSQL_DSN)",
		)
		dryRun     = flag.Bool("dry-run", true, "report candidates without deleting rows")
		batchSize  = flag.Int("batch-size", 500, "maximum rows deleted per table and batch")
		maxBatches = flag.Int("max-batches", 10, "maximum batches processed per table")
		timeout    = flag.Duration("timeout", 2*time.Minute, "overall cleanup timeout")
		traceDays  = flag.Int("trace-retention-days", envInt("ONTOAGENT_TRACE_RETENTION_DAYS"), "delete Trace events older than this many days; 0 disables")
		auditDays  = flag.Int("audit-retention-days", envInt("ONTOAGENT_AUDIT_RETENTION_DAYS"), "delete Audit events older than this many days; 0 disables")
	)
	flag.Parse()
	if *dsn == "" {
		exitf("ONTOAGENT_MYSQL_DSN or -mysql-dsn is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	db, err := dbmysql.Open(ctx, *dsn)
	if err != nil {
		exitf("%v", err)
	}
	defer db.Close()

	if *traceDays < 0 || *auditDays < 0 {
		exitf("retention days must be non-negative")
	}
	now := time.Now().UTC()
	var traceBefore, auditBefore time.Time
	if *traceDays > 0 {
		traceBefore = now.AddDate(0, 0, -*traceDays)
	}
	if *auditDays > 0 {
		auditBefore = now.AddDate(0, 0, -*auditDays)
	}
	result, err := runtimecleanup.NewMySQLCleaner(db).Cleanup(ctx, runtimecleanup.Options{
		DryRun: *dryRun, BatchSize: *batchSize, MaxBatches: *maxBatches,
		Now: now, TraceBefore: traceBefore, AuditBefore: auditBefore,
	})
	if err != nil {
		exitf("%v", err)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		exitf("encode result: %v", err)
	}
}

func envInt(name string) int {
	raw := os.Getenv(name)
	if raw == "" {
		return 0
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		exitf("%s must be an integer", name)
	}
	return value
}

func exitf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "runtime cleanup failed: "+format+"\n", args...)
	os.Exit(1)
}
