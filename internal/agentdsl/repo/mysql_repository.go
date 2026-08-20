package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"ontofly/internal/agentdsl/model"
)

// MySQLRepository persists draft, published, and archived Agent definitions in MySQL.
type MySQLRepository struct {
	db        *sql.DB
	seedPaths []string
}

// NewMySQLRepository creates a MySQL-backed Agent definition repository.
func NewMySQLRepository(db *sql.DB, seedPaths ...string) *MySQLRepository {
	return &MySQLRepository{db: db, seedPaths: seedPaths}
}

// Migrate adds configured seed Agents that are not already present.
func (r *MySQLRepository) Migrate(ctx context.Context) error {
	return r.seed(ctx)
}

// GetDefinition returns the published definition (runtime path).
func (r *MySQLRepository) GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	const query = `SELECT dsl_content FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'published' ORDER BY published_at DESC LIMIT 1`
	return r.scanDefinition(ctx, query, agentID)
}

// GetDraft returns the current draft definition.
func (r *MySQLRepository) GetDraft(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	const query = `SELECT dsl_content FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'draft' LIMIT 1`
	return r.scanDefinition(ctx, query, agentID)
}

// DraftExists checks if a draft record exists.
func (r *MySQLRepository) DraftExists(ctx context.Context, agentID string) (bool, error) {
	var exists int
	err := r.db.QueryRowContext(ctx, "SELECT 1 FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'draft' LIMIT 1", agentID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check draft exists: %w", err)
	}
	return true, nil
}

// UpdateDraft replaces the draft definition content.
func (r *MySQLRepository) UpdateDraft(ctx context.Context, agentID string, definition model.AgentDefinition) error {
	content, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("marshal definition: %w", err)
	}
	result, err := r.db.ExecContext(ctx,
		"UPDATE ontofly_agent_definitions SET dsl_content = ? WHERE agent_id = ? AND state = 'draft'",
		content, agentID)
	if err != nil {
		return fmt.Errorf("update draft: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		// No draft exists — insert one
		_, err = r.db.ExecContext(ctx,
			"INSERT INTO ontofly_agent_definitions (agent_id, state, dsl_content) VALUES (?, 'draft', ?)",
			agentID, content)
		if err != nil {
			return fmt.Errorf("insert draft: %w", err)
		}
	}
	return nil
}

// Publish archives the current published record and promotes the draft.
func (r *MySQLRepository) Publish(ctx context.Context, agentID string) (*model.DefinitionRecord, error) {
	now := time.Now().UTC()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Archive current published
	_, err = tx.ExecContext(ctx,
		"UPDATE ontofly_agent_definitions SET state = 'archived', archived_at = ? WHERE agent_id = ? AND state = 'published'",
		now, agentID)
	if err != nil {
		return nil, fmt.Errorf("archive published: %w", err)
	}

	// Get draft content
	var content []byte
	err = tx.QueryRowContext(ctx,
		"SELECT dsl_content FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'draft'", agentID).Scan(&content)
	if err != nil {
		return nil, fmt.Errorf("read draft: %w", err)
	}

	// Insert new published record
	result, err := tx.ExecContext(ctx,
		"INSERT INTO ontofly_agent_definitions (agent_id, state, dsl_content, published_at) VALUES (?, 'published', ?, ?)",
		agentID, content, now)
	if err != nil {
		return nil, fmt.Errorf("insert published: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit publish: %w", err)
	}

	recordID, _ := result.LastInsertId()
	var definition model.AgentDefinition
	_ = json.Unmarshal(content, &definition)

	return &model.DefinitionRecord{
		RecordID:    fmt.Sprintf("pub_%d", recordID),
		AgentID:     agentID,
		State:       model.DefinitionStatePublished,
		DSLContent:  definition,
		PublishedAt: &now,
	}, nil
}

// ListVersions returns published and archived records for one agent.
func (r *MySQLRepository) ListVersions(ctx context.Context, agentID string) ([]model.DefinitionRecord, error) {
	const query = `SELECT id, agent_id, state, published_at, archived_at FROM ontofly_agent_definitions WHERE agent_id = ? AND state IN ('published', 'archived') ORDER BY published_at DESC`
	rows, err := r.db.QueryContext(ctx, query, agentID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	defer rows.Close()

	var records []model.DefinitionRecord
	for rows.Next() {
		var rec model.DefinitionRecord
		var id int64
		if err := rows.Scan(&id, &rec.AgentID, &rec.State, &rec.PublishedAt, &rec.ArchivedAt); err != nil {
			return nil, fmt.Errorf("scan version: %w", err)
		}
		rec.RecordID = fmt.Sprintf("rec_%d", id)
		records = append(records, rec)
	}
	return records, rows.Err()
}

// Rollback restores an archived record as the current draft.
func (r *MySQLRepository) Rollback(ctx context.Context, agentID string, recordID string) error {
	// Parse numeric ID from recordID
	var id int64
	if _, err := fmt.Sscanf(recordID, "rec_%d", &id); err != nil {
		return fmt.Errorf("invalid record_id format: %s", recordID)
	}

	var content []byte
	err := r.db.QueryRowContext(ctx,
		"SELECT dsl_content FROM ontofly_agent_definitions WHERE id = ? AND agent_id = ?", id, agentID).Scan(&content)
	if err != nil {
		return fmt.Errorf("read archived: %w", err)
	}

	_, err = r.db.ExecContext(ctx,
		"UPDATE ontofly_agent_definitions SET dsl_content = ? WHERE agent_id = ? AND state = 'draft'",
		content, agentID)
	if err != nil {
		return fmt.Errorf("update draft from rollback: %w", err)
	}
	return nil
}

// ListAgents returns summaries of all agents.
func (r *MySQLRepository) ListAgents(ctx context.Context) ([]model.AgentSummary, error) {
	const query = `
SELECT agent_id, state,
       JSON_LENGTH(dsl_content, '$.nodes') AS node_count,
       published_at
FROM ontofly_agent_definitions
WHERE state IN ('draft', 'published')
ORDER BY agent_id, state`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer rows.Close()

	byID := map[string]*model.AgentSummary{}
	order := []string{}
	for rows.Next() {
		var agentID, state string
		var nodeCount sql.NullInt64
		var publishedAt *time.Time
		if err := rows.Scan(&agentID, &state, &nodeCount, &publishedAt); err != nil {
			return nil, fmt.Errorf("scan agent summary: %w", err)
		}
		summary, ok := byID[agentID]
		if !ok {
			summary = &model.AgentSummary{AgentID: agentID}
			byID[agentID] = summary
			order = append(order, agentID)
		}
		switch state {
		case "draft":
			summary.HasDraft = true
			summary.State = "draft"
			if nodeCount.Valid {
				summary.NodeCount = int(nodeCount.Int64)
			}
		case "published":
			summary.HasPublished = true
			summary.State = "published"
			summary.PublishedAt = publishedAt
			if nodeCount.Valid {
				summary.NodeCount = int(nodeCount.Int64)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agents: %w", err)
	}

	results := make([]model.AgentSummary, 0, len(order))
	for _, id := range order {
		results = append(results, *byID[id])
	}
	return results, nil
}

func (r *MySQLRepository) scanDefinition(ctx context.Context, query string, args ...any) (*model.AgentDefinition, error) {
	var content []byte
	err := r.db.QueryRowContext(ctx, query, args...).Scan(&content)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("agent definition not found")
	}
	if err != nil {
		return nil, fmt.Errorf("query definition: %w", err)
	}
	var definition model.AgentDefinition
	if err := json.Unmarshal(content, &definition); err != nil {
		return nil, fmt.Errorf("decode definition: %w", err)
	}
	return &definition, nil
}

func (r *MySQLRepository) seed(ctx context.Context) error {
	for _, seedPath := range r.seedPaths {
		if seedPath == "" {
			continue
		}
		data, err := os.ReadFile(seedPath)
		if err != nil {
			return fmt.Errorf("read seed %q: %w", seedPath, err)
		}
		var definition model.AgentDefinition
		if err := json.Unmarshal(data, &definition); err != nil {
			return fmt.Errorf("decode seed %q: %w", seedPath, err)
		}
		var exists int
		err = r.db.QueryRowContext(ctx,
			"SELECT 1 FROM ontofly_agent_definitions WHERE agent_id = ? LIMIT 1",
			definition.ID,
		).Scan(&exists)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return fmt.Errorf("check seed agent %q: %w", definition.ID, err)
		}
		now := time.Now().UTC()
		content, _ := json.Marshal(definition)

		// Insert draft
		_, err = r.db.ExecContext(ctx,
			"INSERT INTO ontofly_agent_definitions (agent_id, state, dsl_content) VALUES (?, 'draft', ?)",
			definition.ID, content)
		if err != nil {
			return fmt.Errorf("seed draft: %w", err)
		}
		// Insert published
		_, err = r.db.ExecContext(ctx,
			"INSERT INTO ontofly_agent_definitions (agent_id, state, dsl_content, published_at) VALUES (?, 'published', ?, ?)",
			definition.ID, content, now)
		if err != nil {
			return fmt.Errorf("seed published: %w", err)
		}
	}
	return nil
}
