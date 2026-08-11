package service

import (
	"encoding/json"
	"strings"

	agentdsldto "ontofly/internal/agentdsl/dto"
	agentrundto "ontofly/internal/agentrun/dto"
)

func structuredOutputResponseFormat(structured agentdsldto.StructuredOutput) *agentrundto.ResponseFormat {
	if !structured.Enabled {
		return nil
	}
	schema := valueSchemaToJSONSchema(structured.Schema)
	return &agentrundto.ResponseFormat{
		Type: "json_schema",
		JSONSchema: &agentrundto.JSONSchemaFormatSpec{
			Name:   "agent_structured_output",
			Strict: true,
			Schema: schema,
		},
	}
}

// valueSchemaToJSONSchema converts ontofly's ValueSchema vocabulary (map,
// list, any, null, boolean, number, string) into an OpenAI-compatible JSON
// Schema fragment. Object properties are all marked required, matching the
// strict-schema convention used elsewhere in this file.
func valueSchemaToJSONSchema(schema agentdsldto.ValueSchema) map[string]any {
	switch schema.Type {
	case "map":
		properties := map[string]any{}
		required := make([]string, 0, len(schema.Properties))
		for name, child := range schema.Properties {
			properties[name] = valueSchemaToJSONSchema(child)
			required = append(required, name)
		}
		result := map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties":           properties,
		}
		if len(required) > 0 {
			result["required"] = required
		}
		return result
	case "list":
		result := map[string]any{"type": "array"}
		if schema.Items != nil {
			result["items"] = valueSchemaToJSONSchema(*schema.Items)
		}
		return result
	case "boolean":
		return map[string]any{"type": "boolean"}
	case "number":
		return map[string]any{"type": "number"}
	case "string":
		return map[string]any{"type": "string"}
	case "null":
		return map[string]any{"type": "null"}
	default:
		return map[string]any{}
	}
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

