package tool

import (
	"context"
	"fmt"

	"ontofly/internal/mcpserver"
	ontologymodel "ontofly/internal/ontology/model"
	ontologyquery "ontofly/internal/ontology/query"
)

// validateResult is the validate_sparql payload. A failed validation is a
// normal business outcome (valid=false with errors), not a tool error.
type validateResult struct {
	Valid     bool              `json:"valid"`
	Errors    []string          `json:"errors"`
	Allowlist validateAllowlist `json:"allowlist"`
}

type validateAllowlist struct {
	Projections     []validateProjection      `json:"projections"`
	QueryPaths      []ontologymodel.QueryPath `json:"query_paths"`
	RequiredFilters []string                  `json:"required_filters"`
}

type validateProjection struct {
	PredicateURI string `json:"predicate_uri"`
	Name         string `json:"name"`
}

// ValidateSPARQLTool implements validate_sparql: it checks a generated SPARQL
// against the capability allowlist and the business-rule blacklist.
type ValidateSPARQLTool struct {
	deps Deps
}

// NewValidateSPARQLTool wires the tool with its shared dependencies.
func NewValidateSPARQLTool(deps Deps) *ValidateSPARQLTool {
	return &ValidateSPARQLTool{deps: deps}
}

// Definition returns the tools/list entry of validate_sparql.
func (t *ValidateSPARQLTool) Definition() mcpserver.ToolDefinition {
	return mcpserver.ToolDefinition{
		Name:        "validate_sparql",
		Description: "校验生成的 SPARQL 是否符合本体能力白名单和业务规则约束。返回校验结果和允许的谓词清单。",
		InputSchema: objectSchema(map[string]any{
			"ontology_id":   map[string]any{"type": "string", "description": "本体 ID"},
			"version":       map[string]any{"type": "string", "description": "本体版本号"},
			"mapping_ids":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "选中的数据映射文件 ID 列表"},
			"sparql":        map[string]any{"type": "string", "description": "待校验的 SPARQL 查询语句"},
			"capability_id": map[string]any{"type": "string", "description": "目标查询能力 ID（来自 get_query_context 返回）"},
		}, "ontology_id", "mapping_ids", "sparql", "capability_id"),
	}
}

// Call validates the SPARQL and returns the capability allowlist either way.
func (t *ValidateSPARQLTool) Call(ctx context.Context, arguments map[string]any) (any, error) {
	sparql := stringArgument(arguments, "sparql")
	if sparql == "" {
		return nil, fmt.Errorf("sparql is required")
	}
	capabilityID := stringArgument(arguments, "capability_id")
	if capabilityID == "" {
		return nil, fmt.Errorf("capability_id is required")
	}
	catalog, err := t.deps.loadCatalog(ctx, stringArgument(arguments, "ontology_id"), stringArgument(arguments, "version"), stringListArgument(arguments, "mapping_ids"))
	if err != nil {
		return nil, err
	}

	result := validateResult{Valid: true, Errors: []string{}, Allowlist: capabilityAllowlist(catalog, capabilityID)}
	if _, err := ontologyquery.ValidateQueryForCapability(sparql, capabilityID, catalog); err != nil {
		result.Valid = false
		result.Errors = []string{err.Error()}
	}
	return result, nil
}

// capabilityAllowlist projects the selected capability into the allowlist
// shape returned to the caller: its projections, verified query paths, and
// rule-injected required filters.
func capabilityAllowlist(catalog *ontologymodel.CapabilityCatalog, capabilityID string) validateAllowlist {
	allowlist := validateAllowlist{
		Projections:     []validateProjection{},
		QueryPaths:      []ontologymodel.QueryPath{},
		RequiredFilters: []string{},
	}
	capability := findCapability(catalog, capabilityID)
	if capability == nil {
		return allowlist
	}
	for _, projection := range capability.Projections {
		allowlist.Projections = append(allowlist.Projections, validateProjection{
			PredicateURI: projection.PredicateURI, Name: projection.Name,
		})
	}
	pathByID := map[string]ontologymodel.QueryPath{}
	for _, path := range catalog.QueryPaths {
		pathByID[path.ID] = path
	}
	for _, pathID := range capability.QueryPathIDs {
		if path, ok := pathByID[pathID]; ok && path.Verified {
			allowlist.QueryPaths = append(allowlist.QueryPaths, path)
		}
	}
	allowlist.RequiredFilters = append(allowlist.RequiredFilters, capability.RequiredFilters...)
	return allowlist
}
