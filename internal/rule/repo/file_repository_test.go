package repo

import (
	"context"
	"strings"
	"testing"
	"time"

	"ontofly/internal/rule/model"
)

func sampleRule(status model.RuleStatus) *model.Rule {
	return &model.Rule{
		Name:       "hide salary",
		Type:       model.RuleTypeHideProjection,
		Status:     status,
		Priority:   100,
		TargetIRIs: []string{"http://example.com/onto#salary"},
	}
}

func TestCreateAndGet(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	ctx := context.Background()

	rule := sampleRule(model.RuleStatusActive)
	if err := repository.Create(ctx, rule); err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(rule.ID, "rule_") || len(rule.ID) != len("rule_")+8 {
		t.Fatalf("unexpected generated ID %q", rule.ID)
	}
	if rule.CreatedAt.IsZero() || rule.UpdatedAt.IsZero() {
		t.Fatal("expected CreatedAt/UpdatedAt to be set")
	}
	if !rule.CreatedAt.Equal(rule.UpdatedAt) {
		t.Fatalf("expected equal timestamps on create, got %v and %v", rule.CreatedAt, rule.UpdatedAt)
	}

	stored, err := repository.Get(ctx, rule.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Name != rule.Name || stored.Type != rule.Type || stored.Priority != rule.Priority {
		t.Fatalf("stored rule mismatch: %+v", stored)
	}
	if len(stored.TargetIRIs) != 1 || stored.TargetIRIs[0] != rule.TargetIRIs[0] {
		t.Fatalf("stored targets mismatch: %+v", stored.TargetIRIs)
	}
}

func TestCreateGeneratesUniqueIDs(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	ctx := context.Background()
	first := sampleRule(model.RuleStatusActive)
	second := sampleRule(model.RuleStatusActive)
	if err := repository.Create(ctx, first); err != nil {
		t.Fatalf("create first: %v", err)
	}
	if err := repository.Create(ctx, second); err != nil {
		t.Fatalf("create second: %v", err)
	}
	if first.ID == second.ID {
		t.Fatalf("expected unique IDs, got %q twice", first.ID)
	}
}

func TestListMissingDirectory(t *testing.T) {
	repository := NewFileRepository(t.TempDir() + "/does/not/exist")
	rules, err := repository.List(context.Background())
	if err != nil {
		t.Fatalf("expected no error for missing directory, got %v", err)
	}
	if len(rules) != 0 {
		t.Fatalf("expected empty list, got %d rules", len(rules))
	}
	active, err := repository.ListActive(context.Background())
	if err != nil {
		t.Fatalf("expected no error for missing directory, got %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("expected empty active list, got %d rules", len(active))
	}
}

func TestListAndListActive(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	ctx := context.Background()
	active := sampleRule(model.RuleStatusActive)
	inactive := sampleRule(model.RuleStatusInactive)
	inactive.Name = "disabled rule"
	if err := repository.Create(ctx, active); err != nil {
		t.Fatalf("create active: %v", err)
	}
	if err := repository.Create(ctx, inactive); err != nil {
		t.Fatalf("create inactive: %v", err)
	}

	rules, err := repository.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("expected 2 rules, got %d", len(rules))
	}

	activeRules, err := repository.ListActive(ctx)
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	if len(activeRules) != 1 || activeRules[0].ID != active.ID {
		t.Fatalf("expected only the active rule, got %+v", activeRules)
	}
}

func TestGetMissing(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	if _, err := repository.Get(context.Background(), "rule_missing"); err == nil {
		t.Fatal("expected an error for a missing rule")
	}
}

func TestUpdate(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	ctx := context.Background()
	rule := sampleRule(model.RuleStatusActive)
	if err := repository.Create(ctx, rule); err != nil {
		t.Fatalf("create: %v", err)
	}
	createdAt := rule.CreatedAt

	time.Sleep(10 * time.Millisecond)
	rule.Name = "hide salary and bonus"
	rule.Priority = 200
	if err := repository.Update(ctx, rule); err != nil {
		t.Fatalf("update: %v", err)
	}
	if !rule.UpdatedAt.After(createdAt) {
		t.Fatalf("expected UpdatedAt refreshed, got created=%v updated=%v", createdAt, rule.UpdatedAt)
	}

	stored, err := repository.Get(ctx, rule.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Name != "hide salary and bonus" || stored.Priority != 200 {
		t.Fatalf("update not persisted: %+v", stored)
	}
	if !stored.CreatedAt.Equal(createdAt) {
		t.Fatalf("expected CreatedAt preserved, got %v want %v", stored.CreatedAt, createdAt)
	}
}

func TestUpdateMissing(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	rule := sampleRule(model.RuleStatusActive)
	rule.ID = "rule_missing"
	if err := repository.Update(context.Background(), rule); err == nil {
		t.Fatal("expected an error when updating a missing rule")
	}
}

func TestDelete(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	ctx := context.Background()
	rule := sampleRule(model.RuleStatusActive)
	if err := repository.Create(ctx, rule); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := repository.Delete(ctx, rule.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repository.Get(ctx, rule.ID); err == nil {
		t.Fatal("expected an error after deletion")
	}
	rules, err := repository.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rules) != 0 {
		t.Fatalf("expected empty list after deletion, got %d", len(rules))
	}
}

func TestDeleteMissing(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	if err := repository.Delete(context.Background(), "rule_missing"); err == nil {
		t.Fatal("expected an error when deleting a missing rule")
	}
}

func TestRejectsUnsafeIDs(t *testing.T) {
	repository := NewFileRepository(t.TempDir())
	ctx := context.Background()
	for _, id := range []string{"../escape", "..", "a/b", ""} {
		if _, err := repository.Get(ctx, id); err == nil {
			t.Fatalf("expected an error for unsafe id %q", id)
		}
	}
}
