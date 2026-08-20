package tool

import (
	"context"
	"fmt"

	"ontofly/internal/mcpserver"
	ontologymodel "ontofly/internal/ontology/model"
	ontologyquery "ontofly/internal/ontology/query"
)

// capabilityDetailResult is the get_capability_detail payload: the full
// detail of one capability, including verified paths with join columns and
// the rule guidance scoped to this capability.
type capabilityDetailResult struct {
	CapabilityID      string                                    `json:"capability_id"`
	SubjectClassURI   string                                    `json:"subject_class_uri"`
	SubjectLabel      string                                    `json:"subject_label,omitempty"`
	Parameters        []ontologymodel.CapabilityParameter       `json:"parameters,omitempty"`
	Projections       []capabilityDetailProjection              `json:"projections"`
	Paths             []capabilityDetailPath                    `json:"paths"`
	RequiredFilters   []string                                  `json:"required_filters,omitempty"`
	FilterConstraints map[string]ontologymodel.FilterConstraint `json:"filter_constraints,omitempty"`
	Verification      ontologymodel.CapabilityVerification      `json:"verification"`
	RuleGuidance      string                                    `json:"rule_guidance"`
}

type capabilityDetailProjection struct {
	PredicateURI string `json:"predicate_uri"`
	Name         string `json:"name"`
	DatatypeURI  string `json:"datatype,omitempty"`
	Filterable   bool   `json:"filterable"`
}

type capabilityDetailPath struct {
	PathID         string                        `json:"path_id"`
	PredicateURI   string                        `json:"predicate_uri"`
	PredicateLabel string                        `json:"predicate_label,omitempty"`
	FromClass      string                        `json:"from_class"`
	FromClassLabel string                        `json:"from_class_label,omitempty"`
	ToClass        string                        `json:"to_class"`
	ToClassLabel   string                        `json:"to_class_label,omitempty"`
	JoinConditions []ontologymodel.JoinCondition `json:"join_conditions,omitempty"`
}

// CapabilityDetailTool implements get_capability_detail: it returns the full
// projections, verified paths (with join columns), parameters, and rule
// constraints of one capability selected via search_ontology or
// get_query_context.
type CapabilityDetailTool struct {
	deps Deps
}

// NewCapabilityDetailTool wires the tool with its shared dependencies.
func NewCapabilityDetailTool(deps Deps) *CapabilityDetailTool {
	return &CapabilityDetailTool{deps: deps}
}

// Definition returns the tools/list entry of get_capability_detail.
func (t *CapabilityDetailTool) Definition() mcpserver.ToolDefinition {
	return mcpserver.ToolDefinition{
		Name:        "get_capability_detail",
		Description: "获取单个查询能力的完整详情：全部投影字段、已验证路径（含 join 列）、参数和业务规则约束提示。",
		InputSchema: objectSchema(map[string]any{
			"ontology_id":   map[string]any{"type": "string", "description": "本体 ID（来自 Agent 绑定配置）"},
			"version":       map[string]any{"type": "string", "description": "本体版本号，空值表示使用最新版本"},
			"mapping_ids":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "选中的数据映射文件 ID 列表（来自 Agent 绑定配置）"},
			"capability_id": map[string]any{"type": "string", "description": "目标查询能力 ID（来自 search_ontology 或 get_query_context 返回）"},
		}, "ontology_id", "mapping_ids", "capability_id"),
	}
}

// Call loads the rule-enhanced catalog and renders the capability detail.
func (t *CapabilityDetailTool) Call(ctx context.Context, arguments map[string]any) (any, error) {
	capabilityID := stringArgument(arguments, "capability_id")
	if capabilityID == "" {
		return nil, fmt.Errorf("capability_id is required")
	}
	catalog, err := t.deps.loadCatalog(ctx, stringArgument(arguments, "ontology_id"), stringArgument(arguments, "version"), stringListArgument(arguments, "mapping_ids"))
	if err != nil {
		return nil, err
	}
	capability := findCapability(catalog, capabilityID)
	if capability == nil {
		return nil, fmt.Errorf("capability %q not found", capabilityID)
	}

	termByURI := make(map[string]ontologymodel.SemanticTerm, len(catalog.Terms))
	for _, term := range catalog.Terms {
		termByURI[term.URI] = term
	}
	pathByID := make(map[string]ontologymodel.QueryPath, len(catalog.QueryPaths))
	for _, path := range catalog.QueryPaths {
		pathByID[path.ID] = path
	}

	projections := make([]capabilityDetailProjection, 0, len(capability.Projections))
	for _, projection := range capability.Projections {
		projections = append(projections, capabilityDetailProjection{
			PredicateURI: projection.PredicateURI,
			Name:         projection.Name,
			DatatypeURI:  projection.DatatypeURI,
			Filterable:   projection.Filterable,
		})
	}
	paths := make([]capabilityDetailPath, 0, len(capability.QueryPathIDs))
	verifiedPaths := []ontologymodel.QueryPath{}
	for _, pathID := range capability.QueryPathIDs {
		path, ok := pathByID[pathID]
		if !ok || !path.Verified {
			continue
		}
		verifiedPaths = append(verifiedPaths, path)
		paths = append(paths, capabilityDetailPath{
			PathID:         path.ID,
			PredicateURI:   path.PredicateURI,
			PredicateLabel: termByURI[path.PredicateURI].Label,
			FromClass:      ontologyquery.LocalName(path.FromClassURI),
			FromClassLabel: termByURI[path.FromClassURI].Label,
			ToClass:        ontologyquery.LocalName(path.ToClassURI),
			ToClassLabel:   termByURI[path.ToClassURI].Label,
			JoinConditions: path.JoinConditions,
		})
	}

	constraints := queryContextConstraints{
		RequiredFilters:     capability.RequiredFilters,
		FilterConstraints:   capability.FilterConstraints,
		ForbiddenPredicates: forbiddenPredicates(catalog),
	}
	match := ontologyquery.CapabilitySearchResult{
		CapabilityID:    capability.ID,
		SubjectClassURI: capability.SubjectClassURI,
		SubjectLabel:    termByURI[capability.SubjectClassURI].Label,
		Parameters:      capability.Parameters,
		Projections:     capability.Projections,
		QueryPaths:      verifiedPaths,
		Verification:    capability.Verification,
	}
	return capabilityDetailResult{
		CapabilityID:      capability.ID,
		SubjectClassURI:   capability.SubjectClassURI,
		SubjectLabel:      termByURI[capability.SubjectClassURI].Label,
		Parameters:        capability.Parameters,
		Projections:       projections,
		Paths:             paths,
		RequiredFilters:   capability.RequiredFilters,
		FilterConstraints: capability.FilterConstraints,
		Verification:      capability.Verification,
		RuleGuidance:      buildRuleGuidance(catalog, []ontologyquery.CapabilitySearchResult{match}, constraints),
	}, nil
}

var _ mcpserver.Tool = (*CapabilityDetailTool)(nil)
