package service

import (
	"fmt"
	"testing"
)

func TestParseAgentOutput(t *testing.T) {
	tests := []struct {
		name, text, parser string
		wantType           string
		wantErr            bool
	}{
		{"object", `{"ok":true}`, "json_object", "map[string]interface {}", false},
		{"array", `[1,"x"]`, "json_array", "[]interface {}", false},
		{"text", "hello", "text", "string", false},
		{"invalid", "{", "json", "", true},
		{"wrong-shape", `[1]`, "json_object", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, err := parseAgentOutput(tt.text, tt.parser)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && tt.wantType != "" && typeName(value) != tt.wantType {
				t.Fatalf("type = %s, want %s", typeName(value), tt.wantType)
			}
		})
	}
}

func typeName(value any) string { return fmt.Sprintf("%T", value) }
