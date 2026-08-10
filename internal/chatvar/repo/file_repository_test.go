package repo

import (
	"context"
	"path/filepath"
	"testing"

	"ontofly/internal/chatvar/model"
)

func TestFileRepositoryUpsertListReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat-vars.jsonl")
	repo := NewFileRepository(path)
	ctx := context.Background()

	if err := repo.Upsert(ctx, model.ChatVariable{SessionID: "s1", Name: "symbol", Value: "AAPL"}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	// Overwrite keeps the latest value (last-write-wins).
	if err := repo.Upsert(ctx, model.ChatVariable{SessionID: "s1", Name: "symbol", Value: "TSLA"}); err != nil {
		t.Fatalf("Upsert() overwrite error = %v", err)
	}
	if err := repo.Upsert(ctx, model.ChatVariable{SessionID: "s2", Name: "symbol", Value: "other"}); err != nil {
		t.Fatalf("Upsert() other session error = %v", err)
	}

	got, err := repo.List(ctx, "s1")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 1 || got[0].Name != "symbol" || got[0].Value != "TSLA" {
		t.Fatalf("List() = %#v, want single symbol=TSLA", got)
	}

	if err := repo.Replace(ctx, "s1", []model.ChatVariable{
		{Name: "symbol", Value: "NVDA"},
		{Name: "market", Value: "US"},
	}); err != nil {
		t.Fatalf("Replace() error = %v", err)
	}
	got, err = repo.List(ctx, "s1")
	if err != nil {
		t.Fatalf("List() after replace error = %v", err)
	}
	values := map[string]any{}
	for _, v := range got {
		values[v.Name] = v.Value
	}
	if values["symbol"] != "NVDA" || values["market"] != "US" {
		t.Fatalf("List() after replace = %#v, want symbol=NVDA market=US", values)
	}
}

func TestFileRepositoryListMissingSession(t *testing.T) {
	repo := NewFileRepository(filepath.Join(t.TempDir(), "nope.jsonl"))
	got, err := repo.List(context.Background(), "absent")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("List() = %#v, want empty", got)
	}
}
