// Package repo loads Agent DSL definitions from storage.
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"ontofly/internal/agentdsl/model"
)

// FileRepository reads the M1 Agent DSL from a local JSON file.
type FileRepository struct {
	path string
}

// NewFileRepository creates a file-backed DSL repository.
func NewFileRepository(path string) *FileRepository {
	return &FileRepository{
		path: path,
	}
}

// GetDefinition loads the local DSL document and returns it when the ID matches.
func (r *FileRepository) GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	data, err := os.ReadFile(r.path)
	if err != nil {
		return nil, fmt.Errorf("read agent definition: %w", err)
	}
	_ = ctx

	var definition model.AgentDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		return nil, fmt.Errorf("decode agent definition: %w", err)
	}
	if definition.ID != agentID {
		return nil, fmt.Errorf("agent definition %q not found", agentID)
	}
	return &definition, nil
}
