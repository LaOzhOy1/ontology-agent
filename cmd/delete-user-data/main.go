// Command delete-user-data reports or deletes one tenant user's data.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"ontofly/internal/usercleanup"
	dbmysql "ontofly/pkg/mysql"
)

func main() {
	dsn := flag.String("mysql-dsn", os.Getenv("ONTOAGENT_MYSQL_DSN"), "MySQL DSN")
	organizationID := flag.String("organization", "", "organization ID")
	userID := flag.String("user", "", "user ID")
	apply := flag.Bool("apply", false, "apply deletion; default is dry-run")
	timeout := flag.Duration("timeout", 2*time.Minute, "overall timeout")
	flag.Parse()
	if *dsn == "" || *organizationID == "" || *userID == "" {
		exitf("mysql DSN, organization, and user are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	db, err := dbmysql.Open(ctx, *dsn)
	if err != nil {
		exitf("%v", err)
	}
	defer db.Close()
	result, err := usercleanup.NewMySQLCleaner(db).Cleanup(
		ctx, *organizationID, *userID, *apply,
	)
	if err != nil {
		exitf("%v", err)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		exitf("encode result: %v", err)
	}
}

func exitf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "user data cleanup failed: "+format+"\n", args...)
	os.Exit(1)
}
