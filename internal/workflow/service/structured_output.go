package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// parseAgentOutput applies the node's declared parser to the model text. It
// deliberately returns an error for malformed or mismatched structured data;
// callers must fail the node instead of silently passing a string onward.
func parseAgentOutput(text, parser string) (any, error) {
	switch strings.ToLower(strings.TrimSpace(parser)) {
	case "", "text", "string":
		return text, nil
	case "json", "json_object", "json_array":
		var value any
		decoder := json.NewDecoder(bytes.NewBufferString(strings.TrimSpace(text)))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("parse %s output as JSON: %w", parser, err)
		}
		var trailing any
		if err := decoder.Decode(&trailing); err == nil || err != io.EOF {
			return nil, fmt.Errorf("parse %s output as JSON: trailing data", parser)
		}
		switch strings.ToLower(strings.TrimSpace(parser)) {
		case "json_object":
			if _, ok := value.(map[string]any); !ok {
				return nil, fmt.Errorf("expected JSON object, got %T", value)
			}
		case "json_array":
			if _, ok := value.([]any); !ok {
				return nil, fmt.Errorf("expected JSON array, got %T", value)
			}
		}
		return value, nil
	case "number":
		value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			return nil, fmt.Errorf("parse number output: %w", err)
		}
		return value, nil
	case "boolean", "bool":
		value, err := strconv.ParseBool(strings.TrimSpace(text))
		if err != nil {
			return nil, fmt.Errorf("parse boolean output: %w", err)
		}
		return value, nil
	case "null":
		if strings.TrimSpace(text) != "null" {
			return nil, fmt.Errorf("expected null output")
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("unsupported output parser %q", parser)
	}
}
