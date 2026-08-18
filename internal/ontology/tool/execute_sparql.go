package tool

import (
	"context"
	"fmt"

	"ontofly/internal/mcpserver"
	ontologyquery "ontofly/internal/ontology/query"
)

// executeResult is the execute_sparql payload.
type executeResult struct {
	OntologyID string           `json:"ontology_id"`
	SPARQL     string           `json:"sparql"`
	Columns    []string         `json:"columns"`
	Rows       []map[string]any `json:"rows"`
	RowCount   int              `json:"row_count"`
}

// ExecuteSPARQLTool implements execute_sparql: it re-validates the query
// (defense in depth) and executes it through Ontop.
type ExecuteSPARQLTool struct {
	deps Deps
}

// NewExecuteSPARQLTool wires the tool with its shared dependencies.
func NewExecuteSPARQLTool(deps Deps) *ExecuteSPARQLTool {
	return &ExecuteSPARQLTool{deps: deps}
}

// Definition returns the tools/list entry of execute_sparql.
func (t *ExecuteSPARQLTool) Definition() mcpserver.ToolDefinition {
	return mcpserver.ToolDefinition{
		Name:        "execute_sparql",
		Description: "通过 Ontop 执行已校验的只读 SPARQL 查询，返回结构化查询结果。",
		InputSchema: objectSchema(map[string]any{
			"sparql":      map[string]any{"type": "string", "description": "已通过 validate_sparql 校验的 SPARQL 语句"},
			"ontology_id": map[string]any{"type": "string", "description": "本体 ID（用于路由到对应的 Ontop endpoint）"},
		}, "sparql", "ontology_id"),
	}
}

// Call re-validates the SPARQL against the rule-enhanced catalog before
// executing it. When the caller passes the optional capability_id (plus
// version/mapping_ids), the full capability allowlist guard runs; otherwise
// the read-only safety floor and the business-rule blacklist still apply.
func (t *ExecuteSPARQLTool) Call(ctx context.Context, arguments map[string]any) (any, error) {
	sparql := stringArgument(arguments, "sparql")
	if sparql == "" {
		return nil, fmt.Errorf("sparql is required")
	}
	ontologyID := stringArgument(arguments, "ontology_id")
	if ontologyID == "" {
		return nil, fmt.Errorf("ontology_id is required")
	}
	if t.deps.Ontop == nil || !t.deps.Ontop.Configured() {
		return nil, fmt.Errorf("Ontop is not configured: set ontop.base_url")
	}
	catalog, err := t.deps.loadCatalog(ctx, ontologyID, stringArgument(arguments, "version"), stringListArgument(arguments, "mapping_ids"))
	if err != nil {
		return nil, err
	}

	var validated string
	if capabilityID := stringArgument(arguments, "capability_id"); capabilityID != "" {
		validated, err = ontologyquery.ValidateQueryForCapability(sparql, capabilityID, catalog)
		if err != nil {
			return nil, fmt.Errorf("SPARQL failed capability validation: %w", err)
		}
	} else {
		validated, err = ontologyquery.SanitizeReadOnly(sparql)
		if err != nil {
			return nil, err
		}
		if err := ontologyquery.EnforceHiddenRuleBlacklist(validated, catalog); err != nil {
			return nil, err
		}
	}

	columns, rows, err := t.deps.Ontop.Execute(ctx, validated)
	if err != nil {
		return nil, err
	}
	return executeResult{
		OntologyID: ontologyID,
		SPARQL:     validated,
		Columns:    columns,
		Rows:       rows,
		RowCount:   len(rows),
	}, nil
}
