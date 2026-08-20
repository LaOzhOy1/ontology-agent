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

// searchOntologyResult is the search_ontology payload: lightweight summaries
// of the catalog entries matching the keywords, without full details.
type searchOntologyResult struct {
	Capabilities []searchCapabilitySummary `json:"capabilities"`
	Terms        []searchTermSummary       `json:"terms"`
	Paths        []searchPathSummary       `json:"paths"`
}

type searchCapabilitySummary struct {
	CapabilityID    string                 `json:"capability_id"`
	SubjectClassURI string                 `json:"subject_class_uri"`
	SubjectLabel    string                 `json:"subject_label,omitempty"`
	ProjectionNames []string               `json:"projection_names"`
	Paths           []searchCapabilityPath `json:"paths,omitempty"`
}

type searchCapabilityPath struct {
	PathID    string `json:"path_id"`
	Predicate string `json:"predicate"`
	From      string `json:"from"`
	To        string `json:"to"`
	Verified  bool   `json:"verified"`
}

type searchTermSummary struct {
	URI   string `json:"uri"`
	Label string `json:"label,omitempty"`
	Kind  string `json:"kind"`
}

type searchPathSummary struct {
	PathID         string `json:"path_id"`
	PredicateURI   string `json:"predicate_uri"`
	PredicateLabel string `json:"predicate_label,omitempty"`
	FromClass      string `json:"from_class"`
	ToClass        string `json:"to_class"`
	Verified       bool   `json:"verified"`
}

// SearchOntologyTool implements search_ontology: a targeted, lightweight
// keyword search over capabilities, terms, or query paths, for the model to
// narrow down the semantics before fetching full details.
type SearchOntologyTool struct {
	deps Deps
}

// NewSearchOntologyTool wires the tool with its shared dependencies.
func NewSearchOntologyTool(deps Deps) *SearchOntologyTool {
	return &SearchOntologyTool{deps: deps}
}

// Definition returns the tools/list entry of search_ontology.
func (t *SearchOntologyTool) Definition() mcpserver.ToolDefinition {
	return mcpserver.ToolDefinition{
		Name:        "search_ontology",
		Description: "按关键词定向检索本体语义（查询能力、术语、查询路径），返回瘦身摘要。适合先粗查再用 get_capability_detail 拿详情。",
		InputSchema: objectSchema(map[string]any{
			"ontology_id": map[string]any{"type": "string", "description": "本体 ID（来自 Agent 绑定配置）"},
			"version":     map[string]any{"type": "string", "description": "本体版本号，空值表示使用最新版本"},
			"mapping_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "选中的数据映射文件 ID 列表（来自 Agent 绑定配置）"},
			"keywords":    map[string]any{"type": "string", "description": "检索关键词（属性、关系或类名，中英文均可）"},
			"kind":        map[string]any{"type": "string", "enum": []string{"capability", "term", "path"}, "description": "检索维度：capability=查询能力，term=术语，path=查询路径；缺省检索全部"},
			"limit":       map[string]any{"type": "number", "description": "每个维度返回的最大条数，默认 8，上限 20"},
		}, "ontology_id", "mapping_ids", "keywords"),
	}
}

// Call loads the rule-enhanced catalog and scores the requested dimensions.
func (t *SearchOntologyTool) Call(ctx context.Context, arguments map[string]any) (any, error) {
	keywords := stringArgument(arguments, "keywords")
	if keywords == "" {
		return nil, fmt.Errorf("keywords is required")
	}
	kind := stringArgument(arguments, "kind")
	if kind != "" && kind != "capability" && kind != "term" && kind != "path" {
		return nil, fmt.Errorf("kind must be one of capability, term, path")
	}
	limit := 8
	if value, ok := arguments["limit"].(float64); ok && value > 0 {
		limit = int(value)
	}
	if limit > 20 {
		limit = 20
	}
	catalog, err := t.deps.loadCatalog(ctx, stringArgument(arguments, "ontology_id"), stringArgument(arguments, "version"), stringListArgument(arguments, "mapping_ids"))
	if err != nil {
		return nil, err
	}

	result := searchOntologyResult{
		Capabilities: []searchCapabilitySummary{},
		Terms:        []searchTermSummary{},
		Paths:        []searchPathSummary{},
	}
	if kind == "" || kind == "capability" {
		result.Capabilities = searchCapabilities(keywords, limit, catalog)
	}
	if kind == "" || kind == "term" {
		result.Terms = searchTerms(keywords, limit, catalog)
	}
	if kind == "" || kind == "path" {
		result.Paths = searchPaths(keywords, limit, catalog)
	}
	return result, nil
}

// searchCapabilities reuses the catalog search scoring and projects each
// match into a slim summary (projection names and verified paths only).
func searchCapabilities(keywords string, limit int, catalog *ontologymodel.CapabilityCatalog) []searchCapabilitySummary {
	search := ontologyquery.SearchCapabilityCatalog(keywords, limit, catalog)
	matches, _ := search["capabilities"].([]ontologyquery.CapabilitySearchResult)
	summaries := make([]searchCapabilitySummary, 0, len(matches))
	for _, match := range matches {
		names := make([]string, 0, len(match.Projections))
		for _, projection := range match.Projections {
			names = append(names, projection.Name)
		}
		paths := make([]searchCapabilityPath, 0, len(match.QueryPaths))
		for _, path := range match.QueryPaths {
			paths = append(paths, searchCapabilityPath{
				PathID:    path.ID,
				Predicate: ontologyquery.LocalName(path.PredicateURI),
				From:      ontologyquery.LocalName(path.FromClassURI),
				To:        ontologyquery.LocalName(path.ToClassURI),
				Verified:  path.Verified,
			})
		}
		summaries = append(summaries, searchCapabilitySummary{
			CapabilityID:    match.CapabilityID,
			SubjectClassURI: match.SubjectClassURI,
			SubjectLabel:    match.SubjectLabel,
			ProjectionNames: names,
			Paths:           paths,
		})
	}
	return summaries
}

// searchTerms scores every term by its URI, label, comment, and local name,
// returning the top matches in descending score order.
func searchTerms(keywords string, limit int, catalog *ontologymodel.CapabilityCatalog) []searchTermSummary {
	queryLower := strings.ToLower(keywords)
	tokens := ontologyquery.QueryTokens(keywords)
	type scored struct {
		term  ontologymodel.SemanticTerm
		score int
	}
	ranked := []scored{}
	for _, term := range catalog.Terms {
		score := ontologyquery.SemanticTextScore(queryLower, tokens, strings.Join([]string{
			term.URI, term.Label, term.Comment, ontologyquery.LocalName(term.URI),
		}, " "))
		if score > 0 {
			ranked = append(ranked, scored{term: term, score: score})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].term.URI < ranked[j].term.URI
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	summaries := make([]searchTermSummary, 0, len(ranked))
	for _, entry := range ranked {
		summaries = append(summaries, searchTermSummary{URI: entry.term.URI, Label: entry.term.Label, Kind: entry.term.Kind})
	}
	return summaries
}

// searchPaths scores verified query paths by the predicate label/comment and
// the labels of both endpoint classes. Unverified paths never surface here;
// paths flipped to verified by an allow_path rule do.
func searchPaths(keywords string, limit int, catalog *ontologymodel.CapabilityCatalog) []searchPathSummary {
	termByURI := make(map[string]ontologymodel.SemanticTerm, len(catalog.Terms))
	for _, term := range catalog.Terms {
		termByURI[term.URI] = term
	}
	queryLower := strings.ToLower(keywords)
	tokens := ontologyquery.QueryTokens(keywords)
	type scored struct {
		path  ontologymodel.QueryPath
		score int
	}
	ranked := []scored{}
	for _, path := range catalog.QueryPaths {
		if !path.Verified {
			continue
		}
		predicate := termByURI[path.PredicateURI]
		score := ontologyquery.SemanticTextScore(queryLower, tokens, strings.Join([]string{
			path.PredicateURI, predicate.Label, predicate.Comment, ontologyquery.LocalName(path.PredicateURI),
			termByURI[path.FromClassURI].Label, termByURI[path.ToClassURI].Label,
		}, " "))
		if score > 0 {
			ranked = append(ranked, scored{path: path, score: score})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].path.ID < ranked[j].path.ID
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	summaries := make([]searchPathSummary, 0, len(ranked))
	for _, entry := range ranked {
		summaries = append(summaries, searchPathSummary{
			PathID:         entry.path.ID,
			PredicateURI:   entry.path.PredicateURI,
			PredicateLabel: termByURI[entry.path.PredicateURI].Label,
			FromClass:      ontologyquery.LocalName(entry.path.FromClassURI),
			ToClass:        ontologyquery.LocalName(entry.path.ToClassURI),
			Verified:       entry.path.Verified,
		})
	}
	return summaries
}

var _ mcpserver.Tool = (*SearchOntologyTool)(nil)
