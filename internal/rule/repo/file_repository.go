package repo

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ontofly/internal/rule/model"
)

// FileRepository stores business rules as one JSON document per rule inside a
// directory (data/rules/{id}.json). A missing directory reads as an empty
// rule set so deployments without rules keep working.
type FileRepository struct {
	dir string
	mu  sync.Mutex
}

// compile-time check that FileRepository implements Repository.
var _ Repository = (*FileRepository)(nil)

// NewFileRepository creates a file-backed rule repository rooted at dir.
func NewFileRepository(dir string) *FileRepository {
	return &FileRepository{dir: dir}
}

// List returns all stored rules sorted by CreatedAt then ID. A missing
// storage directory yields an empty slice without an error.
func (r *FileRepository) List(ctx context.Context) ([]model.Rule, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.listLocked()
}

// ListActive returns only rules with status=active.
func (r *FileRepository) ListActive(ctx context.Context) ([]model.Rule, error) {
	rules, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	active := []model.Rule{}
	for _, rule := range rules {
		if rule.Status == model.RuleStatusActive {
			active = append(active, rule)
		}
	}
	return active, nil
}

// Get returns the rule with the given ID, or an error when it does not exist.
func (r *FileRepository) Get(ctx context.Context, id string) (*model.Rule, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	rule, err := r.readLocked(id)
	if err != nil {
		return nil, err
	}
	return rule, nil
}

// Create persists a new rule, assigning its ID ("rule_" + 8 random hex
// chars) and CreatedAt/UpdatedAt timestamps. Fields already set on the rule
// (name, type, targets, config, ...) are kept as given.
func (r *FileRepository) Create(ctx context.Context, rule *model.Rule) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	id, err := newRuleID()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	rule.ID = id
	rule.CreatedAt = now
	rule.UpdatedAt = now
	return r.writeLocked(rule)
}

// Update replaces the stored rule with the same ID, preserving the original
// CreatedAt and refreshing UpdatedAt. It errors when the rule does not exist.
func (r *FileRepository) Update(ctx context.Context, rule *model.Rule) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, err := r.readLocked(rule.ID)
	if err != nil {
		return err
	}
	rule.CreatedAt = existing.CreatedAt
	rule.UpdatedAt = time.Now().UTC()
	return r.writeLocked(rule)
}

// Delete removes the rule file with the given ID.
func (r *FileRepository) Delete(ctx context.Context, id string) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := validateID(id); err != nil {
		return err
	}
	if err := os.Remove(r.pathFor(id)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("rule %q not found", id)
		}
		return fmt.Errorf("delete rule %q: %w", id, err)
	}
	return nil
}

// listLocked reads and decodes every rule file in the directory.
func (r *FileRepository) listLocked() ([]model.Rule, error) {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.Rule{}, nil
		}
		return nil, fmt.Errorf("read rule directory: %w", err)
	}
	rules := []model.Rule{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		rule, err := r.readLocked(strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil {
			return nil, err
		}
		rules = append(rules, *rule)
	}
	sort.SliceStable(rules, func(i, j int) bool {
		if rules[i].CreatedAt.Equal(rules[j].CreatedAt) {
			return rules[i].ID < rules[j].ID
		}
		return rules[i].CreatedAt.Before(rules[j].CreatedAt)
	})
	return rules, nil
}

// readLocked loads one rule file by ID.
func (r *FileRepository) readLocked(id string) (*model.Rule, error) {
	if err := validateID(id); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(r.pathFor(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("rule %q not found", id)
		}
		return nil, fmt.Errorf("read rule %q: %w", id, err)
	}
	rule := &model.Rule{}
	if err := json.Unmarshal(data, rule); err != nil {
		return nil, fmt.Errorf("decode rule %q: %w", id, err)
	}
	return rule, nil
}

// writeLocked persists one rule atomically via a temp file and rename.
func (r *FileRepository) writeLocked(rule *model.Rule) error {
	data, err := json.MarshalIndent(rule, "", "  ")
	if err != nil {
		return fmt.Errorf("encode rule %q: %w", rule.ID, err)
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return fmt.Errorf("create rule directory: %w", err)
	}
	temporary, err := os.CreateTemp(r.dir, ".rule-*.json")
	if err != nil {
		return fmt.Errorf("create rule temp file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write rule %q: %w", rule.ID, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close rule temp file: %w", err)
	}
	if err := os.Rename(temporaryPath, r.pathFor(rule.ID)); err != nil {
		return fmt.Errorf("replace rule %q: %w", rule.ID, err)
	}
	return nil
}

// pathFor maps a rule ID to its file path.
func (r *FileRepository) pathFor(id string) string {
	return filepath.Join(r.dir, id+".json")
}

// validateID rejects IDs that could escape the storage directory.
func validateID(id string) error {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return fmt.Errorf("invalid rule id %q", id)
	}
	return nil
}

// newRuleID generates "rule_" plus 8 random hexadecimal characters.
func newRuleID() (string, error) {
	buffer := make([]byte, 4)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate rule id: %w", err)
	}
	return "rule_" + hex.EncodeToString(buffer), nil
}
