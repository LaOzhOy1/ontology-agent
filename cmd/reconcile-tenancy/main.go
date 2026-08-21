// Command reconcile-tenancy reports persistence counts and tenant anomalies.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"ontofly/internal/reconcile"
	dbmysql "ontofly/pkg/mysql"
)

func main() {
	dsn := flag.String("mysql-dsn", os.Getenv("ONTOAGENT_MYSQL_DSN"), "MySQL DSN")
	timeout := flag.Duration("timeout", 2*time.Minute, "report timeout")
	failOnAnomaly := flag.Bool("fail-on-anomaly", true, "exit non-zero when anomalies exist")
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
	report, err := reconcile.NewMySQLReporter(db).Report(ctx)
	if err != nil {
		exitf("%v", err)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		exitf("encode report: %v", err)
	}
	if *failOnAnomaly && !report.Healthy {
		os.Exit(2)
	}
}

func exitf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "tenancy reconciliation failed: "+format+"\n", args...)
	os.Exit(1)
}
