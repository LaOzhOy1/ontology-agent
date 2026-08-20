package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"ontofly/internal/rule/model"
)

// MySQLRepository persists business rules in MySQL.
type MySQLRepository struct {
	db *sql.DB
}

// NewMySQLRepository creates a MySQL-backed rule repository.
func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

// List returns all rules ordered by priority descending.
func (r *MySQLRepository) List(ctx context.Context) ([]model.Rule, error) {
	const query = `SELECT id, name, description, type, status, priority, ontology_id, target_iris, target_ids, config, created_at, updated_at FROM ontofly_business_rules ORDER BY priority DESC, created_at ASC`
	return r.queryRules(ctx, query)
}

// ListActive returns only active rules.
func (r *MySQLRepository) ListActive(ctx context.Context) ([]model.Rule, error) {
	const query = `SELECT id, name, description, type, status, priority, ontology_id, target_iris, target_ids, config, created_at, updated_at FROM ontofly_business_rules WHERE status = 'active' ORDER BY priority DESC, created_at ASC`
	return r.queryRules(ctx, query)
}

// Get returns a single rule by ID.
func (r *MySQLRepository) Get(ctx context.Context, id string) (*model.Rule, error) {
	const query = `SELECT id, name, description, type, status, priority, ontology_id, target_iris, target_ids, config, created_at, updated_at FROM ontofly_business_rules WHERE id = ?`
	rules, err := r.queryRules(ctx, query, id)
	if err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("rule %q not found", id)
	}
	return &rules[0], nil
}

// Create inserts a new rule.
func (r *MySQLRepository) Create(ctx context.Context, rule *model.Rule) error {
	targetIRIs, _ := json.Marshal(rule.TargetIRIs)
	targetIDs, _ := json.Marshal(rule.TargetIDs)
	config, _ := json.Marshal(rule.Config)

	_, err := r.db.ExecContext(ctx,
		`INSERT INTO ontofly_business_rules (id, name, description, type, status, priority, ontology_id, target_iris, target_ids, config, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rule.ID, rule.Name, rule.Description, rule.Type, rule.Status, rule.Priority, rule.OntologyID,
		targetIRIs, targetIDs, config, rule.CreatedAt, rule.UpdatedAt)
	if err != nil {
		return fmt.Errorf("insert rule: %w", err)
	}
	return nil
}

// Update replaces an existing rule.
func (r *MySQLRepository) Update(ctx context.Context, rule *model.Rule) error {
	targetIRIs, _ := json.Marshal(rule.TargetIRIs)
	targetIDs, _ := json.Marshal(rule.TargetIDs)
	config, _ := json.Marshal(rule.Config)
	rule.UpdatedAt = time.Now().UTC()

	result, err := r.db.ExecContext(ctx,
		`UPDATE ontofly_business_rules SET name=?, description=?, type=?, status=?, priority=?, ontology_id=?, target_iris=?, target_ids=?, config=?, updated_at=? WHERE id=?`,
		rule.Name, rule.Description, rule.Type, rule.Status, rule.Priority, rule.OntologyID,
		targetIRIs, targetIDs, config, rule.UpdatedAt, rule.ID)
	if err != nil {
		return fmt.Errorf("update rule: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("rule %q not found", rule.ID)
	}
	return nil
}

// Delete removes a rule by ID.
func (r *MySQLRepository) Delete(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, "DELETE FROM ontofly_business_rules WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete rule: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("rule %q not found", id)
	}
	return nil
}

func (r *MySQLRepository) queryRules(ctx context.Context, query string, args ...any) ([]model.Rule, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query rules: %w", err)
	}
	defer rows.Close()

	var rules []model.Rule
	for rows.Next() {
		var rule model.Rule
		var description sql.NullString
		var targetIRIs, targetIDs, config []byte
		if err := rows.Scan(
			&rule.ID, &rule.Name, &description, &rule.Type, &rule.Status, &rule.Priority, &rule.OntologyID,
			&targetIRIs, &targetIDs, &config, &rule.CreatedAt, &rule.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan rule: %w", err)
		}
		rule.Description = description.String
		_ = json.Unmarshal(targetIRIs, &rule.TargetIRIs)
		_ = json.Unmarshal(targetIDs, &rule.TargetIDs)
		_ = json.Unmarshal(config, &rule.Config)
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}
