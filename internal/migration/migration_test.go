package migration

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadFSOrdersAndParsesMigrations(t *testing.T) {
	files := fstest.MapFS{
		"mysql/000002_second_change.up.sql": {
			Data: []byte(`
-- +ontofly StatementBegin
ALTER TABLE demo ADD COLUMN name VARCHAR(64)
-- +ontofly StatementEnd
`),
		},
		"mysql/000001_first_change.up.sql": {
			Data: []byte(`
-- +ontofly StatementBegin
CREATE TABLE demo (id BIGINT PRIMARY KEY)
-- +ontofly StatementEnd
-- +ontofly StatementBegin
CREATE INDEX idx_demo_id ON demo(id)
-- +ontofly StatementEnd
`),
		},
		"mysql/README.md": {Data: []byte("ignored")},
	}

	migrations, err := LoadFS(files, DialectMySQL)
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if len(migrations) != 2 {
		t.Fatalf("migration count = %d", len(migrations))
	}
	if migrations[0].Version != 1 || migrations[0].Name != "first change" {
		t.Fatalf("unexpected first migration: %+v", migrations[0])
	}
	if len(migrations[0].Statements) != 2 {
		t.Fatalf("statement count = %d", len(migrations[0].Statements))
	}
	if len(migrations[0].Checksum) != 64 {
		t.Fatalf("checksum = %q", migrations[0].Checksum)
	}
}

func TestLoadFSRejectsDuplicateVersion(t *testing.T) {
	files := fstest.MapFS{
		"postgres/000001_first.up.sql":  {Data: baselineMigration()},
		"postgres/000001_second.up.sql": {Data: baselineMigration()},
	}
	_, err := LoadFS(files, DialectPostgres)
	if err == nil || !strings.Contains(err.Error(), "duplicate migration version") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseStatementsRejectsUnwrappedSQL(t *testing.T) {
	_, err := parseStatements("CREATE TABLE demo (id BIGINT)")
	if err == nil || !strings.Contains(err.Error(), "must be wrapped") {
		t.Fatalf("error = %v", err)
	}
}

func TestValidateAppliedDetectsDirtyAndChecksumMismatch(t *testing.T) {
	migrations := []Migration{{Version: 1, Name: "baseline", Checksum: "expected"}}
	if err := validateApplied(migrations, map[uint64]appliedMigration{
		1: {Version: 1, Name: "baseline", Checksum: "expected", Dirty: true},
	}); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Fatalf("dirty error = %v", err)
	}
	if err := validateApplied(migrations, map[uint64]appliedMigration{
		1: {Version: 1, Name: "baseline", Checksum: "different"},
	}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("checksum error = %v", err)
	}
}

func baselineMigration() []byte {
	return []byte(`
-- +ontofly StatementBegin
SELECT 1
-- +ontofly StatementEnd
`)
}
