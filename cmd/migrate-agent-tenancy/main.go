// Command migrate-agent-tenancy audits and backfills legacy Agent ownership.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"ontofly/internal/agentdsl/tenancymigration"
	"ontofly/pkg/mysql"
)

func main() {
	var (
		dsn = flag.String(
			"mysql-dsn",
			os.Getenv("ONTOAGENT_MYSQL_DSN"),
			"MySQL DSN",
		)
		mappingPath = flag.String("mapping", "", "owner mapping JSON path")
		systemKeys  = flag.String(
			"system-agents",
			"agent-builder,default-data-query-agent",
			"comma-separated system Agent keys",
		)
		apply   = flag.Bool("apply", false, "apply the audited backfill")
		timeout = flag.Duration("timeout", 2*time.Minute, "overall timeout")
	)
	flag.Parse()
	if strings.TrimSpace(*dsn) == "" {
		exitf("ONTOAGENT_MYSQL_DSN or -mysql-dsn is required")
	}
	mappings, err := readMappings(*mappingPath)
	if err != nil {
		exitf("%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	db, err := mysql.Open(ctx, *dsn)
	if err != nil {
		exitf("open MySQL: %v", err)
	}
	defer db.Close()

	keys := strings.Split(*systemKeys, ",")
	var report tenancymigration.Report
	if *apply {
		report, err = tenancymigration.Apply(ctx, db, keys, mappings)
	} else {
		report, err = tenancymigration.Inspect(ctx, db, keys, mappings)
	}
	printReport(report, *apply)
	if err != nil {
		exitf("%v", err)
	}
	if !report.Ready() {
		exitf("dry-run failed; resolve every conflict and unmapped Agent before --apply")
	}
}

func readMappings(path string) ([]tenancymigration.OwnerMapping, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read mapping: %w", err)
	}
	var file tenancymigration.MappingFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("decode mapping: %w", err)
	}
	return file.Agents, nil
}

func printReport(report tenancymigration.Report, applied bool) {
	mode := "dry-run"
	if applied {
		mode = "apply"
	}
	fmt.Printf(
		"agent tenancy %s: agents=%d unresolved=%d conflicts=%d unknown_system_seeds=%d\n",
		mode,
		len(report.Agents),
		len(report.Unresolved),
		len(report.Conflicts),
		len(report.UnknownSystemSeeds),
	)
	for _, agent := range report.Agents {
		fmt.Printf(
			"  %-32s %-10s draft=%d published=%d archived=%d\n",
			agent.AgentKey,
			agent.Disposition,
			agent.Drafts,
			agent.Published,
			agent.Archived,
		)
	}
	for _, key := range report.UnknownSystemSeeds {
		fmt.Printf("  warning: configured system Agent %q was not found\n", key)
	}
	for _, key := range report.Unresolved {
		fmt.Printf("  unresolved: Agent %q requires an owner mapping\n", key)
	}
	for _, conflict := range report.Conflicts {
		fmt.Printf("  conflict: %s\n", conflict)
	}
}

func exitf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "agent tenancy migration failed: "+format+"\n", args...)
	os.Exit(1)
}
