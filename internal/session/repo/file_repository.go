// Package repo implements session message persistence.
package repo

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ontofly/internal/session/model"
)

// FileRepository persists session messages as JSON lines for local development.
type FileRepository struct {
	path string
	mu   sync.Mutex
}

// NewFileRepository creates a local session message repository.
func NewFileRepository(path string) *FileRepository {
	return &FileRepository{
		path: path,
	}
}

// ListMessages returns all messages for one session in file order.
func (r *FileRepository) ListMessages(ctx context.Context, sessionID string) ([]model.Message, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	file, err := os.Open(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.Message{}, nil
		}
		return nil, fmt.Errorf("open session store: %w", err)
	}
	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	messages := []model.Message{}
	scanner := bufio.NewScanner(file)
	// Session payloads can exceed the 64KB default token limit (e.g. upstream
	// agent outputs), so allow lines up to 8MB.
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		var message model.Message
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			return nil, fmt.Errorf("decode session message: %w", err)
		}
		if message.SessionID == sessionID {
			messages = append(messages, message)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan session store: %w", err)
	}
	return messages, nil
}

// AppendMessage appends one message to the local JSONL file.
func (r *FileRepository) AppendMessage(ctx context.Context, message model.Message) (model.Message, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return model.Message{}, fmt.Errorf("create session store dir: %w", err)
	}
	nextID, err := r.nextIDLocked()
	if err != nil {
		return model.Message{}, err
	}
	message.ID = nextID
	message.CreatedAt = time.Now().UTC()

	file, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return model.Message{}, fmt.Errorf("open session store: %w", err)
	}
	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()
	data, err := json.Marshal(message)
	if err != nil {
		return model.Message{}, fmt.Errorf("encode session message: %w", err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return model.Message{}, fmt.Errorf("write session message: %w", err)
	}
	return message, nil
}

func (r *FileRepository) nextIDLocked() (int64, error) {
	file, err := os.Open(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return 1, nil
		}
		return 0, fmt.Errorf("open session store: %w", err)
	}
	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	var lastID int64
	scanner := bufio.NewScanner(file)
	// Same 8MB line budget as ListMessages: one oversized line must not break
	// appends for the whole store.
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		var message model.Message
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			return 0, fmt.Errorf("decode session message: %w", err)
		}
		if message.ID > lastID {
			lastID = message.ID
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, fmt.Errorf("scan session store: %w", err)
	}
	return lastID + 1, nil
}
