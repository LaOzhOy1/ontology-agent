package agentbuilder

func workflowSchema() map[string]any {
	return map[string]any{
		"root": map[string]any{
			"required": []string{"id", "nodes", "edges"},
			"optional": []string{"execution", "viewport", "ontology_binding", "chat_variables", "environment_variables", "groups"},
		},
		"node_types": map[string]any{
			"trigger":             map[string]any{"config": "trigger_config", "output": "sys.input"},
			"agent":               map[string]any{"config": "agent_config", "output": map[string]any{"text": "string", "finish_reason": "string", "think": "string", "structured_output": "optional map"}},
			"tool":                map[string]any{"config": "tool_config", "output": map[string]any{"content": "string", "data": "any"}},
			"code":                map[string]any{"config": "code_config", "language": "javascript"},
			"if_else":             map[string]any{"config": "if_else_config", "edge_rule": "every outgoing edge requires source_handle matching a case id or else_case_id"},
			"variable_aggregator": map[string]any{"config": "aggregator_config", "output": "output"},
			"assigner":            map[string]any{"config": "assigner_config"},
			"parameter_extractor": map[string]any{"config": "parameter_extractor_config"},
			"end":                 map[string]any{"config": "end_config", "chat_display": map[string]any{"think": "boolean", "todolist": "boolean"}},
		},
		"bindings": map[string]any{
			"selector": []string{"upstream_node_id", "output_field", "nested_field_optional"},
			"constant": map[string]any{"source": "constant", "value": "any"},
		},
		"constraints": []string{
			"Exactly one trigger and one end node are required.",
			"Every node must be connected and reachable from trigger; end must be reachable.",
			"End has no outgoing edge and trigger has no incoming edge.",
			"Agent provider/model must exist in the model catalog.",
			"A newly created Agent must include ontology_binding or an ontology_file/mapping_file pair; conversational Builder should select an existing binding with list_ontologies.",
			"Tool skill_id/tool_name and agent mcp_server_ids must come from get_skill_catalog.",
			"Use end_config.outputs selectors and put chat_display on the end node.",
		},
		"minimal_example": map[string]any{
			"id": "example-agent",
			"nodes": []any{
				map[string]any{"id": "trigger", "type": "trigger", "position": map[string]any{"x": 80, "y": 160}},
				map[string]any{"id": "agent", "type": "agent", "position": map[string]any{"x": 360, "y": 160}, "agent_config": map[string]any{
					"provider": "deepseek", "model_id": "deepseek-v4-flash", "temperature": 0,
					"system_prompt":  "# Assistant\n\n## Rules\n1. Input variable: user_input.\n2. Answer the user directly.",
					"input_mappings": []any{map[string]any{"name": "user_input", "selector": []string{"sys", "input"}}},
				}},
				map[string]any{"id": "end", "type": "end", "position": map[string]any{"x": 640, "y": 160}, "end_config": map[string]any{
					"outputs": []any{map[string]any{"name": "output", "selector": []string{"agent", "text"}}},
				}},
			},
			"edges": []any{
				map[string]any{"from": "trigger", "to": "agent"},
				map[string]any{"from": "agent", "to": "end"},
			},
		},
		"minimal_example_note": "The provider/model in minimal_example is illustrative. Use the current get_skill_catalog and model provider catalog when building a real Agent.",
	}
}
