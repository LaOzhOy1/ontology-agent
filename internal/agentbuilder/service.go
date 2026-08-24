// Package agentbuilder exposes the internal tools used by the conversational
// Agent Builder.
package agentbuilder

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	agentdto "ontofly/internal/agentdsl/dto"
	"ontofly/internal/mcpserver"
	ontologymodel "ontofly/internal/ontology/model"
	rulemodel "ontofly/internal/rule/model"
	"ontofly/internal/uicatalog"
)

// AgentService is the subset of Agent DSL management used by Builder tools.
type AgentService interface {
	GetDraft(ctx context.Context, agentID string) (*agentdto.AgentDefinition, error)
	GetRunnableDraft(ctx context.Context, agentID string) (*agentdto.AgentDefinition, error)
	UpdateDraft(ctx context.Context, agentID string, request agentdto.UpdateDraftRequest) (*agentdto.AgentDefinition, error)
	Publish(ctx context.Context, agentID string) (*agentdto.Version, error)
	ListAgents(ctx context.Context) ([]agentdto.AgentSummary, error)
}

type OntologyLister interface {
	List(ctx context.Context, namespace string) ([]ontologymodel.Record, error)
}

type RuleRepository interface {
	List(ctx context.Context) ([]rulemodel.Rule, error)
	Create(ctx context.Context, rule *rulemodel.Rule) error
}

type Dependencies struct {
	Ontologies OntologyLister
	Rules      RuleRepository
}

type tool struct {
	def  mcpserver.ToolDefinition
	call func(context.Context, map[string]any) (any, error)
}

func (t tool) Definition() mcpserver.ToolDefinition { return t.def }
func (t tool) Call(ctx context.Context, arguments map[string]any) (any, error) {
	return t.call(ctx, arguments)
}

// Tools returns the complete MCP tool set for the built-in Builder Agent.
func Tools(service AgentService, catalog *uicatalog.Catalog, dependencies ...Dependencies) []mcpserver.Tool {
	tools := []mcpserver.Tool{
		schemaTool(),
		catalogTool(catalog),
		listAgentsTool(service),
		getAgentTool(service),
		getAgentNodeTool(service),
		updateAgentNodeTool(service),
		saveDraftTool(service),
		publishTool(service),
		cloneTool(service),
	}
	if len(dependencies) > 0 {
		if dependencies[0].Ontologies != nil {
			tools = append(tools, listOntologiesTool(dependencies[0].Ontologies))
		}
		if dependencies[0].Rules != nil {
			tools = append(tools,
				listRulesTool(dependencies[0].Rules),
				createRuleTool(dependencies[0].Rules, dependencies[0].Ontologies),
			)
		}
	}
	return tools
}

func schemaTool() mcpserver.Tool {
	return tool{
		def: definition("get_workflow_schema", "Return the supported Agent workflow DSL node types, graph constraints, and a minimal runnable example.", nil, nil),
		call: func(context.Context, map[string]any) (any, error) {
			return workflowSchema(), nil
		},
	}
}

func catalogTool(catalog *uicatalog.Catalog) mcpserver.Tool {
	return tool{
		def: definition("get_skill_catalog", "Return the registered Skills and MCP servers that workflow nodes may bind to.", nil, nil),
		call: func(context.Context, map[string]any) (any, error) {
			return map[string]any{
				"skills":      catalog.Skills,
				"mcp_servers": catalog.MCPServers,
			}, nil
		},
	}
}

func listAgentsTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("list_agents", "List existing Agent definitions and their draft/published state.", nil, nil),
		call: func(ctx context.Context, _ map[string]any) (any, error) {
			agents, err := service.ListAgents(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]any{"agents": agents}, nil
		},
	}
}

func getAgentTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("get_agent_definition", "Load the editable draft definition for one Agent.", map[string]any{
			"agent_id": stringProperty("Agent id"),
		}, []string{"agent_id"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			agentID, err := requiredString(arguments, "agent_id")
			if err != nil {
				return nil, err
			}
			definition, err := service.GetDraft(ctx, agentID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"agent_id": agentID, "definition": definition}, nil
		},
	}
}

func getAgentNodeTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("get_agent_node", "Load one node from an editable Agent draft. Prefer this over get_agent_definition for a localized node change.", map[string]any{
			"agent_id": stringProperty("Agent id"),
			"node_id":  stringProperty("Node id"),
		}, []string{"agent_id", "node_id"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			agentID, err := requiredString(arguments, "agent_id")
			if err != nil {
				return nil, err
			}
			nodeID, err := requiredString(arguments, "node_id")
			if err != nil {
				return nil, err
			}
			draft, err := service.GetDraft(ctx, agentID)
			if err != nil {
				return nil, err
			}
			node := findNode(draft, nodeID)
			if node == nil {
				return nil, fmt.Errorf("node %q was not found in agent %q", nodeID, agentID)
			}
			return map[string]any{"agent_id": agentID, "node": node}, nil
		},
	}
}

func updateAgentNodeTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("update_agent_node", "Recursively merge a small patch into one existing draft node. Use for localized configuration changes instead of resending the complete workflow definition.", map[string]any{
			"agent_id": stringProperty("Agent id"),
			"node_id":  stringProperty("Node id"),
			"patch": map[string]any{
				"type":        "object",
				"description": "Partial node object, for example {\"agent_config\":{\"enable_todo_list\":false}}. id and type cannot be changed.",
			},
		}, []string{"agent_id", "node_id", "patch"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			agentID, err := requiredString(arguments, "agent_id")
			if err != nil {
				return nil, err
			}
			nodeID, err := requiredString(arguments, "node_id")
			if err != nil {
				return nil, err
			}
			patch, err := requiredObject(arguments, "patch")
			if err != nil {
				return nil, err
			}
			if _, exists := patch["id"]; exists {
				return nil, fmt.Errorf("patch.id is not allowed")
			}
			if _, exists := patch["type"]; exists {
				return nil, fmt.Errorf("patch.type is not allowed")
			}

			draft, err := service.GetDraft(ctx, agentID)
			if err != nil {
				return nil, err
			}
			if findNode(draft, nodeID) == nil {
				return nil, fmt.Errorf("node %q was not found in agent %q", nodeID, agentID)
			}
			patched, err := patchDefinitionNode(draft, nodeID, patch)
			if err != nil {
				return nil, err
			}
			if reflect.DeepEqual(*draft, patched) {
				return map[string]any{
					"ok": true, "changed": false, "agent_id": agentID, "node_id": nodeID,
					"message": "the node already matches the requested patch",
				}, nil
			}

			saved, err := service.UpdateDraft(ctx, agentID, agentdto.UpdateDraftRequest{Definition: patched})
			if err != nil {
				return nil, err
			}
			result := map[string]any{
				"ok": true, "changed": true, "agent_id": agentID, "node_id": nodeID,
				"node": findNode(saved, nodeID),
			}
			if _, err := service.GetRunnableDraft(ctx, agentID); err != nil {
				result["ok"] = false
				result["errors"] = []string{err.Error()}
			}
			return result, nil
		},
	}
}

func saveDraftTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("save_agent_draft", "Save a complete Agent definition as a draft, then report whether it is runnable and publishable.", map[string]any{
			"agent_id":   stringProperty("Stable Agent id"),
			"definition": map[string]any{"type": "object", "description": "Complete Agent workflow DSL definition"},
		}, []string{"agent_id", "definition"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			agentID, err := requiredString(arguments, "agent_id")
			if err != nil {
				return nil, err
			}
			definition, err := decodeDefinition(arguments["definition"])
			if err != nil {
				return nil, err
			}
			existing, getErr := service.GetDraft(ctx, agentID)
			if getErr == nil && existing != nil && existing.ID != "" {
				if err := preserveExistingOntology(existing, &definition); err != nil {
					return nil, err
				}
			}
			saved, err := service.UpdateDraft(ctx, agentID, agentdto.UpdateDraftRequest{Definition: definition})
			if err != nil {
				return nil, err
			}
			result := map[string]any{"ok": true, "agent_id": agentID, "definition": saved}
			if _, err := service.GetRunnableDraft(ctx, agentID); err != nil {
				result["ok"] = false
				result["errors"] = []string{err.Error()}
			}
			return result, nil
		},
	}
}

func publishTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("publish_agent", "Publish a validated Agent draft. Call only after the user explicitly confirms publication.", map[string]any{
			"agent_id": stringProperty("Agent id"),
		}, []string{"agent_id"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			agentID, err := requiredString(arguments, "agent_id")
			if err != nil {
				return nil, err
			}
			version, err := service.Publish(ctx, agentID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "agent_id": agentID, "version": version}, nil
		},
	}
}

func cloneTool(service AgentService) mcpserver.Tool {
	return tool{
		def: definition("clone_agent", "Clone an existing Agent draft into a new editable Agent id.", map[string]any{
			"source_id": stringProperty("Source Agent id"),
			"new_id":    stringProperty("New Agent id"),
		}, []string{"source_id", "new_id"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			sourceID, err := requiredString(arguments, "source_id")
			if err != nil {
				return nil, err
			}
			newID, err := requiredString(arguments, "new_id")
			if err != nil {
				return nil, err
			}
			source, err := service.GetDraft(ctx, sourceID)
			if err != nil {
				return nil, err
			}
			data, err := json.Marshal(source)
			if err != nil {
				return nil, fmt.Errorf("encode source definition: %w", err)
			}
			var clone agentdto.AgentDefinition
			if err := json.Unmarshal(data, &clone); err != nil {
				return nil, fmt.Errorf("decode cloned definition: %w", err)
			}
			clone.ID = newID
			saved, err := service.UpdateDraft(ctx, newID, agentdto.UpdateDraftRequest{Definition: clone})
			if err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "agent_id": newID, "definition": saved}, nil
		},
	}
}

func listOntologiesTool(lister OntologyLister) mcpserver.Tool {
	return tool{
		def: definition("list_ontologies", "List published ontologies available for a new Agent ontology_binding.", map[string]any{
			"namespace": stringProperty("Ontology namespace; defaults to default"),
		}, nil),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			namespace, _ := arguments["namespace"].(string)
			records, err := lister.List(ctx, namespace)
			if err != nil {
				return nil, err
			}
			return map[string]any{"ontologies": records}, nil
		},
	}
}

func listRulesTool(repository RuleRepository) mcpserver.Tool {
	return tool{
		def: definition("list_rules", "List business rules, optionally filtered by ontology id.", map[string]any{
			"ontology_id": stringProperty("Optional ontology id"),
		}, nil),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			rules, err := repository.List(ctx)
			if err != nil {
				return nil, err
			}
			ontologyID, _ := arguments["ontology_id"].(string)
			ontologyID = strings.TrimSpace(ontologyID)
			if ontologyID != "" {
				filtered := make([]rulemodel.Rule, 0, len(rules))
				for _, rule := range rules {
					if rule.OntologyID == ontologyID {
						filtered = append(filtered, rule)
					}
				}
				rules = filtered
			}
			return map[string]any{"rules": rules}, nil
		},
	}
}

func createRuleTool(repository RuleRepository, ontologies OntologyLister) mcpserver.Tool {
	return tool{
		def: definition("create_rule", "Create a business rule associated with an ontology.", map[string]any{
			"rule": map[string]any{"type": "object", "description": "Complete business rule object"},
		}, []string{"rule"}),
		call: func(ctx context.Context, arguments map[string]any) (any, error) {
			data, err := json.Marshal(arguments["rule"])
			if err != nil {
				return nil, fmt.Errorf("encode rule: %w", err)
			}
			var rule rulemodel.Rule
			if err := json.Unmarshal(data, &rule); err != nil {
				return nil, fmt.Errorf("decode rule: %w", err)
			}
			if strings.TrimSpace(rule.Name) == "" || strings.TrimSpace(string(rule.Type)) == "" {
				return nil, fmt.Errorf("rule.name and rule.type are required")
			}
			if !validRuleType(rule.Type) {
				return nil, fmt.Errorf("rule.type %q is not supported", rule.Type)
			}
			if strings.TrimSpace(rule.OntologyID) != "" && ontologies != nil {
				records, err := ontologies.List(ctx, "")
				if err != nil {
					return nil, fmt.Errorf("list ontologies: %w", err)
				}
				found := false
				for _, record := range records {
					if record.OntologyID == rule.OntologyID {
						found = true
						break
					}
				}
				if !found {
					return nil, fmt.Errorf("rule.ontology_id %q was not found", rule.OntologyID)
				}
			}
			if rule.Status == "" {
				rule.Status = rulemodel.RuleStatusActive
			}
			if rule.ID == "" {
				rule.ID = newRuleID()
			}
			now := time.Now().UTC()
			rule.CreatedAt = now
			rule.UpdatedAt = now
			if err := repository.Create(ctx, &rule); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "rule_id": rule.ID, "rule": rule}, nil
		},
	}
}

func validRuleType(ruleType rulemodel.RuleType) bool {
	switch ruleType {
	case rulemodel.RuleTypeHideCapability,
		rulemodel.RuleTypeHideProjection,
		rulemodel.RuleTypeHidePath,
		rulemodel.RuleTypeRejectPath,
		rulemodel.RuleTypeForbidFilter,
		rulemodel.RuleTypeInjectFilter,
		rulemodel.RuleTypeAddProjection,
		rulemodel.RuleTypeAddPath,
		rulemodel.RuleTypeOverrideConstraint,
		rulemodel.RuleTypeAllowPath:
		return true
	default:
		return false
	}
}

func definition(name, description string, properties map[string]any, required []string) mcpserver.ToolDefinition {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return mcpserver.ToolDefinition{Name: name, Description: description, InputSchema: schema}
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description, "minLength": 1}
}

func requiredString(arguments map[string]any, name string) (string, error) {
	value, _ := arguments[name].(string)
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

func requiredObject(arguments map[string]any, name string) (map[string]any, error) {
	value, ok := arguments[name].(map[string]any)
	if !ok || len(value) == 0 {
		return nil, fmt.Errorf("%s must be a non-empty object", name)
	}
	return value, nil
}

func findNode(definition *agentdto.AgentDefinition, nodeID string) *agentdto.Node {
	if definition == nil {
		return nil
	}
	for index := range definition.Nodes {
		if definition.Nodes[index].ID == nodeID {
			return &definition.Nodes[index]
		}
	}
	return nil
}

func patchDefinitionNode(
	definition *agentdto.AgentDefinition,
	nodeID string,
	patch map[string]any,
) (agentdto.AgentDefinition, error) {
	data, err := json.Marshal(definition)
	if err != nil {
		return agentdto.AgentDefinition{}, fmt.Errorf("encode agent definition: %w", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return agentdto.AgentDefinition{}, fmt.Errorf("decode agent definition: %w", err)
	}
	nodes, ok := raw["nodes"].([]any)
	if !ok {
		return agentdto.AgentDefinition{}, fmt.Errorf("agent definition nodes are invalid")
	}
	found := false
	for _, value := range nodes {
		node, ok := value.(map[string]any)
		if !ok || node["id"] != nodeID {
			continue
		}
		mergeObject(node, patch)
		found = true
		break
	}
	if !found {
		return agentdto.AgentDefinition{}, fmt.Errorf("node %q was not found", nodeID)
	}
	return decodeDefinition(raw)
}

func mergeObject(target, patch map[string]any) {
	for key, value := range patch {
		patchObject, patchIsObject := value.(map[string]any)
		targetObject, targetIsObject := target[key].(map[string]any)
		if patchIsObject && targetIsObject {
			mergeObject(targetObject, patchObject)
			continue
		}
		target[key] = value
	}
}

func decodeDefinition(value any) (agentdto.AgentDefinition, error) {
	if text, ok := value.(string); ok {
		var definition agentdto.AgentDefinition
		if err := json.Unmarshal([]byte(text), &definition); err != nil {
			return definition, fmt.Errorf("definition must be an object or valid JSON string: %w", err)
		}
		return definition, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return agentdto.AgentDefinition{}, fmt.Errorf("encode definition: %w", err)
	}
	var definition agentdto.AgentDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		return definition, fmt.Errorf("decode definition: %w", err)
	}
	return definition, nil
}

func preserveExistingOntology(existing, candidate *agentdto.AgentDefinition) error {
	if err := preserveOntologyField("semantic_bundle_ref", existing.SemanticBundleRef, &candidate.SemanticBundleRef); err != nil {
		return err
	}
	if err := preserveOntologyField("ontology_ref", existing.OntologyRef, &candidate.OntologyRef); err != nil {
		return err
	}
	if err := preserveOntologyField("ontology_binding", existing.OntologyBinding, &candidate.OntologyBinding); err != nil {
		return err
	}
	if err := preserveOntologyField("fundary_pipeline", existing.FundaryPipeline, &candidate.FundaryPipeline); err != nil {
		return err
	}
	if err := preserveOntologyField("ontology_file", existing.OntologyFile, &candidate.OntologyFile); err != nil {
		return err
	}
	return preserveOntologyField("mapping_file", existing.MappingFile, &candidate.MappingFile)
}

func preserveOntologyField[T any](name string, existing *T, candidate **T) error {
	if existing == nil {
		if *candidate != nil {
			return fmt.Errorf("%s cannot be added when modifying an existing Agent", name)
		}
		return nil
	}
	if *candidate != nil {
		if !reflect.DeepEqual(existing, *candidate) {
			return fmt.Errorf("%s cannot be changed when modifying an existing Agent", name)
		}
		return nil
	}
	data, err := json.Marshal(existing)
	if err != nil {
		return fmt.Errorf("copy existing %s: %w", name, err)
	}
	var cloned T
	if err := json.Unmarshal(data, &cloned); err != nil {
		return fmt.Errorf("copy existing %s: %w", name, err)
	}
	*candidate = &cloned
	return nil
}

func newRuleID() string {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err == nil {
		return fmt.Sprintf("rule_%x", suffix[:])
	}
	return fmt.Sprintf("rule_%d", time.Now().UnixNano())
}
