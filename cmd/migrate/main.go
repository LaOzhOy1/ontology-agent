// Command migrate applies and inspects OntoFly versioned SQL migrations.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"ontofly/internal/migration"
	"ontofly/pkg/mysql"
	"ontofly/pkg/postgres"
)

func main() {
	var (
		command     = flag.String("command", "status", "migration command: up or status")
		database    = flag.String("database", "all", "database: mysql, postgres, or all")
		root        = flag.String("dir", "migrations", "migration root directory")
		mysqlDSN    = flag.String("mysql-dsn", os.Getenv("ONTOAGENT_MYSQL_DSN"), "MySQL DSN")
		postgresDSN = flag.String("postgres-dsn", os.Getenv("ONTOAGENT_POSTGRES_DSN"), "PostgreSQL DSN")
		timeout     = flag.Duration("timeout", 2*time.Minute, "overall migration timeout")
	)
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	targets, err := selectedTargets(*database, *mysqlDSN, *postgresDSN)
	if err != nil {
		exitf("%v", err)
	}
	for _, target := range targets {
		if err := run(ctx, target, strings.ToLower(strings.TrimSpace(*command)), *root); err != nil {
			exitf("%s: %v", target.dialect, err)
		}
	}
}

type target struct {
	dialect migration.Dialect
	dsn     string
	open    func(context.Context, string) (*sql.DB, error)
}

func selectedTargets(database, mysqlDSN, postgresDSN string) ([]target, error) {
	mysqlTarget := target{dialect: migration.DialectMySQL, dsn: mysqlDSN, open: mysql.Open}
	postgresTarget := target{dialect: migration.DialectPostgres, dsn: postgresDSN, open: postgres.Open}
	switch strings.ToLower(strings.TrimSpace(database)) {
	case "mysql":
		if mysqlDSN == "" {
			return nil, fmt.Errorf("ONTOAGENT_MYSQL_DSN or -mysql-dsn is required")
		}
		return []target{mysqlTarget}, nil
	case "postgres":
		if postgresDSN == "" {
			return nil, fmt.Errorf("ONTOAGENT_POSTGRES_DSN or -postgres-dsn is required")
		}
		return []target{postgresTarget}, nil
	case "all":
		targets := make([]target, 0, 2)
		if mysqlDSN != "" {
			targets = append(targets, mysqlTarget)
		}
		if postgresDSN != "" {
			targets = append(targets, postgresTarget)
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("at least one database DSN is required")
		}
		return targets, nil
	default:
		return nil, fmt.Errorf("unsupported database %q", database)
	}
}

func run(ctx context.Context, target target, command, root string) error {
	db, err := target.open(ctx, target.dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	migrations, err := migration.Load(root, target.dialect)
	if err != nil {
		return err
	}
	runner := migration.Runner{DB: db, Dialect: target.dialect, Migrations: migrations}
	var statuses []migration.Status
	switch command {
	case "up":
		statuses, err = runner.Up(ctx)
	case "status":
		statuses, err = runner.Status(ctx)
	default:
		return fmt.Errorf("unsupported command %q", command)
	}
	if err != nil {
		return err
	}
	fmt.Printf("%s migrations:\n", target.dialect)
	for _, status := range statuses {
		fmt.Printf("  %06d  %-20s  %s\n", status.Version, status.State, status.Name)
	}
	return nil
}

func exitf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "migration failed: "+format+"\n", args...)
	os.Exit(1)
}
