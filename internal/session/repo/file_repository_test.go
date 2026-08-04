package repo

import (
	"context"
	"path/filepath"
	"testing"

	"ontofly/internal/session/model"
)

func TestFileRepositoryAppendsAndListsSessionMessages(t *testing.T) {
	repo := NewFileRepository(filepath.Join(t.TempDir(), "messages.jsonl"))
	ctx := context.Background()

	if _, err := repo.AppendMessage(ctx, model.Message{
		SessionID: "session-a",
		Role:      model.RoleUser,
		Content:   "first",
	}); err != nil {
		t.Fatalf("AppendMessage returned error: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, model.Message{
		SessionID: "session-b",
		Role:      model.RoleUser,
		Content:   "other",
	}); err != nil {
		t.Fatalf("AppendMessage returned error: %v", err)
	}
	if _, err := repo.AppendMessage(ctx, model.Message{
		SessionID: "session-a",
		Role:      model.RoleAssistant,
		Content:   "second",
	}); err != nil {
		t.Fatalf("AppendMessage returned error: %v", err)
	}

	messages, err := repo.ListMessages(ctx, "session-a")
	if err != nil {
		t.Fatalf("ListMessages returned error: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("message count = %d, want 2", len(messages))
	}
	if messages[0].Content != "first" || messages[1].Content != "second" {
		t.Fatalf("messages = %#v, want first then second", messages)
	}
	if messages[0].ID == 0 || messages[1].ID <= messages[0].ID {
		t.Fatalf("message ids are not increasing: %#v", messages)
	}
}
