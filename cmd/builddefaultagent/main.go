// Command builddefaultagent creates the reproducible default ontology-backed
// data-query Agent from a trusted TBox and R2RML pair.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"ontofly/internal/agentdsl/model"
)

const queryPlanPrompt = `依据输入中的 question、entity_names 和 semantic_context 选择一个已编译查询能力，生成一个查询维度的只读 SPARQL；不要输出 entity_id，不执行查询。
如果用户问题过于宽泛，例如“这家公司怎么样”“介绍一下”“如何评价”，不要追问，默认从以下五个维度切入：工商信息、股东、风险、经营状态、注册资本。
只能选择 semantic_context.capabilities 中 verification 已通过的一个 capability；原样输出其 capability_id，只使用该能力的 subject_class_uri、parameters、projections，以及其 query_paths 中 verified=true 的路径。禁止自行猜测 IRI 或 join。
输出 capability_id、purpose 和 sparql；SPARQL 必须使用 entity_names 精确过滤企业、使用 DISTINCT、LIMIT 不超过 50，禁止无过滤全表扫描。`

func main() {
	ontologyPath := flag.String("ontology", os.Getenv("ONTOBIZ_ONTOLOGY_TTL"), "path to the ontology Turtle file")
	mappingPath := flag.String("mapping", os.Getenv("ONTOBIZ_MAPPING_TTL"), "path to the R2RML Turtle file")
	outputPath := flag.String("output", "examples/default_data_query_agent.json", "generated Agent DSL path")
	flag.Parse()

	if *ontologyPath == "" || *mappingPath == "" {
		fatalf("both -ontology and -mapping are required (used only to verify paths exist)")
	}
	ontologyBytes := mustRead(*ontologyPath)
	mappingBytes := mustRead(*mappingPath)
	ontologySHA256 := sha256String(string(ontologyBytes))
	mappingSHA256 := sha256String(string(mappingBytes))
	definition := model.AgentDefinition{
		OntologyFile: &model.TTLFile{
			FileName:  filepath.Base(*ontologyPath),
			MediaType: "text/turtle",
			Content:   string(ontologyBytes),
			SHA256:    ontologySHA256,
		},
		MappingFile: &model.TTLFile{
			FileName:  filepath.Base(*mappingPath),
			MediaType: "text/turtle",
			Content:   string(mappingBytes),
			SHA256:    mappingSHA256,
		},
		ID:                "default-data-query-agent",
		Viewport:          &model.Viewport{X: 80, Y: 160, Zoom: 1},
		SemanticBundleRef: &model.SemanticBundleReference{BundleID: "ontobiz-enterprise-query", Version: "1"},
		OntologyRef:       &model.OntologyReference{Namespace: "default", OntologyID: "ontobiz-enterprise", Version: "1"},
		OntologyBinding: &model.OntologyBinding{
			OntologyID: "ontobiz-enterprise",
			Version:    "1",
			MappingIDs: []string{"ontobiz-enterprise-mapping"},
		},
		Nodes: []model.Node{
			{
				ID: "trigger", Type: model.NodeTypeTrigger, Position: &model.Position{X: 80, Y: 220},
				TriggerConfig: &model.TriggerConfig{InputVariable: "query", InputType: "string"},
			},
			{ID: "safety", Type: model.NodeTypeTool, Position: &model.Position{X: 360, Y: 220}, ToolConfig: &model.ToolConfig{SkillID: "input_safety", ToolName: "check_input_safety", Inputs: []model.VariableBinding{{Name: "input", Selector: model.Selector{"sys", "input"}}}, TimeoutMS: 5000}},
			{ID: "risk_branch", Type: model.NodeTypeIfElse, Position: &model.Position{X: 640, Y: 220}, IfElseConfig: &model.IfElseConfig{Cases: []model.ConditionCase{{ID: "safe", Conditions: []model.Condition{{Selector: model.Selector{"safety", "data", "risk_level"}, Operator: "equals", Value: "safe"}}}}, ElseCaseID: "danger"}},
			{ID: "danger", Type: model.NodeTypeCode, Position: &model.Position{X: 900, Y: 80}, CodeConfig: &model.CodeConfig{Language: "javascript", Code: `function main() { return { answer: "这个请求可能涉及不安全的数据操作，请调整问题后重新输入。" }; }`, Outputs: map[string]model.ValueSchema{"answer": {Type: "string"}}}},
			{ID: "entity_resolution", Type: model.NodeTypeAgent, Position: &model.Position{X: 900, Y: 300}, AgentConfig: &model.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-flash", Temperature: 0, SystemPrompt: "只识别并消歧输入中的企业名称；必须调用企业名称搜索工具核验，多候选或部分未匹配时必须 HITL。严格输出 JSON 对象，格式为 {\"entity_names\":[\"企业全称\"]}，禁止输出裸数组或其他字段。", InputMappings: []model.VariableBinding{{Name: "entity_name", Selector: model.Selector{"sys", "input"}}}, StructuredOutput: model.StructuredOutput{Enabled: true, Schema: model.ValueSchema{Type: "map", Properties: map[string]model.ValueSchema{"entity_names": {Type: "list", Items: &model.ValueSchema{Type: "string"}}}}}, SkillIDs: []string{"entity_resolution"}, HITL: true, MemoryConfig: model.MemoryConfig{Configured: true, Enabled: false}}},
			{ID: "semantic_context", Type: model.NodeTypeTool, Position: &model.Position{X: 1180, Y: 300}, ToolConfig: &model.ToolConfig{SkillID: "semantic_context", ToolName: "get_semantic_context", Inputs: []model.VariableBinding{{Name: "query", Selector: model.Selector{"sys", "input"}}, {Name: "limit", Source: "constant", Value: 30}}, TimeoutMS: 5000}},
			{ID: "query_plan", Type: model.NodeTypeAgent, Position: &model.Position{X: 1460, Y: 300}, AgentConfig: &model.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-flash", Temperature: 0, SystemPrompt: queryPlanPrompt, InputMappings: []model.VariableBinding{{Name: "question", Selector: model.Selector{"sys", "input"}}, {Name: "entity_names", Selector: model.Selector{"entity_resolution", "structured_output", "entity_names"}}, {Name: "semantic_context", Selector: model.Selector{"semantic_context", "data"}}}, StructuredOutput: model.StructuredOutput{Enabled: true, Schema: model.ValueSchema{Type: "map", Properties: map[string]model.ValueSchema{"capability_id": {Type: "string"}, "purpose": {Type: "string"}, "sparql": {Type: "string"}}}}, MCPServerIDs: []string{"ontology-service"}}},
			{ID: "validate_query", Type: model.NodeTypeTool, Position: &model.Position{X: 1740, Y: 300}, ToolConfig: &model.ToolConfig{SkillID: "semantic_query", ToolName: "validate_semantic_query", Inputs: []model.VariableBinding{{Name: "capability_id", Selector: model.Selector{"query_plan", "structured_output", "capability_id"}}, {Name: "purpose", Selector: model.Selector{"query_plan", "structured_output", "purpose"}}, {Name: "sparql", Selector: model.Selector{"query_plan", "structured_output", "sparql"}}}, TimeoutMS: 5000}},
			{ID: "execute", Type: model.NodeTypeTool, Position: &model.Position{X: 2020, Y: 300}, ToolConfig: &model.ToolConfig{SkillID: "semantic_query", ToolName: "execute_semantic_query", Inputs: []model.VariableBinding{{Name: "capability_id", Selector: model.Selector{"validate_query", "data", "capability_id"}}, {Name: "purpose", Selector: model.Selector{"validate_query", "data", "purpose"}}, {Name: "sparql", Selector: model.Selector{"validate_query", "data", "sparql"}}}, TimeoutMS: 120000}},
			{ID: "summarize", Type: model.NodeTypeAgent, Position: &model.Position{X: 2300, Y: 300}, AgentConfig: &model.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-flash", Temperature: 0.2, SystemPrompt: "只依据 query_result 总结，结论优先，必要时用 Markdown 表格，不编造事实。", InputMappings: []model.VariableBinding{{Name: "query_result", Selector: model.Selector{"execute", "data"}}}}},
			{ID: "result_merge", Type: model.NodeTypeAggregator, Position: &model.Position{X: 2580, Y: 220}, AggregatorConfig: &model.AggregatorConfig{Variables: []model.Selector{{"danger", "answer"}, {"summarize", "text"}}, OutputType: "any"}},
			{ID: "end", Type: model.NodeTypeEnd, Position: &model.Position{X: 2860, Y: 220}},
		},
		Edges: []model.Edge{{From: "trigger", To: "safety"}, {From: "safety", To: "risk_branch"}, {From: "risk_branch", To: "danger", SourceHandle: "danger"}, {From: "risk_branch", To: "entity_resolution", SourceHandle: "safe"}, {From: "danger", To: "result_merge"}, {From: "entity_resolution", To: "semantic_context"}, {From: "semantic_context", To: "query_plan"}, {From: "query_plan", To: "validate_query"}, {From: "validate_query", To: "execute"}, {From: "execute", To: "summarize"}, {From: "summarize", To: "result_merge"}, {From: "result_merge", To: "end"}},
	}
	encoded, err := json.MarshalIndent(definition, "", "  ")
	if err != nil {
		fatalf("encode agent: %v", err)
	}
	encoded = append(encoded, '\n')
	if err := os.MkdirAll(filepath.Dir(*outputPath), 0o755); err != nil {
		fatalf("create output directory: %v", err)
	}
	if err := os.WriteFile(*outputPath, encoded, 0o644); err != nil {
		fatalf("write %s: %v", *outputPath, err)
	}
	fmt.Printf("generated %s (%d bytes)\n", *outputPath, len(encoded))
}

func mustRead(path string) []byte {
	content, err := os.ReadFile(path)
	if err != nil {
		fatalf("read %s: %v", path, err)
	}
	return content
}

func fatalf(format string, arguments ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", arguments...)
	os.Exit(1)
}

func sha256String(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
