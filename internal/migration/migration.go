// Package migration applies versioned SQL files with checksums, dirty-state
// detection, and a database-scoped execution lock.
package migration

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Dialect string

const (
	DialectMySQL    Dialect = "mysql"
	DialectPostgres Dialect = "postgres"

	statementBegin = "-- +ontofly StatementBegin"
	statementEnd   = "-- +ontofly StatementEnd"
)

var migrationFilePattern = regexp.MustCompile(`^([0-9]+)_([a-zA-Z0-9_-]+)\.up\.sql$`)

// Migration is one immutable, versioned SQL change.
type Migration struct {
	Version    uint64
	Name       string
	Path       string
	Checksum   string
	Statements []string
}

// State describes the database state of one migration.
type State string

const (
	StatePending          State = "pending"
	StateApplied          State = "applied"
	StateDirty            State = "dirty"
	StateChecksumMismatch State = "checksum_mismatch"
	StateMissingFile      State = "missing_file"
)

// Status is one migration's current state.
type Status struct {
	Version  uint64
	Name     string
	State    State
	Checksum string
}

// Runner applies migrations to one database.
type Runner struct {
	DB         *sql.DB
	Dialect    Dialect
	Migrations []Migration
	LockWait   time.Duration
}

type appliedMigration struct {
	Version  uint64
	Name     string
	Checksum string
	Dirty    bool
}

// Load reads migrations/{dialect} from root.
func Load(root string, dialect Dialect) ([]Migration, error) {
	return LoadFS(osDirFS(root), dialect)
}

// LoadFS reads migrations from an fs.FS. It is exported for deterministic
// tests and tooling that embeds migration files.
func LoadFS(files fs.FS, dialect Dialect) ([]Migration, error) {
	if dialect != DialectMySQL && dialect != DialectPostgres {
		return nil, fmt.Errorf("unsupported migration dialect %q", dialect)
	}
	dir := string(dialect)
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return nil, fmt.Errorf("read %s migrations: %w", dialect, err)
	}
	migrations := make([]Migration, 0, len(entries))
	seen := map[uint64]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		matches := migrationFilePattern.FindStringSubmatch(entry.Name())
		if matches == nil {
			continue
		}
		version, err := strconv.ParseUint(matches[1], 10, 64)
		if err != nil || version == 0 {
			return nil, fmt.Errorf("invalid migration version in %q", entry.Name())
		}
		if previous, exists := seen[version]; exists {
			return nil, fmt.Errorf("duplicate migration version %d in %q and %q", version, previous, entry.Name())
		}
		path := filepath.ToSlash(filepath.Join(dir, entry.Name()))
		content, err := fs.ReadFile(files, path)
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", path, err)
		}
		statements, err := parseStatements(string(content))
		if err != nil {
			return nil, fmt.Errorf("parse migration %q: %w", path, err)
		}
		sum := sha256.Sum256(content)
		migrations = append(migrations, Migration{
			Version: version, Name: strings.ReplaceAll(matches[2], "_", " "),
			Path: path, Checksum: hex.EncodeToString(sum[:]), Statements: statements,
		})
		seen[version] = entry.Name()
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].Version < migrations[j].Version })
	return migrations, nil
}

// Up applies every pending migration in version order.
func (r Runner) Up(ctx context.Context) ([]Status, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	conn, err := r.DB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Close()
	release, err := r.acquireLock(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer release()

	if err := r.ensureTable(ctx, conn); err != nil {
		return nil, err
	}
	applied, err := r.readApplied(ctx, conn)
	if err != nil {
		return nil, err
	}
	if err := validateApplied(r.Migrations, applied); err != nil {
		return nil, err
	}

	for _, migration := range r.Migrations {
		if _, exists := applied[migration.Version]; exists {
			continue
		}
		if err := r.markDirty(ctx, conn, migration); err != nil {
			return nil, err
		}
		for index, statement := range migration.Statements {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return nil, fmt.Errorf(
					"apply migration %d %q statement %d: %w",
					migration.Version, migration.Name, index+1, err,
				)
			}
		}
		if err := r.markClean(ctx, conn, migration.Version); err != nil {
			return nil, err
		}
	}
	return r.statusWithConnection(ctx, conn)
}

// Status reports pending, applied, dirty, mismatched, and missing migrations.
func (r Runner) Status(ctx context.Context) ([]Status, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	conn, err := r.DB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Close()
	if err := r.ensureTable(ctx, conn); err != nil {
		return nil, err
	}
	return r.statusWithConnection(ctx, conn)
}

func (r Runner) statusWithConnection(ctx context.Context, conn *sql.Conn) ([]Status, error) {
	applied, err := r.readApplied(ctx, conn)
	if err != nil {
		return nil, err
	}
	statuses := make([]Status, 0, len(r.Migrations)+len(applied))
	files := make(map[uint64]Migration, len(r.Migrations))
	for _, migration := range r.Migrations {
		files[migration.Version] = migration
		state := StatePending
		if record, exists := applied[migration.Version]; exists {
			switch {
			case record.Dirty:
				state = StateDirty
			case record.Checksum != migration.Checksum:
				state = StateChecksumMismatch
			default:
				state = StateApplied
			}
		}
		statuses = append(statuses, Status{
			Version: migration.Version, Name: migration.Name,
			State: state, Checksum: migration.Checksum,
		})
	}
	for version, record := range applied {
		if _, exists := files[version]; exists {
			continue
		}
		statuses = append(statuses, Status{
			Version: version, Name: record.Name,
			State: StateMissingFile, Checksum: record.Checksum,
		})
	}
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].Version < statuses[j].Version })
	return statuses, nil
}

func (r Runner) validate() error {
	if r.DB == nil {
		return errors.New("migration database is required")
	}
	if r.Dialect != DialectMySQL && r.Dialect != DialectPostgres {
		return fmt.Errorf("unsupported migration dialect %q", r.Dialect)
	}
	return nil
}

func (r Runner) ensureTable(ctx context.Context, conn *sql.Conn) error {
	var query string
	switch r.Dialect {
	case DialectMySQL:
		query = `
CREATE TABLE IF NOT EXISTS ontofly_schema_migrations (
	version BIGINT UNSIGNED NOT NULL PRIMARY KEY,
	name VARCHAR(255) NOT NULL,
	checksum CHAR(64) NOT NULL,
	dirty BOOLEAN NOT NULL DEFAULT TRUE,
	applied_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`
	case DialectPostgres:
		query = `
CREATE TABLE IF NOT EXISTS ontofly_schema_migrations (
	version BIGINT PRIMARY KEY,
	name TEXT NOT NULL,
	checksum CHAR(64) NOT NULL,
	dirty BOOLEAN NOT NULL DEFAULT TRUE,
	applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`
	}
	if _, err := conn.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("ensure ontofly_schema_migrations: %w", err)
	}
	return nil
}

func (r Runner) readApplied(ctx context.Context, conn *sql.Conn) (map[uint64]appliedMigration, error) {
	rows, err := conn.QueryContext(ctx, `
SELECT version, name, checksum, dirty
FROM ontofly_schema_migrations
ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("query ontofly_schema_migrations: %w", err)
	}
	defer rows.Close()
	result := map[uint64]appliedMigration{}
	for rows.Next() {
		var record appliedMigration
		if err := rows.Scan(&record.Version, &record.Name, &record.Checksum, &record.Dirty); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		result[record.Version] = record
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schema_migrations: %w", err)
	}
	return result, nil
}

func (r Runner) markDirty(ctx context.Context, conn *sql.Conn, migration Migration) error {
	query := `INSERT INTO ontofly_schema_migrations(version, name, checksum, dirty) VALUES (?, ?, ?, TRUE)`
	if r.Dialect == DialectPostgres {
		query = `INSERT INTO ontofly_schema_migrations(version, name, checksum, dirty) VALUES ($1, $2, $3, TRUE)`
	}
	if _, err := conn.ExecContext(ctx, query, migration.Version, migration.Name, migration.Checksum); err != nil {
		return fmt.Errorf("mark migration %d dirty: %w", migration.Version, err)
	}
	return nil
}

func (r Runner) markClean(ctx context.Context, conn *sql.Conn, version uint64) error {
	query := `UPDATE ontofly_schema_migrations SET dirty = FALSE, applied_at = CURRENT_TIMESTAMP(6) WHERE version = ?`
	if r.Dialect == DialectPostgres {
		query = `UPDATE ontofly_schema_migrations SET dirty = FALSE, applied_at = now() WHERE version = $1`
	}
	if _, err := conn.ExecContext(ctx, query, version); err != nil {
		return fmt.Errorf("mark migration %d clean: %w", version, err)
	}
	return nil
}

func (r Runner) acquireLock(ctx context.Context, conn *sql.Conn) (func(), error) {
	wait := r.LockWait
	if wait <= 0 {
		wait = 30 * time.Second
	}
	releaseContext := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 5*time.Second)
	}
	switch r.Dialect {
	case DialectMySQL:
		var acquired sql.NullInt64
		if err := conn.QueryRowContext(
			ctx, `SELECT GET_LOCK(?, ?)`, "ontofly_schema_migrations", int(wait.Seconds()),
		).Scan(&acquired); err != nil {
			return nil, fmt.Errorf("acquire mysql migration lock: %w", err)
		}
		if !acquired.Valid || acquired.Int64 != 1 {
			return nil, errors.New("timed out acquiring mysql migration lock")
		}
		return func() {
			releaseCtx, cancel := releaseContext()
			defer cancel()
			_, _ = conn.ExecContext(releaseCtx, `SELECT RELEASE_LOCK(?)`, "ontofly_schema_migrations")
		}, nil
	case DialectPostgres:
		const lockKey int64 = 7301145872693036
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockKey); err != nil {
			return nil, fmt.Errorf("acquire postgres migration lock: %w", err)
		}
		return func() {
			releaseCtx, cancel := releaseContext()
			defer cancel()
			_, _ = conn.ExecContext(releaseCtx, `SELECT pg_advisory_unlock($1)`, lockKey)
		}, nil
	default:
		return nil, fmt.Errorf("unsupported migration dialect %q", r.Dialect)
	}
}

func validateApplied(migrations []Migration, applied map[uint64]appliedMigration) error {
	files := make(map[uint64]Migration, len(migrations))
	for _, migration := range migrations {
		files[migration.Version] = migration
	}
	for version, record := range applied {
		migration, exists := files[version]
		switch {
		case record.Dirty:
			return fmt.Errorf("migration %d %q is dirty", version, record.Name)
		case !exists:
			return fmt.Errorf("applied migration %d %q is missing from the filesystem", version, record.Name)
		case record.Checksum != migration.Checksum:
			return fmt.Errorf("migration %d %q checksum mismatch", version, record.Name)
		}
	}
	return nil
}

func parseStatements(content string) ([]string, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	var (
		inStatement bool
		builder     strings.Builder
		statements  []string
	)
	for scanner.Scan() {
		line := scanner.Text()
		switch strings.TrimSpace(line) {
		case statementBegin:
			if inStatement {
				return nil, errors.New("nested StatementBegin")
			}
			inStatement = true
			builder.Reset()
		case statementEnd:
			if !inStatement {
				return nil, errors.New("StatementEnd without StatementBegin")
			}
			statement := strings.TrimSpace(builder.String())
			if statement == "" {
				return nil, errors.New("empty migration statement")
			}
			statements = append(statements, statement)
			inStatement = false
		default:
			if inStatement {
				builder.WriteString(line)
				builder.WriteByte('\n')
				continue
			}
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "--") {
				return nil, fmt.Errorf("SQL must be wrapped in %q and %q", statementBegin, statementEnd)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan migration: %w", err)
	}
	if inStatement {
		return nil, errors.New("unclosed StatementBegin")
	}
	return statements, nil
}

func osDirFS(root string) fs.FS { return os.DirFS(root) }
