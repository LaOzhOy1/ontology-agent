package service

import (
	"encoding/json"
	"fmt"
	"strings"

	agentdsldto "ontofly/internal/agentdsl/dto"
	agentrundto "ontofly/internal/agentrun/dto"
)

func agentMappingsResponseFormat(mappings []agentdsldto.OutputMapping) *agentrundto.ResponseFormat {
	if len(mappings) == 0 {
		return nil
	}
	properties := map[string]any{}
	required := make([]string, 0, len(mappings))
	for _, mapping := range mappings {
		name := strings.TrimSpace(mapping.Name)
		if name == "" {
			continue
		}
		properties[name] = schemaForParser(mapping.Parser)
		required = append(required, name)
	}
	if len(properties) == 0 {
		return nil
	}
	return jsonSchemaResponseFormat("agent_outputs", properties, required)
}

func extractorResponseFormat(params []agentdsldto.ExtractorParameter) *agentrundto.ResponseFormat {
	if len(params) == 0 {
		return nil
	}
	properties := map[string]any{}
	required := []string{}
	for _, param := range params {
		name := strings.TrimSpace(param.Name)
		if name == "" {
			continue
		}
		schema := schemaForExtractorType(param.Type)
		if len(param.Enum) > 0 {
			schema["enum"] = append([]string(nil), param.Enum...)
		}
		if description := strings.TrimSpace(param.Description); description != "" {
			schema["description"] = description
		}
		properties[name] = schema
		if param.Required {
			required = append(required, name)
		}
	}
	if len(properties) == 0 {
		return nil
	}
	return jsonSchemaResponseFormat("extracted_parameters", properties, required)
}

func jsonSchemaResponseFormat(name string, properties map[string]any, required []string) *agentrundto.ResponseFormat {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return &agentrundto.ResponseFormat{
		Type: "json_schema",
		JSONSchema: &agentrundto.JSONSchemaFormatSpec{
			Name:   name,
			Strict: true,
			Schema: schema,
		},
	}
}

func appendStructuredOutputInstruction(prompt string, responseFormat *agentrundto.ResponseFormat) string {
	if responseFormat == nil || responseFormat.JSONSchema == nil {
		return prompt
	}
	encoded, err := json.Marshal(responseFormat.JSONSchema.Schema)
	if err != nil {
		return prompt
	}
	prefix := strings.TrimSpace(prompt)
	if prefix != "" {
		prefix += "\n\n"
	}
	return prefix + "Respond with ONLY a JSON object matching this JSON Schema, with no prose or code fences:\n" + string(encoded)
}

func schemaForParser(parser string) map[string]any {
	switch strings.ToLower(strings.TrimSpace(parser)) {
	case "", "text", "string":
		return map[string]any{"type": "string"}
	case "number":
		return map[string]any{"type": "number"}
	case "boolean", "bool":
		return map[string]any{"type": "boolean"}
	case "json_object":
		return map[string]any{"type": "object"}
	case "json_array":
		return map[string]any{"type": "array"}
	case "null":
		return map[string]any{"type": "null"}
	default:
		return map[string]any{}
	}
}

func schemaForExtractorType(valueType string) map[string]any {
	switch strings.ToLower(strings.TrimSpace(valueType)) {
	case "number":
		return map[string]any{"type": "number"}
	case "boolean", "bool":
		return map[string]any{"type": "boolean"}
	case "array", "list":
		return map[string]any{"type": "array"}
	case "object", "map":
		return map[string]any{"type": "object"}
	default:
		return map[string]any{"type": "string"}
	}
}

func parseAgentStructuredResponse(text string) (map[string]any, bool) {
	parsed, err := parseExtractorJSON(text)
	return parsed, err == nil
}

func parseAgentStructuredOutput(value any, parser string) (any, error) {
	switch strings.ToLower(strings.TrimSpace(parser)) {
	case "", "text", "string":
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("expected string field, got %T", value)
		}
		return text, nil
	case "number":
		number, ok := value.(float64)
		if !ok {
			return nil, fmt.Errorf("expected number field, got %T", value)
		}
		return number, nil
	case "boolean", "bool":
		boolean, ok := value.(bool)
		if !ok {
			return nil, fmt.Errorf("expected boolean field, got %T", value)
		}
		return boolean, nil
	case "json", "json_object", "json_array":
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return parseAgentOutput(string(encoded), parser)
	case "null":
		if value != nil {
			return nil, fmt.Errorf("expected null field, got %T", value)
		}
		return nil, nil
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return parseAgentOutput(string(encoded), parser)
	}
}
