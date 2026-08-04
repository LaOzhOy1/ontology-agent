package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"ontofly/internal/agentdsl/model"
)

func TestExampleDefinitionsStayValid(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "examples", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("find examples: paths=%v err=%v", paths, err)
	}
	for _, path := range paths {
		path := path
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile() error = %v", err)
			}
			var definition model.AgentDefinition
			if err := json.Unmarshal(data, &definition); err != nil {
				t.Fatalf("json.Unmarshal() error = %v", err)
			}
			if _, err := New(staticDefinitionRepo{definition: &definition}).GetDefinition(context.Background(), definition.ID); err != nil {
				t.Fatalf("example is invalid: %v", err)
			}
		})
	}
}
