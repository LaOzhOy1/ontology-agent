package tool

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ontofly/internal/mcpserver"
	ontologymodel "ontofly/internal/ontology/model"
	ontologyquery "ontofly/internal/ontology/query"
)

// queryContextResult is the get_query_context payload.
type queryContextResult struct {
	Capabilities []ontologyquery.CapabilitySearchResult `json:"capabilities"`
	Terms        []ontologymodel.SemanticTerm           `json:"terms"`
	QueryPaths   []ontologymodel.QueryPath              `json:"query_paths"`
	Constraints  queryContextConstraints                `json:"constraints"`
	RuleGuidance string                                 `json:"rule_guidance"`
}

type queryContextConstraints struct {
	RequiredFilters     []string                                  `json:"required_filters"`
	FilterConstraints   map[string]ontologymodel.FilterConstraint `json:"filter_constraints,omitempty"`
	ForbiddenPredicates []string                                  `json:"forbidden_predicates"`
}

// QueryContextTool implements get_query_context: it retrieves the semantic
// context (queryable classes, properties, paths, and rule-injected
// constraints) relevant to a natural-language question.
type QueryContextTool struct {
	deps Deps
}

// NewQueryContextTool wires the tool with its shared dependencies.
func NewQueryContextTool(deps Deps) *QueryContextTool {
	return &QueryContextTool{deps: deps}
}

// Definition returns the tools/list entry of get_query_context.
func (t *QueryContextTool) Definition() mcpserver.ToolDefinition {
	return mcpserver.ToolDefinition{
		Name:        "get_query_context",
		Description: "根据用户问题，从绑定的本体和映射中检索相关的语义上下文（可查询的类、属性、路径和约束），用于 SPARQL 生成。",
		InputSchema: objectSchema(map[string]any{
			"ontology_id": map[string]any{"type": "string", "description": "本体 ID（来自 Agent 绑定配置）"},
			"version":     map[string]any{"type": "string", "description": "本体版本号，空值表示使用最新版本"},
			"mapping_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "选中的数据映射文件 ID 列表（来自 Agent 绑定配置）"},
			"question":    map[string]any{"type": "string", "description": "用户提出的自然语言问题"},
		}, "ontology_id", "mapping_ids", "question"),
	}
}

// Call loads the rule-enhanced catalog and searches it for the question.
func (t *QueryContextTool) Call(ctx context.Context, arguments map[string]any) (any, error) {
	question := stringArgument(arguments, "question")
	if question == "" {
		return nil, fmt.Errorf("question is required")
	}
	catalog, err := t.deps.loadCatalog(ctx, stringArgument(arguments, "ontology_id"), stringArgument(arguments, "version"), stringListArgument(arguments, "mapping_ids"))
	if err != nil {
		return nil, err
	}

	search := ontologyquery.SearchCapabilityCatalog(question, 12, catalog)
	matches, _ := search["capabilities"].([]ontologyquery.CapabilitySearchResult)
	if matches == nil {
		matches = []ontologyquery.CapabilitySearchResult{}
	}

	termByURI := map[string]ontologymodel.SemanticTerm{}
	for _, term := range catalog.Terms {
		termByURI[term.URI] = term
	}
	termURIs := map[string]bool{}
	pathByID := map[string]ontologymodel.QueryPath{}
	requiredFilters := map[string]bool{}
	filterConstraints := map[string]ontologymodel.FilterConstraint{}
	for _, match := range matches {
		termURIs[match.SubjectClassURI] = true
		for _, projection := range match.Projections {
			termURIs[projection.PredicateURI] = true
		}
		for _, path := range match.QueryPaths {
			pathByID[path.ID] = path
			termURIs[path.PredicateURI] = true
			termURIs[path.ToClassURI] = true
		}
		if capability := findCapability(catalog, match.CapabilityID); capability != nil {
			for _, filter := range capability.RequiredFilters {
				requiredFilters[filter] = true
			}
			for uri, fc := range capability.FilterConstraints {
				filterConstraints[uri] = fc
			}
		}
	}
	terms := make([]ontologymodel.SemanticTerm, 0, len(termURIs))
	for uri := range termURIs {
		if term, ok := termByURI[uri]; ok {
			terms = append(terms, term)
		}
	}
	sort.Slice(terms, func(i, j int) bool { return terms[i].URI < terms[j].URI })
	paths := make([]ontologymodel.QueryPath, 0, len(pathByID))
	for _, path := range pathByID {
		paths = append(paths, path)
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i].ID < paths[j].ID })
	filters := make([]string, 0, len(requiredFilters))
	for filter := range requiredFilters {
		filters = append(filters, filter)
	}
	sort.Strings(filters)
	forbidden := forbiddenPredicates(catalog)

	constraints := queryContextConstraints{RequiredFilters: filters, FilterConstraints: filterConstraints, ForbiddenPredicates: forbidden}
	return queryContextResult{
		Capabilities: matches,
		Terms:        terms,
		QueryPaths:   paths,
		Constraints:  constraints,
		RuleGuidance: buildRuleGuidance(catalog, matches, constraints),
	}, nil
}

// buildRuleGuidance renders structured guidance from rule-injected constraints
// that can be consumed by an LLM alongside the JSON payload.
func buildRuleGuidance(catalog *ontologymodel.CapabilityCatalog, matches []ontologyquery.CapabilitySearchResult, constraints queryContextConstraints) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "本体 %s（版本 %s）与当前问题相关的查询能力共 %d 个。", catalog.OntologyID, catalog.Version, len(matches))
	builder.WriteString("生成 SPARQL 时只能使用返回的 capability 投影谓词与已验证 query_paths，禁止猜测 IRI；查询必须是带目标过滤的只读 SELECT，使用 DISTINCT 并限制结果数量。查询主体必须显式声明所选 capability 的主体类（例如 ?s a <主体类URI>），否则校验会因缺少主体类约束而拒绝。")
	if len(constraints.RequiredFilters) > 0 {
		fmt.Fprintf(&builder, "业务规则要求必须包含过滤器：%s。", strings.Join(constraints.RequiredFilters, ", "))
	}
	for uri, fc := range constraints.FilterConstraints {
		localName := uri
		if idx := strings.LastIndexAny(uri, "/#"); idx >= 0 {
			localName = uri[idx+1:]
		}
		switch fc.Operator {
		case "equals":
			fmt.Fprintf(&builder, "过滤 %s 时必须使用精确匹配 FILTER(?%s = \"值\")，严禁 CONTAINS/REGEX。", localName, localName)
		case "contains":
			fmt.Fprintf(&builder, "过滤 %s 时使用 FILTER(CONTAINS(?%s, \"值\"))。", localName, localName)
		default:
			if fc.Description != "" {
				fmt.Fprintf(&builder, "过滤 %s：%s。", localName, fc.Description)
			}
		}
	}
	if len(constraints.ForbiddenPredicates) > 0 {
		fmt.Fprintf(&builder, "业务规则禁止使用以下谓词/类：%s。", strings.Join(constraints.ForbiddenPredicates, ", "))
	}
	matchedPaths := map[string]ontologymodel.QueryPath{}
	matchedURIs := map[string]bool{}
	for _, match := range matches {
		matchedURIs[match.SubjectClassURI] = true
		for _, projection := range match.Projections {
			matchedURIs[projection.PredicateURI] = true
		}
		for _, path := range match.QueryPaths {
			matchedPaths[path.ID] = path
			matchedURIs[path.PredicateURI] = true
			matchedURIs[path.ToClassURI] = true
		}
	}
	for _, entry := range catalog.AppliedRules {
		if entry.Type != "allow_path" {
			continue
		}
		for _, pathID := range entry.Affected {
			path, ok := matchedPaths[pathID]
			if !ok {
				continue
			}
			predicate := path.PredicateURI
			if idx := strings.LastIndexAny(predicate, "/#"); idx >= 0 {
				predicate = predicate[idx+1:]
			}
			toClass := path.ToClassURI
			if idx := strings.LastIndexAny(toClass, "/#"); idx >= 0 {
				toClass = toClass[idx+1:]
			}
			fmt.Fprintf(&builder, "路径 %s（%s → %s）与本体声明不完全匹配，但已通过实际查询验证，允许使用。", path.ID, predicate, toClass)
			if entry.Detail != "" {
				fmt.Fprintf(&builder, "实测信息：%s。", entry.Detail)
			}
		}
	}
	// Rejected paths are already removed from the catalog, so they are
	// matched by predicate URI against the URIs relevant to the question.
	for _, entry := range catalog.AppliedRules {
		if entry.Type != "reject_path" {
			continue
		}
		for _, uri := range entry.Affected {
			if !matchedURIs[uri] {
				continue
			}
			predicate := uri
			if idx := strings.LastIndexAny(predicate, "/#"); idx >= 0 {
				predicate = predicate[idx+1:]
			}
			fmt.Fprintf(&builder, "路径 %s 经评审不允许使用", predicate)
			if entry.Detail != "" {
				fmt.Fprintf(&builder, "（%s）", entry.Detail)
			}
			builder.WriteString("。请勿在 SPARQL 中使用该路径，如需该数据请改用已验证的替代路径或联系本体管理员。")
		}
	}
	return builder.String()
}
