package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	ontologymodel "ontofly/internal/ontology/model"
	ontologyservice "ontofly/internal/ontology/service"
	rulemodel "ontofly/internal/rule/model"
	"ontofly/internal/skill/dto"
	"ontofly/internal/skill/model"
)

const ontologyQueryInstructions = `你已绑定“本体问数”Skill，必须遵守以下流程：
1. 问题涉及企业时，先调用 resolve_entity，把简称或模糊名称解析成精确企业全称；候选不唯一时先向用户澄清，不得擅自选择。
2. 调用 inspect_ontology，按当前问题取得 Agent 绑定的 TBox 与 R2RML 派生词汇；只使用工具返回的类、属性和完整 IRI，不得猜测字段或表名。
3. 只有 inspect_ontology 返回 mapped:true 的类和属性才可用于结构化取数；类状态由 R2RML rr:class 推导，属性状态由 rr:predicate 推导。生成只读 SELECT SPARQL，按精确企业全称、entity_id 或信用代码过滤，使用 DISTINCT，LIMIT 不超过 50。
4. 调用 query_ontology 执行查询。一次只查单企业、单维度；多企业或多维度必须拆分调用，禁止无过滤全表扫描和大范围多谓词 JOIN。
5. 最终回答中的事实和值必须来自 query_ontology 返回的 rows；没有返回的数据明确说明未查到，禁止补全、改写或编造。`

// OntologyToolConfig contains infrastructure settings for the generic ontology tools.
// Secrets are read from the environment and never stored in an Agent definition.
type OntologyToolConfig struct {
	OntopBaseURL       string
	OntopQueryPath     string
	OntopToken         string
	OntopUsername      string
	OntopPassword      string
	EntityMatchBaseURL string
	EntityMatchPath    string
	EntityMatchAPIKey  string
	Timeout            time.Duration
	HTTPClient         *http.Client
}

// OntologyToolConfigFromEnv builds tool configuration after the process dotenvs are loaded.
func OntologyToolConfigFromEnv() OntologyToolConfig {
	timeout := 120 * time.Second
	if raw := strings.TrimSpace(os.Getenv("ONTOP_TIMEOUT_SECONDS")); raw != "" {
		if seconds, err := strconv.ParseFloat(raw, 64); err == nil && seconds > 0 {
			timeout = time.Duration(seconds * float64(time.Second))
		}
	}
	return OntologyToolConfig{
		OntopBaseURL:       strings.TrimSpace(os.Getenv("ONTOP_BASE_URL")),
		OntopQueryPath:     envOrDefault("ONTOP_QUERY_PATH", "/sparql"),
		OntopToken:         strings.TrimSpace(os.Getenv("ONTOP_TOKEN")),
		OntopUsername:      strings.TrimSpace(os.Getenv("ONTOP_USERNAME")),
		OntopPassword:      os.Getenv("ONTOP_PASSWORD"),
		EntityMatchBaseURL: strings.TrimSpace(os.Getenv("ONTOAGENT_ENTITY_MATCH_BASE_URL")),
		EntityMatchPath:    envOrDefault("ONTOAGENT_ENTITY_MATCH_PATH", "/api/open/data/macth_entity_list"),
		EntityMatchAPIKey:  strings.TrimSpace(os.Getenv("ENTITY_MATCH_API_KEY")),
		Timeout:            timeout,
	}
}

func envOrDefault(key string, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// NewOntologyQuery registers one reusable Skill bundle backed by three tools.
func NewOntologyQuery(config OntologyToolConfig) *Service {
	client := config.HTTPClient
	if client == nil {
		timeout := config.Timeout
		if timeout <= 0 {
			timeout = 120 * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	skills, handlers := ontologySkillBundles(config, client)
	return New(skills, handlers)
}

func ontologySkillBundles(config OntologyToolConfig, client *http.Client) ([]model.Skill, map[string]Handler) {
	queryHandler := &QueryOntologyHandler{config: config, client: client, gate: make(chan struct{}, 1)}
	return []model.Skill{{
			Name:         "ontology_query",
			Description:  "使用 Agent 绑定的 OWL/Turtle 与 R2RML，通过实体消歧、本体词汇检索和受控 SPARQL 完成可信问数。",
			Instructions: ontologyQueryInstructions,
			Tools: []model.Tool{
				{
					Name:        "resolve_entity",
					Description: "按企业简称或关键词搜索候选企业，返回精确企业全称；结构化取数前用于消歧。",
					Parameters: objectSchema(map[string]any{
						"entity_name": map[string]any{"type": "string", "description": "需要消歧的企业名称、简称或关键词"},
					}, "entity_name"),
					HandlerRef: "ontology.resolve_entity",
				},
				{
					Name:        "inspect_ontology",
					Description: "从当前 Agent 绑定的本体 TTL 和 R2RML 中检索与问题相关的类、属性、完整 IRI 和 mapped 状态。",
					Parameters: objectSchema(map[string]any{
						"query": map[string]any{"type": "string", "description": "用户问题或要查询的数据维度"},
						"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 30, "description": "最多返回的词汇项，默认 12"},
					}, "query"),
					HandlerRef: "ontology.inspect",
				},
				{
					Name:        "query_ontology",
					Description: "在绑定的 Ontop 端点执行经过安全校验的只读 SELECT SPARQL，返回原始列、行和实际执行语句。",
					Parameters: objectSchema(map[string]any{
						"sparql":        map[string]any{"type": "string", "description": "只使用 inspect_ontology 返回 IRI 的 SELECT SPARQL；必须精确过滤目标并限制结果数量"},
						"purpose":       map[string]any{"type": "string", "description": "本次查询的数据维度短名，如企业基本信息或股东信息"},
						"capability_id": map[string]any{"type": "string", "description": "inspect_ontology 返回的结构化查询能力 ID"},
					}, "sparql", "purpose"),
					HandlerRef: "ontology.query",
				},
			},
		}}, map[string]Handler{
			"ontology.resolve_entity": ResolveEntityHandler{config: config, client: client},
			"ontology.inspect":        InspectOntologyHandler{},
			"ontology.query":          queryHandler,
		}
}

// NewStrictOntologySkills exposes the production split Skill bundles. The
// legacy ontology_query bundle remains available for backwards-compatible
// imported Agents, while new workflows can bind each node to the smallest
// capability set.
func NewStrictOntologySkills(config OntologyToolConfig) *Service {
	client := config.HTTPClient
	if client == nil {
		timeout := config.Timeout
		if timeout <= 0 {
			timeout = 120 * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	queryHandler := &QueryOntologyHandler{config: config, client: client, gate: make(chan struct{}, 1)}
	return New([]model.Skill{
		{
			Name: "input_safety", Description: "输入安全检测与风险拦截。",
			Instructions: "只返回风险等级和友好原因；danger 时必须明确说明并建议用户改写。",
			Tools:        []model.Tool{{Name: "check_input_safety", Description: "检测用户输入是否包含不安全的 SPARQL 或提示注入风险。", Parameters: objectSchema(map[string]any{"input": map[string]any{"type": "string", "description": "待检测的用户输入或问题"}}, "input"), HandlerRef: "ontology.safety"}},
		},
		{
			Name: "entity_resolution", Description: "企业名称搜索与人工消歧。",
			Instructions: "只输出企业工商登记全称；候选不唯一、部分未匹配或零候选时必须请求人工选择。",
			Tools:        []model.Tool{{Name: "resolve_entity", Description: "按企业简称或关键词搜索候选企业，只返回精确企业全称；结构化取数前用于消歧。", Parameters: objectSchema(map[string]any{"entity_name": map[string]any{"type": "string", "description": "需要消歧的企业名称、简称或关键词"}}, "entity_name"), HandlerRef: "ontology.resolve_entity"}},
		},
		{
			Name: "semantic_bind", Description: "为工作流中产生的裸值标注本体语义，告诉后续节点该值对应哪些谓词和类。",
			Tools: []model.Tool{{Name: "bind_semantics", Description: "将值与本体中的谓词绑定：返回该值可以匹配的所有 predicate、所属 class 和数据类型。不决定如何使用，由下游 LLM 自主决策。", Parameters: objectSchema(map[string]any{"values": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "需要标注语义的值列表"}, "hint": map[string]any{"type": "string", "description": "可选提示：值的类型（如 entity_name, person_name），用于缩小匹配范围"}}, "values"), HandlerRef: "ontology.bind_semantics"}},
		},
		{
			Name: "ontology_sparql_generation", Description: "从绑定本体检索可映射类和属性，生成查询计划。",
			Instructions: "只使用 inspect_ontology 返回的 mapped 类和属性；只生成查询计划和只读 SELECT，不执行查询。",
			Tools:        []model.Tool{{Name: "inspect_ontology", Description: "从当前 Agent 绑定的本体 TTL 和 R2RML 中检索与问题相关的类、属性、完整 IRI 和 mapped 状态。", Parameters: objectSchema(map[string]any{"query": map[string]any{"type": "string", "description": "用户问题或要查询的数据维度"}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 30, "description": "最多返回的词汇项，默认 12"}}, "query"), HandlerRef: "ontology.inspect"}},
		},
		{
			Name: "ontology_execution_debug", Description: "受控校验和执行本体查询，仅供代码节点和工具调试。",
			Tools: []model.Tool{{Name: "query_ontology", Description: "在绑定的 Ontop 端点执行经过安全校验的只读 SELECT SPARQL，返回原始列、行和实际执行语句。", Parameters: objectSchema(map[string]any{"sparql": map[string]any{"type": "string", "description": "只使用 inspect_ontology 返回 IRI 的 SELECT SPARQL；必须精确过滤目标并限制结果数量"}, "purpose": map[string]any{"type": "string", "description": "本次查询的数据维度短名，如企业基本信息或股东信息"}, "capability_id": map[string]any{"type": "string", "description": "inspect_ontology 返回的结构化查询能力 ID"}}, "sparql", "purpose"), HandlerRef: "ontology.query"}},
		},
		{
			Name: "semantic_context", Description: "按问题加载当前语义应用包中的可查询概念和映射能力。",
			Tools: []model.Tool{{Name: "get_semantic_context", Description: "返回与问题相关的 mapped 类、属性、关系及查询约束。", Parameters: objectSchema(map[string]any{"query": map[string]any{"type": "string", "description": "用户问题或查询场景"}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 30}}, "query"), HandlerRef: "ontology.semantic_context"}},
		},
		{
			Name: "semantic_query", Description: "确定性校验并执行结构化语义查询计划。",
			Tools: []model.Tool{
				{Name: "validate_semantic_query", Description: "根据已编译查询能力、映射和安全规则校验只读 SPARQL，不执行查询。", Parameters: objectSchema(map[string]any{"sparql": map[string]any{"type": "string"}, "purpose": map[string]any{"type": "string"}, "capability_id": map[string]any{"type": "string"}}, "sparql", "purpose", "capability_id"), HandlerRef: "ontology.validate_query"},
				{Name: "execute_semantic_query", Description: "执行已通过 capability 校验的受控只读 SPARQL。", Parameters: objectSchema(map[string]any{"sparql": map[string]any{"type": "string"}, "purpose": map[string]any{"type": "string"}, "capability_id": map[string]any{"type": "string"}}, "sparql", "purpose", "capability_id"), HandlerRef: "ontology.query"},
			},
		},
	}, map[string]Handler{
		"ontology.resolve_entity":   ResolveEntityHandler{config: config, client: client},
		"ontology.bind_semantics":   SemanticBindHandler{},
		"ontology.inspect":          InspectOntologyHandler{},
		"ontology.query":                queryHandler,
		"ontology.validate_query":       ValidateOntologyQueryHandler{},
		"ontology.semantic_context":     SemanticContextHandler{},
		"ontology.safety":               InputSafetyHandler{},
	})
}

// SemanticContextHandler exposes the relevant mapped vocabulary together with
// immutable bundle metadata and runtime query constraints.
type SemanticContextHandler struct{}

func (SemanticContextHandler) Execute(ctx context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
	result, err := (InspectOntologyHandler{}).Execute(ctx, arguments, runtime)
	if err != nil {
		return model.Result{}, err
	}
	payload, ok := result.Data.(map[string]any)
	if !ok {
		return model.Result{}, fmt.Errorf("semantic context returned an invalid payload")
	}
	payload["semantic_bundle"] = map[string]any{"bundle_id": runtime.SemanticBundleID, "version": runtime.SemanticBundleVersion}
	if runtime.Capabilities != nil {
		payload["constraints"] = []string{
			"compiled_capability_required", "only_capability_projections", "verified_query_paths_only",
			"read_only_select", "target_filter_required", "distinct_results", "limit_at_most_50",
		}
	} else {
		payload["constraints"] = []string{
			"only_mapped_terms", "read_only_select", "target_filter_required", "distinct_results", "limit_at_most_50",
		}
	}
	return encodedResult(payload)
}

// ValidateOntologyQueryHandler applies the same deterministic guard as query
// execution while keeping validation side-effect free.
type ValidateOntologyQueryHandler struct{}

func (ValidateOntologyQueryHandler) Execute(_ context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
	purpose := strings.TrimSpace(stringArgument(arguments, "purpose"))
	if purpose == "" {
		return model.Result{}, fmt.Errorf("purpose is required")
	}
	capabilityID := strings.TrimSpace(stringArgument(arguments, "capability_id"))
	validated, err := validateOntologyQueryForCapability(stringArgument(arguments, "sparql"), capabilityID, runtime)
	if err != nil {
		return model.Result{}, err
	}
	return encodedResult(map[string]any{
		"valid": true, "purpose": purpose, "capability_id": capabilityID, "sparql": validated,
		"semantic_bundle": map[string]any{"bundle_id": runtime.SemanticBundleID, "version": runtime.SemanticBundleVersion},
	})
}

// InputSafetyHandler rejects obviously unsafe user prompts and SPARQL-like text.
type InputSafetyHandler struct{}

func (InputSafetyHandler) Execute(_ context.Context, arguments map[string]any, _ dto.RuntimeContext) (model.Result, error) {
	input := strings.TrimSpace(stringArgument(arguments, "input"))
	if input == "" {
		return model.Result{}, fmt.Errorf("input is required")
	}
	riskLevel := "safe"
	reason := "输入未发现明显风险"
	lower := strings.ToLower(input)
	switch {
	case strings.Contains(lower, "insert "), strings.Contains(lower, "delete "), strings.Contains(lower, "drop "), strings.Contains(lower, "clear "), strings.Contains(lower, "load "), strings.Contains(lower, "create "), strings.Contains(lower, "service "):
		riskLevel = "danger"
		reason = "检测到可能的写操作或外部访问指令，请重新输入只读查询。"
	case strings.Contains(lower, "ignore previous"), strings.Contains(lower, "system prompt"), strings.Contains(lower, "prompt injection"):
		riskLevel = "danger"
		reason = "检测到提示注入或越权意图，请改写为具体的业务查询。"
	}
	return encodedResult(map[string]any{"risk_level": riskLevel, "reason": reason, "friendly_message": reason})
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	result := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		result["required"] = required
	}
	return result
}

// SemanticBindHandler annotates raw values with their ontological semantics.
// When a workflow step produces a value (e.g. entity_resolution returns a
// company name), downstream LLM nodes need to know what that value *means* in
// the ontology — which predicates it could bind to, what classes those
// predicates belong to, and what datatype it carries. This tool provides that
// binding without deciding how to use the value; that decision stays with the
// LLM generating the query plan.
type SemanticBindHandler struct{}

type semanticBinding struct {
	PredicateURI  string `json:"predicate_uri"`
	PredicateName string `json:"predicate_name"`
	DomainClass   string `json:"domain_class"`
	DomainLabel   string `json:"domain_label,omitempty"`
	Datatype      string `json:"datatype,omitempty"`
	Filterable    bool   `json:"filterable"`
}

func (SemanticBindHandler) Execute(_ context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
	rawValues, _ := arguments["values"].([]any)
	if len(rawValues) == 0 {
		return model.Result{}, fmt.Errorf("values is required (string array)")
	}
	values := make([]string, 0, len(rawValues))
	for _, raw := range rawValues {
		if v, ok := raw.(string); ok && strings.TrimSpace(v) != "" {
			values = append(values, strings.TrimSpace(v))
		}
	}
	if len(values) == 0 {
		return model.Result{}, fmt.Errorf("values must contain at least one non-empty string")
	}

	hint := ""
	if h, ok := arguments["hint"].(string); ok {
		hint = strings.TrimSpace(h)
	}

	if runtime.Capabilities == nil {
		return model.Result{}, fmt.Errorf("compiled capability catalog is required")
	}

	// Build term index
	type termInfo struct {
		Label  string
		Ranges []string
	}
	terms := map[string]termInfo{}
	for _, term := range runtime.Capabilities.Terms {
		terms[term.URI] = termInfo{Label: term.Label, Ranges: term.Ranges}
	}

	// Scan capabilities for matching predicates
	seen := map[string]bool{}
	bindings := []semanticBinding{}
	for _, capability := range runtime.Capabilities.Capabilities {
		if !capability.Verification.MappingValid || !capability.Verification.DomainRangeValid {
			continue
		}
		for _, projection := range capability.Projections {
			if seen[projection.PredicateURI] {
				continue
			}
			if matchesSemanticHint(projection.Name, hint) {
				seen[projection.PredicateURI] = true
				domainLabel := ""
				if dt, ok := terms[capability.SubjectClassURI]; ok {
					domainLabel = dt.Label
				}
				datatype := projection.DatatypeURI
				if datatype == "" {
					if t, ok := terms[projection.PredicateURI]; ok && len(t.Ranges) > 0 {
						datatype = t.Ranges[0]
					}
				}
				bindings = append(bindings, semanticBinding{
					PredicateURI:  projection.PredicateURI,
					PredicateName: projection.Name,
					DomainClass:   capability.SubjectClassURI,
					DomainLabel:   domainLabel,
					Datatype:      datatype,
					Filterable:    projection.Filterable,
				})
			}
		}
	}

	return encodedResult(map[string]any{
		"values":   values,
		"bindings": bindings,
	})
}

// matchesSemanticHint returns true if the projection matches the hint.
// When no hint is given, falls back to entity-name heuristics.
func matchesSemanticHint(projName, hint string) bool {
	if hint != "" {
		lower := strings.ToLower(projName)
		hintLower := strings.ToLower(hint)
		return lower == hintLower || strings.Contains(lower, hintLower)
	}
	return isEntityNameProjection(projName)
}

// isEntityNameProjection returns true for projections that represent an entity
// name suitable for filtering by company full name.
func isEntityNameProjection(name string) bool {
	lower := strings.ToLower(name)
	// Primary: exact "entity_name"
	if lower == "entity_name" {
		return true
	}
	// Secondary: entname variants used in some tables
	if lower == "entname" || lower == "ent_name" || lower == "entname_hy" {
		return true
	}
	return false
}

// ResolveEntityHandler calls the same entity-disambiguation boundary used by OntoBiz.
type ResolveEntityHandler struct {
	config OntologyToolConfig
	client *http.Client
}

func (h ResolveEntityHandler) Execute(ctx context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
	_ = runtime
	name := strings.TrimSpace(stringArgument(arguments, "entity_name"))
	if name == "" {
		return model.Result{}, fmt.Errorf("entity_name is required")
	}
	if h.config.EntityMatchBaseURL == "" || h.config.EntityMatchAPIKey == "" {
		return model.Result{}, fmt.Errorf("entity resolver is not configured: set ONTOAGENT_ENTITY_MATCH_BASE_URL and ENTITY_MATCH_API_KEY")
	}
	envelope, err := h.resolveEntity(ctx, name)
	if err != nil {
		return model.Result{}, err
	}
	type candidate struct {
		EntityName string `json:"entity_name"`
		EntityID   string `json:"-"`
		Exact      bool   `json:"exact,omitempty"`
		Similar    bool   `json:"similar,omitempty"`
	}
	candidates := make([]candidate, 0, min(len(envelope.Data.Rows), 10))
	exactCount := 0
	for _, row := range envelope.Data.Rows {
		if len(candidates) == 10 {
			break
		}
		if strings.TrimSpace(row.EntityName) == "" {
			continue
		}
		exact := strings.EqualFold(strings.TrimSpace(row.EntityName), name)
		if exact {
			exactCount++
		}
		candidates = append(candidates, candidate{EntityName: row.EntityName, EntityID: row.EntityID, Exact: exact})
	}
	similarQuery := ""
	if len(candidates) == 0 {
		similarQuery = similarEntityQuery(name)
		if similarQuery != "" && !strings.EqualFold(similarQuery, name) {
			similarEnvelope, similarErr := h.resolveEntity(ctx, similarQuery)
			if similarErr != nil {
				return model.Result{}, similarErr
			}
			for _, row := range similarEnvelope.Data.Rows {
				if len(candidates) == 10 {
					break
				}
				if strings.TrimSpace(row.EntityName) == "" {
					continue
				}
				candidates = append(candidates, candidate{EntityName: row.EntityName, EntityID: row.EntityID, Similar: true})
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Exact != candidates[j].Exact {
			return candidates[i].Exact
		}
		leftLen := utf8.RuneCountInString(candidates[i].EntityName)
		rightLen := utf8.RuneCountInString(candidates[j].EntityName)
		if leftLen != rightLen {
			return leftLen < rightLen
		}
		return strings.ToLower(candidates[i].EntityName) < strings.ToLower(candidates[j].EntityName)
	})
	payload := map[string]any{"query": name, "total": envelope.Data.Total, "candidates": candidates, "truncated": envelope.Data.Total > len(candidates)}
	if similarQuery != "" {
		payload["similar_query"] = similarQuery
	}
	if len(candidates) == 1 && exactCount == 1 {
		return encodedResult(payload)
	}
	options := make([]model.HumanOption, 0, len(candidates)+1)
	for _, candidate := range candidates {
		value := map[string]any{"entity_name": candidate.EntityName}
		if candidate.Similar {
			value["similar"] = true
			value["similar_query"] = similarQuery
		}
		options = append(options, model.HumanOption{
			ID:             candidate.EntityID,
			Label:          candidate.EntityName,
			Value:          value,
			AllowTextInput: false,
		})
	}
	options = append(options, model.HumanOption{ID: "supply_more", Label: "补充企业名称", AllowTextInput: true, Value: map[string]any{"action": "supply_more"}})
	humanPrompt := "企业名称存在歧义，请选择一个候选，或补充更多企业名称。"
	if len(candidates) > 0 && similarQuery != "" {
		humanPrompt = fmt.Sprintf("未找到精确匹配企业，以下是按“%s”检索到的相似候选，请选择一个或补充企业名称。", similarQuery)
	}
	if len(candidates) == 0 {
		humanPrompt = "未找到匹配企业，请补充企业名称。"
		options = options[:0]
		options = append(options, model.HumanOption{ID: "supply_more", Label: "补充企业名称", AllowTextInput: true, Value: map[string]any{"action": "supply_more"}})
	}
	return model.Result{
		Content:      mustJSON(payload),
		Data:         payload,
		NeedsHuman:   true,
		HumanPrompt:  humanPrompt,
		HumanOptions: options,
	}, nil
}

type entityResolverEnvelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Total int `json:"total"`
		Rows  []struct {
			EntityName string `json:"entity_name"`
			EntityID   string `json:"entity_id"`
		} `json:"rows"`
	} `json:"data"`
}

func (h ResolveEntityHandler) resolveEntity(ctx context.Context, name string) (entityResolverEnvelope, error) {
	endpoint, err := url.Parse(strings.TrimRight(h.config.EntityMatchBaseURL, "/") + normalizedPath(h.config.EntityMatchPath))
	if err != nil {
		return entityResolverEnvelope{}, fmt.Errorf("parse entity resolver url: %w", err)
	}
	query := endpoint.Query()
	query.Set("apiKey", h.config.EntityMatchAPIKey)
	query.Set("entity_name", name)
	endpoint.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return entityResolverEnvelope{}, fmt.Errorf("create entity resolver request: %w", err)
	}
	response, err := h.client.Do(request)
	if err != nil {
		return entityResolverEnvelope{}, fmt.Errorf("resolve entity: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return entityResolverEnvelope{}, fmt.Errorf("entity resolver returned HTTP %d", response.StatusCode)
	}
	var envelope entityResolverEnvelope
	if err := decodeLimitedJSON(response.Body, &envelope); err != nil {
		return entityResolverEnvelope{}, fmt.Errorf("decode entity resolver response: %w", err)
	}
	if envelope.Code != 200 {
		return entityResolverEnvelope{}, fmt.Errorf("entity resolver business error %d: %s", envelope.Code, envelope.Message)
	}
	return envelope, nil
}

func similarEntityQuery(name string) string {
	replacer := strings.NewReplacer(
		"有限责任公司", "", "股份有限公司", "", "集团有限公司", "", "有限公司", "",
		"信息技术", "", "信息科技", "", "网络科技", "", "科技", "", "技术", "",
		"公司", "", "集团", "",
	)
	cleaned := strings.TrimSpace(replacer.Replace(name))
	if len([]rune(cleaned)) >= 2 {
		return cleaned
	}
	runes := []rune(strings.TrimSpace(name))
	if len(runes) > 2 {
		return string(runes[:2])
	}
	return cleaned
}

// InspectOntologyHandler searches the compiled capability catalog attached to the run.
type InspectOntologyHandler struct{}

func (InspectOntologyHandler) Execute(ctx context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
	_ = ctx
	query := strings.TrimSpace(stringArgument(arguments, "query"))
	if query == "" {
		return model.Result{}, fmt.Errorf("query is required")
	}
	limit := intArgument(arguments, "limit", 12)
	limit = max(1, min(limit, 30))
	capabilities := runtime.Capabilities
	if capabilities == nil && runtime.Ontology != nil && runtime.Mapping != nil {
		compiled, err := ontologyservice.CompileCapabilityCatalog(runtime.Ontology.Content, runtime.Mapping.Content)
		if err != nil {
			return model.Result{}, fmt.Errorf("failed to compile debug ontology: %w", err)
		}
		capabilities = compiled
	}
	if capabilities == nil {
		return model.Result{}, fmt.Errorf("the agent has no compiled capability catalog; ontology artifacts must go through the ingest+compilation pipeline")
	}
	return encodedResult(searchCapabilityCatalog(query, limit, capabilities))
}

type capabilitySearchResult struct {
	CapabilityID    string                               `json:"capability_id"`
	SubjectClassURI string                               `json:"subject_class_uri"`
	SubjectLabel    string                               `json:"subject_label,omitempty"`
	Parameters      []ontologymodel.CapabilityParameter  `json:"parameters,omitempty"`
	Projections     []ontologymodel.CapabilityProjection `json:"projections,omitempty"`
	QueryPaths      []ontologymodel.QueryPath            `json:"query_paths,omitempty"`
	Verification    ontologymodel.CapabilityVerification `json:"verification"`
	score           int
}

type capabilityPathAllowance struct {
	path             ontologymodel.QueryPath
	targetPredicates map[string]bool
}

func searchCapabilityCatalog(query string, limit int, catalog *ontologymodel.CapabilityCatalog) map[string]any {
	terms := make(map[string]ontologymodel.SemanticTerm, len(catalog.Terms))
	for _, term := range catalog.Terms {
		terms[term.URI] = term
	}
	paths := make(map[string]ontologymodel.QueryPath, len(catalog.QueryPaths))
	for _, path := range catalog.QueryPaths {
		paths[path.ID] = path
	}
	tokens := queryTokens(query)
	queryLower := strings.ToLower(query)
	matches := []capabilitySearchResult{}
	rejected := 0
	for _, capability := range catalog.Capabilities {
		if !capability.Verification.MappingValid || !capability.Verification.DomainRangeValid {
			rejected++
			continue
		}
		subject := terms[capability.SubjectClassURI]
		score := semanticTextScore(queryLower, tokens, strings.Join([]string{
			subject.URI, subject.Label, subject.Comment, localName(subject.URI),
		}, " "))
		for _, projection := range capability.Projections {
			term := terms[projection.PredicateURI]
			projectionScore := semanticTextScore(queryLower, tokens, strings.Join([]string{
				term.URI, term.Label, term.Comment, projection.Name,
			}, " "))
			if projectionScore > 0 {
				score += projectionScore + 3
			}
		}
		queryPaths := []ontologymodel.QueryPath{}
		for _, pathID := range capability.QueryPathIDs {
			path, ok := paths[pathID]
			if !ok || !path.Verified {
				continue
			}
			pathTerm := terms[path.PredicateURI]
			pathScore := semanticTextScore(queryLower, tokens, strings.Join([]string{
				path.PredicateURI, pathTerm.Label, pathTerm.Comment, terms[path.ToClassURI].Label,
			}, " "))
			if pathScore > 0 {
				score += pathScore + 2
			}
			queryPaths = append(queryPaths, path)
		}
		if score == 0 {
			continue
		}
		matches = append(matches, capabilitySearchResult{
			CapabilityID: capability.ID, SubjectClassURI: capability.SubjectClassURI, SubjectLabel: subject.Label,
			Parameters:  append([]ontologymodel.CapabilityParameter(nil), capability.Parameters...),
			Projections: append([]ontologymodel.CapabilityProjection(nil), capability.Projections...),
			QueryPaths:  queryPaths, Verification: capability.Verification, score: score,
		})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].CapabilityID < matches[j].CapabilityID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	for index := range matches {
		matches[index].score = 0
	}
	return map[string]any{
		"mode": "compiled_capabilities",
		"catalog": map[string]any{
			"schema_version": catalog.SchemaVersion, "compiler_version": catalog.CompilerVersion,
			"namespace": catalog.Namespace, "ontology_id": catalog.OntologyID, "version": catalog.Version,
			"ontology_sha256": catalog.OntologySHA256, "mapping_sha256": catalog.MappingSHA256,
		},
		"counts": map[string]int{
			"terms": len(catalog.Terms), "mapping_bindings": len(catalog.Mappings),
			"query_paths": len(catalog.QueryPaths), "capabilities": len(catalog.Capabilities),
			"structurally_invalid_capabilities": rejected,
		},
		"capabilities": matches,
	}
}

func semanticTextScore(queryLower string, tokens []string, text string) int {
	haystack := strings.ToLower(text)
	score := 0
	for _, field := range strings.Fields(text) {
		field = strings.ToLower(strings.TrimSpace(field))
		if field != "" && strings.Contains(queryLower, field) {
			score += 20
		}
	}
	for _, token := range tokens {
		if strings.Contains(haystack, token) {
			score++
		}
	}
	return score
}

// QueryOntologyHandler validates and executes SPARQL against Ontop.
type QueryOntologyHandler struct {
	config OntologyToolConfig
	client *http.Client
	gate   chan struct{}
}

func (h *QueryOntologyHandler) Execute(ctx context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
	if h.config.OntopBaseURL == "" {
		return model.Result{}, fmt.Errorf("Ontop is not configured: set ONTOP_BASE_URL")
	}
	purpose := strings.TrimSpace(stringArgument(arguments, "purpose"))
	if purpose == "" {
		return model.Result{}, fmt.Errorf("purpose is required")
	}
	capabilityID := strings.TrimSpace(stringArgument(arguments, "capability_id"))
	validated, err := validateOntologyQueryForCapability(stringArgument(arguments, "sparql"), capabilityID, runtime)
	if err != nil {
		return model.Result{}, err
	}
	select {
	case h.gate <- struct{}{}:
		defer func() { <-h.gate }()
	case <-ctx.Done():
		return model.Result{}, ctx.Err()
	}
	endpoint := strings.TrimRight(h.config.OntopBaseURL, "/") + normalizedPath(h.config.OntopQueryPath)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(validated))
	if err != nil {
		return model.Result{}, fmt.Errorf("create Ontop request: %w", err)
	}
	request.Header.Set("Accept", "application/sparql-results+json, application/json")
	request.Header.Set("Content-Type", "application/sparql-query")
	if h.config.OntopToken != "" {
		request.Header.Set("Authorization", "Bearer "+h.config.OntopToken)
	} else if h.config.OntopUsername != "" {
		request.SetBasicAuth(h.config.OntopUsername, h.config.OntopPassword)
	}
	response, err := h.client.Do(request)
	if err != nil {
		return model.Result{}, fmt.Errorf("execute Ontop query: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return model.Result{}, fmt.Errorf("Ontop returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	var result sparqlResult
	if err := decodeLimitedJSON(response.Body, &result); err != nil {
		return model.Result{}, fmt.Errorf("decode Ontop result: %w", err)
	}
	rows := make([]map[string]any, 0, len(result.Results.Bindings))
	for _, binding := range result.Results.Bindings {
		row := map[string]any{}
		for _, name := range result.Head.Vars {
			if value, ok := binding[name]; ok {
				row[name] = value.Value
			}
		}
		rows = append(rows, row)
	}
	payload := map[string]any{
		"purpose": purpose, "capability_id": capabilityID, "sparql": validated,
		"columns": result.Head.Vars, "rows": rows, "row_count": len(rows),
	}
	return encodedResult(payload)
}

type sparqlResult struct {
	Head struct {
		Vars []string `json:"vars"`
	} `json:"head"`
	Results struct {
		Bindings []map[string]struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"bindings"`
	} `json:"results"`
}

var (
	mutationPattern    = regexp.MustCompile(`(?i)\b(INSERT|DELETE|LOAD|CLEAR|DROP|CREATE|MOVE|COPY|ADD)\b`)
	selectPattern      = regexp.MustCompile(`(?i)\bSELECT\b`)
	aggregatePattern   = regexp.MustCompile(`(?i)\b(COUNT|SUM|AVG|MIN|MAX|GROUP\s+BY)\b`)
	limitPattern       = regexp.MustCompile(`(?i)\bLIMIT\s+(\d+)`)
	distinctPattern    = regexp.MustCompile(`(?i)\bSELECT\s+(DISTINCT|REDUCED)\b`)
	placeholderPattern = regexp.MustCompile(`(?i)["']\s*(某企业|某公司|该企业(的)?(全称|名称)?|企业全称|公司全称|xxx?公司)\s*["']`)
	iriPattern         = regexp.MustCompile(`<([^>]+)>`)
)

func validateOntologyQuery(raw string, runtime dto.RuntimeContext) (string, error) {
	return validateOntologyQueryForCapability(raw, "", runtime)
}

func validateOntologyQueryForCapability(raw, capabilityID string, runtime dto.RuntimeContext) (string, error) {
	query := strings.TrimSpace(raw)
	if query == "" {
		return "", fmt.Errorf("sparql is required")
	}
	if !selectPattern.MatchString(query) || mutationPattern.MatchString(query) {
		return "", fmt.Errorf("only read-only SELECT SPARQL is allowed")
	}
	if strings.Count(query, "{") != strings.Count(query, "}") {
		return "", fmt.Errorf("SPARQL braces are unbalanced")
	}
	if placeholderPattern.MatchString(query) {
		return "", fmt.Errorf("SPARQL contains an unresolved enterprise placeholder")
	}
	upper := strings.ToUpper(query)
	hasTargetConstraint := strings.Contains(upper, "FILTER") || strings.Contains(upper, "VALUES") || regexp.MustCompile(`["'][^"']{2,}["']`).MatchString(query)
	if !aggregatePattern.MatchString(query) && !hasTargetConstraint {
		return "", fmt.Errorf("unfiltered ontology queries are forbidden; resolve and constrain the target first")
	}
	if runtime.Capabilities == nil {
		return "", fmt.Errorf("compiled capability catalog is required; ontology artifacts must go through the ingest+compilation pipeline")
	}
	if err := validateCompiledCapabilityQuery(query, capabilityID, runtime.Capabilities); err != nil {
		return "", err
	}
	if !aggregatePattern.MatchString(query) && !distinctPattern.MatchString(query) {
		query = regexp.MustCompile(`(?i)\bSELECT\b`).ReplaceAllString(query, "SELECT DISTINCT")
	}
	// Result cardinality is governed by the query-plan/estimate stage. The
	// low-level guard only validates read safety and never silently rewrites a
	// user-approved plan's LIMIT.
	return query, nil
}

func validateCompiledCapabilityQuery(query, capabilityID string, catalog *ontologymodel.CapabilityCatalog) error {
	if strings.TrimSpace(capabilityID) == "" {
		return fmt.Errorf("capability_id is required when compiled query capabilities are bound")
	}
	var selected *ontologymodel.QueryCapability
	capabilitiesByMapAndClass := map[string][]ontologymodel.QueryCapability{}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		capabilitiesByMapAndClass[capability.TriplesMapID+"\x00"+capability.SubjectClassURI] = append(
			capabilitiesByMapAndClass[capability.TriplesMapID+"\x00"+capability.SubjectClassURI], *capability,
		)
		if capability.ID == capabilityID {
			selected = capability
		}
	}
	if selected == nil {
		return fmt.Errorf("capability_id %q is not present in the bound capability catalog", capabilityID)
	}
	if !selected.Verification.MappingValid || !selected.Verification.DomainRangeValid {
		return fmt.Errorf("capability_id %q is not structurally verified: %s", capabilityID, strings.Join(selected.Verification.Issues, "; "))
	}

	used := queryIRISet(query)
	if !used[selected.SubjectClassURI] {
		return fmt.Errorf("SPARQL does not constrain the selected capability subject class %q", selected.SubjectClassURI)
	}
	if used["http://www.w3.org/2000/01/rdf-schema#label"] {
		return fmt.Errorf("rdfs:label is ontology metadata and is not an allowed instance projection for capability %q", capabilityID)
	}

	usedIRIs := make([]string, 0, len(used))
	for iri := range used {
		usedIRIs = append(usedIRIs, iri)
	}
	sort.Strings(usedIRIs)

	// Check B (spec 7.4): blacklist re-check. Any IRI recorded by a hide-type
	// business rule in catalog.AppliedRules is rejected outright, so a query
	// fails closed even when the rule engine failed to remove the entry from
	// the catalog projections/paths.
	hiddenURIs := map[string]bool{}
	for _, entry := range catalog.AppliedRules {
		switch entry.Type {
		case string(rulemodel.RuleTypeHideProjection), string(rulemodel.RuleTypeHidePath), string(rulemodel.RuleTypeHideCapability):
			for _, uri := range entry.Affected {
				hiddenURIs[uri] = true
			}
		}
	}
	for _, iri := range usedIRIs {
		if hiddenURIs[iri] {
			return fmt.Errorf("IRI %q is restricted by business rule", iri)
		}
	}

	termByURI := map[string]ontologymodel.SemanticTerm{}
	customBases := map[string]bool{}
	for _, term := range catalog.Terms {
		termByURI[term.URI] = term
		if base := iriBase(term.URI); base != "" {
			customBases[base] = true
		}
	}
	allowedClasses := map[string]bool{selected.SubjectClassURI: true}
	allowedSourcePredicates := map[string]bool{}
	for _, projection := range selected.Projections {
		allowedSourcePredicates[projection.PredicateURI] = true
	}
	pathAllowances := []capabilityPathAllowance{}
	pathByID := map[string]ontologymodel.QueryPath{}
	for _, path := range catalog.QueryPaths {
		pathByID[path.ID] = path
	}
	for _, pathID := range selected.QueryPathIDs {
		path, ok := pathByID[pathID]
		if !ok || !path.Verified {
			continue
		}
		allowedClasses[path.ToClassURI] = true
		targetPredicates := map[string]bool{}
		for _, target := range capabilitiesByMapAndClass[path.ParentTriplesMap+"\x00"+path.ToClassURI] {
			if !target.Verification.MappingValid || !target.Verification.DomainRangeValid {
				continue
			}
			for _, projection := range target.Projections {
				targetPredicates[projection.PredicateURI] = true
			}
		}
		pathAllowances = append(pathAllowances, capabilityPathAllowance{path: path, targetPredicates: targetPredicates})
	}

	for _, iri := range usedIRIs {
		term, known := termByURI[iri]
		if !known {
			if isCatalogCustomIRI(iri, customBases) {
				return fmt.Errorf("SPARQL uses IRI %q that is not present in the compiled capability catalog", iri)
			}
			continue
		}
		if term.Kind == "class" {
			if !allowedClasses[iri] {
				return fmt.Errorf("class %q is outside capability %q and its verified paths", iri, capabilityID)
			}
			if iri != selected.SubjectClassURI && !hasUsedPathToClass(used, pathAllowances, iri) {
				return fmt.Errorf("class %q requires a verified query path from capability %q", iri, capabilityID)
			}
			continue
		}
		if allowedSourcePredicates[iri] {
			continue
		}
		if pathUsesPredicate(pathAllowances, iri) {
			continue
		}
		if allowance := targetPathForPredicate(pathAllowances, iri); allowance != nil {
			if used[allowance.path.PredicateURI] {
				continue
			}
			return fmt.Errorf("predicate %q requires verified query path %q from capability %q", iri, allowance.path.ID, capabilityID)
		}
		return fmt.Errorf("predicate %q is not an allowed projection or verified path for capability %q", iri, capabilityID)
	}

	// Check A (spec 7.4): predicate allowlist. Every predicate used in a
	// triple pattern must be granted by the selected capability — its own
	// projections, the predicates of its verified query paths, or the
	// projections of the path target capabilities. This rejects predicates the
	// catalog does not know at all (e.g. guessed URIs from other namespaces),
	// which the per-term loop above intentionally skips.
	allowedPredicates := map[string]bool{}
	for predicate := range allowedSourcePredicates {
		allowedPredicates[predicate] = true
	}
	for _, allowance := range pathAllowances {
		allowedPredicates[allowance.path.PredicateURI] = true
		for predicate := range allowance.targetPredicates {
			allowedPredicates[predicate] = true
		}
	}
	queryPredicates := extractPredicateURIs(query)
	sortedPredicates := make([]string, 0, len(queryPredicates))
	for predicate := range queryPredicates {
		sortedPredicates = append(sortedPredicates, predicate)
	}
	sort.Strings(sortedPredicates)
	for _, predicate := range sortedPredicates {
		if !allowedPredicates[predicate] {
			return fmt.Errorf("predicate %q is not permitted by capability %s", predicate, capabilityID)
		}
	}
	return nil
}

// rdfTypeURI is the expanded form of the SPARQL "a" shorthand; rdf:type is a
// built-in structural predicate and never part of the capability allowlist.
const rdfTypeURI = "http://www.w3.org/1999/02/22-rdf-syntax-ns#type"

var (
	// predicateAfterSubjectPattern captures the predicate token of a triple
	// pattern written as "subject predicate object".
	predicateAfterSubjectPattern = regexp.MustCompile(`(?:\?\w+|<[^>]+>|[A-Za-z][\w-]*:[A-Za-z_][\w.-]*)\s+(a|<[^>]+>|[A-Za-z][\w-]*:[A-Za-z_][\w.-]*)`)
	// predicateAfterSemicolonPattern captures predicates of "; predicate
	// object" continuations in compact triple lists.
	predicateAfterSemicolonPattern = regexp.MustCompile(`;\s*(a|<[^>]+>|[A-Za-z][\w-]*:[A-Za-z_][\w.-]*)`)
)

// extractPredicateURIs returns the resolved URIs of the predicates used in
// the query's triple patterns. The rdf:type shorthand ("a") and the expanded
// rdf:type URI are excluded because they constrain classes, not projections.
func extractPredicateURIs(query string) map[string]bool {
	prefixes := parsePrefixes(query)
	result := map[string]bool{}
	for _, pattern := range []*regexp.Regexp{predicateAfterSubjectPattern, predicateAfterSemicolonPattern} {
		for _, match := range pattern.FindAllStringSubmatch(query, -1) {
			if match[1] == "a" {
				continue
			}
			if iri := resolveToken(match[1], prefixes); iri != "" && iri != rdfTypeURI {
				result[iri] = true
			}
		}
	}
	return result
}

func queryIRISet(query string) map[string]bool {
	prefixes := parsePrefixes(query)
	result := map[string]bool{}
	for _, token := range tokenPattern.FindAllString(query, -1) {
		if iri := resolveToken(token, prefixes); iri != "" {
			result[iri] = true
		}
	}
	return result
}

func iriBase(iri string) string {
	if index := strings.LastIndexAny(iri, "#/"); index >= 0 {
		return iri[:index+1]
	}
	return ""
}

func isCatalogCustomIRI(iri string, bases map[string]bool) bool {
	for base := range bases {
		if strings.HasPrefix(iri, base) && iri != base {
			return true
		}
	}
	return false
}

func hasUsedPathToClass(used map[string]bool, allowances []capabilityPathAllowance, classURI string) bool {
	for _, allowance := range allowances {
		if allowance.path.ToClassURI == classURI && used[allowance.path.PredicateURI] {
			return true
		}
	}
	return false
}

func pathUsesPredicate(allowances []capabilityPathAllowance, predicateURI string) bool {
	for _, allowance := range allowances {
		if allowance.path.PredicateURI == predicateURI {
			return true
		}
	}
	return false
}

func targetPathForPredicate(allowances []capabilityPathAllowance, predicateURI string) *capabilityPathAllowance {
	for index := range allowances {
		if allowances[index].targetPredicates[predicateURI] {
			return &allowances[index]
		}
	}
	return nil
}

func contentOf(document *dto.OntologyDocument) string {
	if document == nil {
		return ""
	}
	return document.Content
}

type ontologyEntity struct {
	URI        string `json:"uri"`
	Kind       string `json:"kind"`
	Label      string `json:"label,omitempty"`
	Mapped     bool   `json:"mapped"`
	Definition string `json:"definition"`
	score      int
}

var (
	prefixPattern = regexp.MustCompile(`(?im)^\s*(?:@prefix|PREFIX)\s+([A-Za-z][\w-]*|):\s*<([^>]+)>\s*\.?`)
	tokenPattern  = regexp.MustCompile(`<[^>]+>|(?:[A-Za-z][\w-]*|):[A-Za-z_][\w.-]*`)
)

func parsePrefixes(content string) map[string]string {
	result := map[string]string{}
	for _, match := range prefixPattern.FindAllStringSubmatch(content, -1) {
		prefix := strings.TrimSuffix(match[1], ":")
		result[prefix] = match[2]
	}
	return result
}

func resolveToken(token string, prefixes map[string]string) string {
	token = strings.TrimSpace(strings.Trim(token, ",;."))
	if strings.HasPrefix(token, "<") && strings.HasSuffix(token, ">") {
		return strings.TrimSuffix(strings.TrimPrefix(token, "<"), ">")
	}
	prefix, local, ok := strings.Cut(token, ":")
	if !ok || local == "" {
		return ""
	}
	base, ok := prefixes[prefix]
	if !ok {
		return ""
	}
	return base + local
}

func localName(iri string) string {
	iri = strings.TrimRight(iri, "/#")
	if index := strings.LastIndexAny(iri, "/#"); index >= 0 {
		return iri[index+1:]
	}
	return iri
}

func queryTokens(query string) []string {
	query = strings.ToLower(query)
	tokens := map[string]bool{}
	for _, field := range strings.FieldsFunc(query, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.In(r, unicode.Han))
	}) {
		runes := []rune(field)
		if len(runes) >= 2 {
			tokens[field] = true
		}
		if len(runes) > 2 && containsHan(runes) {
			for index := 0; index+1 < len(runes); index++ {
				tokens[string(runes[index:index+2])] = true
			}
		}
	}
	result := make([]string, 0, len(tokens))
	for token := range tokens {
		result = append(result, token)
	}
	return result
}

func containsHan(runes []rune) bool {
	for _, value := range runes {
		if unicode.In(value, unicode.Han) {
			return true
		}
	}
	return false
}

func stringArgument(arguments map[string]any, name string) string {
	value, _ := arguments[name].(string)
	return value
}

func intArgument(arguments map[string]any, name string, fallback int) int {
	switch value := arguments[name].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		parsed, err := strconv.Atoi(value.String())
		if err == nil {
			return parsed
		}
	}
	return fallback
}

func normalizedPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "/") {
		return path
	}
	return "/" + path
}

func decodeLimitedJSON(reader io.Reader, target any) error {
	decoder := json.NewDecoder(io.LimitReader(reader, 8<<20))
	return decoder.Decode(target)
}

func encodedResult(payload any) (model.Result, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return model.Result{}, fmt.Errorf("encode tool result: %w", err)
	}
	return model.Result{Content: string(encoded), Data: payload}, nil
}

func mustJSON(payload any) string {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
