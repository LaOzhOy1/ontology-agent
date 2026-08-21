//go:build integration

package migration

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"ontofly/pkg/mysql"
	"ontofly/pkg/postgres"
)

func TestConfiguredDatabases(t *testing.T) {
	tests := []struct {
		name    string
		dialect Dialect
		dsn     string
		open    func(context.Context, string) (*sql.DB, error)
	}{
		{name: "mysql", dialect: DialectMySQL, dsn: os.Getenv("ONTOAGENT_MYSQL_DSN"), open: mysql.Open},
		{name: "postgres", dialect: DialectPostgres, dsn: os.Getenv("ONTOAGENT_POSTGRES_DSN"), open: postgres.Open},
	}
	ran := false
	for _, tc := range tests {
		if tc.dsn == "" {
			continue
		}
		ran = true
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			db, err := tc.open(ctx, tc.dsn)
			if err != nil {
				t.Fatalf("open database: %v", err)
			}
			defer db.Close()
			migrations, err := Load("../../migrations", tc.dialect)
			if err != nil {
				t.Fatalf("load migrations: %v", err)
			}
			runner := Runner{DB: db, Dialect: tc.dialect, Migrations: migrations}
			for attempt := 0; attempt < 2; attempt++ {
				statuses, err := runner.Up(ctx)
				if err != nil {
					t.Fatalf("migration attempt %d: %v", attempt+1, err)
				}
				for _, status := range statuses {
					if status.State != StateApplied {
						t.Fatalf("migration status: %+v", status)
					}
				}
			}
		})
	}
	if !ran {
		t.Fatal("ONTOAGENT_MYSQL_DSN or ONTOAGENT_POSTGRES_DSN is required")
	}
}
