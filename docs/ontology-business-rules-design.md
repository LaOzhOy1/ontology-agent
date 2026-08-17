# OntoFly 业务规则层设计方案

> **问题背景**：SemanticBundleRef 设计意图是"ontology + mapping + ruleset"三元组，但当前只实现了前两者，ruleset 层完全未落地。
>
> **核心挑战**：需要在保持"结构化 CapabilityCatalog"契约的前提下，增加业务约束规则的表达和应用能力。

---

## 问题分析

### 当前状态

```
设计意图（注释）：ontology + mapping + ruleset
实际实现：ontology + mapping ✅
         ruleset ❌（SemanticBundleRef 只有 BundleID/Version，没有解析规则）
```

**证据**：
- `internal/agentdsl/model/definition.go:43-49` - 注释写明 "ruleset combination"
- `internal/ontology/model/ruleset.go` - RuleSet 模型存在但未集成
- `internal/ontology/service/capability_compiler.go:39-42` - `compileCapabilityCatalog` 无 ruleset 参数
- `internal/skill/service/ontology.go:200,230` - semantic_bundle 只是装饰性字段

### 业务需求分类

根据现有代码 (`internal/ontology/model/ruleset.go`) 和实际场景，规则可分为三类：

| 规则类型 | 应用时机 | 典型场景 | 实现复杂度 |
|---------|---------|---------|-----------|
| **A. 编译期结构约束** | 摄取时，修改 CapabilityCatalog | 禁用路径、禁止过滤、弃用能力 | 低 |
| **B. 运行期 SQL 改写** | 查询执行时，注入 SQL 子句 | 多租户隔离、权限过滤、脱敏 | 中 |
| **C. 查询规划提示** | SPARQL 重写时，影响 Ontop 行为 | JOIN 顺序、索引提示、物化视图 | 高 |

---

## 推荐方案：分层规则架构

### 架构原则

1. **分离关注点**：编译期规则 vs 运行期规则
2. **保持契约**：CapabilityCatalog 仍是唯一结构化输出
3. **渐进实施**：优先 A 类（低成本高价值），B/C 类按需
4. **向后兼容**：无 ruleset 时降级为当前行为

### 架构图

```
Ontology + Mapping + RuleSet
           ↓
   parseAndSanitize (parser.go)
           ↓
   compileCapabilityCatalog (capability_compiler.go)
           ↓
   【新增】applyBusinessRules (rule_compiler.go)
           ↓
   CapabilityCatalog (含规则元数据)
           ↓
   ┌─────────────────┬─────────────────┐
   │                 │                 │
编译期标记         运行期规则        查询规划提示
(Capability 字段)  (RuntimeHints)   (Ontop 配置)
```

---

## 方案 A：编译期结构约束（优先实现）

### 设计目标

在 **摄取阶段** 将规则应用到 CapabilityCatalog，运行时直接消费修改后的结构。

### 规则类型

#### A1. 禁用查询路径

**场景**：某些 JOIN 路径结构合法但业务禁用（性能差、数据敏感等）

```json
{
  "id": "rule001",
  "type": "disable_path",
  "target_iris": ["http://example.com/onto#hasSalary"],
  "reason": "salary path is disabled for privacy"
}
```

**应用方式**：标记 `QueryPath.Verified = false`，追加 `Issues`

#### A2. 禁止投影属性过滤

**场景**：某些属性可查询但不能用作 WHERE 条件（索引缺失、全表扫描风险）

```json
{
  "id": "rule002",
  "type": "forbid_projection_filter",
  "target_iris": ["http://example.com/onto#description"],
  "reason": "description is not indexed, cannot be filtered"
}
```

**应用方式**：设置 `CapabilityProjection.Filterable = false`

#### A3. 强制实体过滤

**场景**：查询某类时必须带特定过滤（防止全表扫描）

```json
{
  "id": "rule003",
  "type": "require_entity_filter",
  "target_iris": ["http://example.com/onto#Transaction"],
  "reason": "Transaction queries must filter by date range",
  "params": {
    "required_projection": "http://example.com/onto#transactionDate"
  }
}
```

**应用方式**：在 `QueryCapability` 新增 `RequiredFilters []string` 字段

#### A4. 弃用能力标记

**场景**：某个 capability 仍可用但不推荐（迁移期、性能差）

```json
{
  "id": "rule004",
  "type": "deprecate_capability",
  "target_iris": ["http://example.com/onto#LegacyEntity"],
  "reason": "Use NewEntity instead, this will be removed in v2.0"
}
```

**应用方式**：在 `QueryCapability` 新增 `Deprecated bool` 和 `DeprecationMessage string` 字段

### 数据模型扩展

#### CapabilityCatalog 扩展

```go
type CapabilityCatalog struct {
    SchemaVersion   string            `json:"schema_version"`
    CompilerVersion string            `json:"compiler_version"`
    Namespace       string            `json:"namespace"`
    OntologyID      string            `json:"ontology_id"`
    Version         string            `json:"version"`
    OntologySHA256  string            `json:"ontology_sha256"`
    MappingSHA256   string            `json:"mapping_sha256"`
    
    // 新增：规则集元数据
    RuleSetSHA256   string            `json:"ruleset_sha256,omitempty"`
    AppliedRules    []AppliedRuleLog  `json:"applied_rules,omitempty"`
    
    Terms           []SemanticTerm    `json:"terms"`
    Mappings        []MappingBinding  `json:"mappings"`
    QueryPaths      []QueryPath       `json:"query_paths"`
    Capabilities    []QueryCapability `json:"capabilities"`
}

// AppliedRuleLog 记录应用的规则及其影响
type AppliedRuleLog struct {
    RuleID       string   `json:"rule_id"`
    RuleType     string   `json:"rule_type"`
    TargetIRIs   []string `json:"target_iris"`
    AffectedIDs  []string `json:"affected_ids"` // 影响的 capability/path ID
    Reason       string   `json:"reason"`
}
```

#### QueryCapability 扩展

```go
type QueryCapability struct {
    ID              string                 `json:"id"`
    TriplesMapID    string                 `json:"triples_map_id"`
    SubjectClassURI string                 `json:"subject_class_uri"`
    TableName       string                 `json:"table_name,omitempty"`
    SubjectTemplate string                 `json:"subject_template,omitempty"`
    Parameters      []CapabilityParameter  `json:"parameters,omitempty"`
    Projections     []CapabilityProjection `json:"projections,omitempty"`
    QueryPathIDs    []string               `json:"query_path_ids,omitempty"`
    Verification    CapabilityVerification `json:"verification"`
    
    // 新增：业务规则字段
    Deprecated          bool     `json:"deprecated,omitempty"`
    DeprecationMessage  string   `json:"deprecation_message,omitempty"`
    RequiredFilters     []string `json:"required_filters,omitempty"` // 必须过滤的 projection URIs
}
```

#### CapabilityProjection 扩展

```go
type CapabilityProjection struct {
    Name         string `json:"name"`
    PredicateURI string `json:"predicate_uri"`
    DatatypeURI  string `json:"datatype_uri,omitempty"`
    BindingID    string `json:"binding_id"`
    Filterable   bool   `json:"filterable"`
    
    // 新增：业务规则字段
    FilterDisabledReason string `json:"filter_disabled_reason,omitempty"` // 为何禁止过滤
}
```

### 实现步骤

#### Step 1：扩展编译器签名

```go
// 文件：internal/ontology/service/capability_compiler.go

// CompileCapabilityCatalog 新增 ruleset 参数
func CompileCapabilityCatalog(ontology, mapping string, ruleset *model.RuleSet) (*model.CapabilityCatalog, error) {
    parsed, err := parseAndSanitize(ontology, mapping, defaultIsMappedURI)
    if err != nil {
        return nil, fmt.Errorf("sanitize ontology: %w", err)
    }
    ontologySHA := sha256String(parsed.Sanitized)
    mappingSHA := sha256String(mapping)
    rulesetSHA := ""
    if ruleset != nil {
        rulesetSHA = sha256String(mustMarshalJSON(ruleset))
    }
    
    catalog, err := compileCapabilityCatalog("default", "debug", "1", ontologySHA, mappingSHA, rulesetSHA, mapping, parsed)
    if err != nil {
        return nil, err
    }
    
    // 应用业务规则
    if ruleset != nil {
        catalog, err = applyBusinessRules(catalog, ruleset)
        if err != nil {
            return nil, fmt.Errorf("apply business rules: %w", err)
        }
    }
    
    return catalog, nil
}
```

#### Step 2：实现规则编译器

```go
// 文件：internal/ontology/service/rule_compiler.go

package service

import (
    "fmt"
    "sort"
    "ontofly/internal/ontology/model"
)

// applyBusinessRules 将 RuleSet 应用到 CapabilityCatalog，修改结构但保持契约
func applyBusinessRules(catalog *model.CapabilityCatalog, ruleset *model.RuleSet) (*model.CapabilityCatalog, error) {
    if ruleset == nil || len(ruleset.Rules) == 0 {
        return catalog, nil
    }
    
    // 按优先级排序规则
    rules := append([]model.BusinessRule(nil), ruleset.Rules...)
    sort.Slice(rules, func(i, j int) bool {
        return rules[i].Priority > rules[j].Priority
    })
    
    appliedLogs := []model.AppliedRuleLog{}
    
    for _, rule := range rules {
        log, err := applyRule(catalog, rule)
        if err != nil {
            return nil, fmt.Errorf("apply rule %s: %w", rule.ID, err)
        }
        if log != nil {
            appliedLogs = append(appliedLogs, *log)
        }
    }
    
    catalog.AppliedRules = appliedLogs
    return catalog, nil
}

func applyRule(catalog *model.CapabilityCatalog, rule model.BusinessRule) (*model.AppliedRuleLog, error) {
    switch rule.Type {
    case model.RuleTypeDisablePath:
        return applyDisablePath(catalog, rule)
    case model.RuleTypeForbidProjectionFilter:
        return applyForbidProjectionFilter(catalog, rule)
    case model.RuleTypeRequireEntityFilter:
        return applyRequireEntityFilter(catalog, rule)
    case model.RuleTypeDeprecateCapability:
        return applyDeprecateCapability(catalog, rule)
    default:
        return nil, fmt.Errorf("unknown rule type: %s", rule.Type)
    }
}

func applyDisablePath(catalog *model.CapabilityCatalog, rule model.BusinessRule) (*model.AppliedRuleLog, error) {
    affectedIDs := []string{}
    
    for i := range catalog.QueryPaths {
        path := &catalog.QueryPaths[i]
        if containsAny(rule.TargetIRIs, path.PredicateURI) {
            path.Verified = false
            path.Issues = appendUnique(path.Issues, "disabled by rule: "+rule.Reason)
            affectedIDs = append(affectedIDs, path.ID)
        }
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &model.AppliedRuleLog{
        RuleID:      rule.ID,
        RuleType:    rule.Type,
        TargetIRIs:  rule.TargetIRIs,
        AffectedIDs: affectedIDs,
        Reason:      rule.Reason,
    }, nil
}

func applyForbidProjectionFilter(catalog *model.CapabilityCatalog, rule model.BusinessRule) (*model.AppliedRuleLog, error) {
    affectedIDs := []string{}
    
    for i := range catalog.Capabilities {
        capability := &catalog.Capabilities[i]
        for j := range capability.Projections {
            proj := &capability.Projections[j]
            if containsAny(rule.TargetIRIs, proj.PredicateURI) && proj.Filterable {
                proj.Filterable = false
                proj.FilterDisabledReason = rule.Reason
                affectedIDs = appendUnique(affectedIDs, capability.ID)
            }
        }
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &model.AppliedRuleLog{
        RuleID:      rule.ID,
        RuleType:    rule.Type,
        TargetIRIs:  rule.TargetIRIs,
        AffectedIDs: affectedIDs,
        Reason:      rule.Reason,
    }, nil
}

func applyRequireEntityFilter(catalog *model.CapabilityCatalog, rule model.BusinessRule) (*model.AppliedRuleLog, error) {
    requiredProj := rule.Params["required_projection"]
    if requiredProj == "" {
        return nil, fmt.Errorf("rule %s missing required_projection param", rule.ID)
    }
    
    affectedIDs := []string{}
    
    for i := range catalog.Capabilities {
        capability := &catalog.Capabilities[i]
        if containsAny(rule.TargetIRIs, capability.SubjectClassURI) {
            // 检查 required projection 是否存在
            found := false
            for _, proj := range capability.Projections {
                if proj.PredicateURI == requiredProj {
                    found = true
                    break
                }
            }
            if found {
                capability.RequiredFilters = appendUnique(capability.RequiredFilters, requiredProj)
                affectedIDs = append(affectedIDs, capability.ID)
            }
        }
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &model.AppliedRuleLog{
        RuleID:      rule.ID,
        RuleType:    rule.Type,
        TargetIRIs:  rule.TargetIRIs,
        AffectedIDs: affectedIDs,
        Reason:      rule.Reason,
    }, nil
}

func applyDeprecateCapability(catalog *model.CapabilityCatalog, rule model.BusinessRule) (*model.AppliedRuleLog, error) {
    affectedIDs := []string{}
    
    for i := range catalog.Capabilities {
        capability := &catalog.Capabilities[i]
        if containsAny(rule.TargetIRIs, capability.SubjectClassURI) {
            capability.Deprecated = true
            capability.DeprecationMessage = rule.Reason
            affectedIDs = append(affectedIDs, capability.ID)
        }
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &model.AppliedRuleLog{
        RuleID:      rule.ID,
        RuleType:    rule.Type,
        TargetIRIs:  rule.TargetIRIs,
        AffectedIDs: affectedIDs,
        Reason:      rule.Reason,
    }, nil
}

func containsAny(haystack []string, needle string) bool {
    for _, item := range haystack {
        if item == needle {
            return true
        }
    }
    return false
}

func appendUnique(slice []string, item string) []string {
    for _, existing := range slice {
        if existing == item {
            return slice
        }
    }
    return append(slice, item)
}
```

#### Step 3：集成到摄取流程

```go
// 文件：internal/ontology/service/service.go

func (s *Service) Ingest(ctx context.Context, req dto.IngestOntologyRequest) (*model.Record, error) {
    // ... 现有解析逻辑
    
    // 解析规则集（如果提供）
    var ruleset *model.RuleSet
    if req.RuleSetFile != nil && req.RuleSetFile.Content != "" {
        ruleset, err = parseRuleSet(req.RuleSetFile.Content)
        if err != nil {
            return nil, fmt.Errorf("parse ruleset: %w", err)
        }
    }
    
    // 编译能力目录（含规则）
    catalog, err := CompileCapabilityCatalog(parsed.Sanitized, req.MappingFile.Content, ruleset)
    if err != nil {
        return nil, fmt.Errorf("compile capabilities: %w", err)
    }
    
    // ... 后续存储逻辑
}

func parseRuleSet(content string) (*model.RuleSet, error) {
    var ruleset model.RuleSet
    if err := json.Unmarshal([]byte(content), &ruleset); err != nil {
        return nil, err
    }
    return &ruleset, nil
}
```

#### Step 4：运行时消费

```go
// 文件：internal/skill/service/ontology.go

// 在 validateOntologyQueryForCapability 中检查规则
func validateOntologyQueryForCapability(sparql, capabilityID string, runtime dto.RuntimeContext) (string, error) {
    if runtime.Capabilities == nil {
        return "", fmt.Errorf("capabilities not loaded")
    }
    
    capability := findCapabilityByID(runtime.Capabilities.Capabilities, capabilityID)
    if capability == nil {
        return "", fmt.Errorf("capability %s not found", capabilityID)
    }
    
    // 新增：检查弃用
    if capability.Deprecated {
        return "", fmt.Errorf("capability %s is deprecated: %s", capabilityID, capability.DeprecationMessage)
    }
    
    // 新增：检查必需过滤条件
    if len(capability.RequiredFilters) > 0 {
        for _, requiredURI := range capability.RequiredFilters {
            if !sparqlContainsFilter(sparql, requiredURI) {
                return "", fmt.Errorf("query must filter by %s: required by business rule", requiredURI)
            }
        }
    }
    
    // ... 现有验证逻辑
}
```

### 测试策略

```go
// 文件：internal/ontology/service/rule_compiler_test.go

func TestApplyDisablePath(t *testing.T) {
    catalog := &model.CapabilityCatalog{
        QueryPaths: []model.QueryPath{
            {ID: "path1", PredicateURI: "http://ex.com/hasSalary", Verified: true},
            {ID: "path2", PredicateURI: "http://ex.com/hasName", Verified: true},
        },
    }
    
    ruleset := &model.RuleSet{
        Rules: []model.BusinessRule{
            {
                ID:         "rule001",
                Type:       model.RuleTypeDisablePath,
                TargetIRIs: []string{"http://ex.com/hasSalary"},
                Reason:     "privacy policy",
            },
        },
    }
    
    result, err := applyBusinessRules(catalog, ruleset)
    if err != nil {
        t.Fatal(err)
    }
    
    if result.QueryPaths[0].Verified {
        t.Error("expected hasSalary path to be disabled")
    }
    if !result.QueryPaths[1].Verified {
        t.Error("expected hasName path to remain enabled")
    }
    if len(result.AppliedRules) != 1 {
        t.Errorf("expected 1 applied rule, got %d", len(result.AppliedRules))
    }
}

func TestApplyForbidProjectionFilter(t *testing.T) {
    catalog := &model.CapabilityCatalog{
        Capabilities: []model.QueryCapability{
            {
                ID: "cap1",
                Projections: []model.CapabilityProjection{
                    {PredicateURI: "http://ex.com/description", Filterable: true},
                    {PredicateURI: "http://ex.com/name", Filterable: true},
                },
            },
        },
    }
    
    ruleset := &model.RuleSet{
        Rules: []model.BusinessRule{
            {
                ID:         "rule002",
                Type:       model.RuleTypeForbidProjectionFilter,
                TargetIRIs: []string{"http://ex.com/description"},
                Reason:     "not indexed",
            },
        },
    }
    
    result, err := applyBusinessRules(catalog, ruleset)
    if err != nil {
        t.Fatal(err)
    }
    
    if result.Capabilities[0].Projections[0].Filterable {
        t.Error("expected description to be non-filterable")
    }
    if !result.Capabilities[0].Projections[1].Filterable {
        t.Error("expected name to remain filterable")
    }
}

func TestRequireEntityFilter(t *testing.T) {
    catalog := &model.CapabilityCatalog{
        Capabilities: []model.QueryCapability{
            {
                ID:              "cap1",
                SubjectClassURI: "http://ex.com/Transaction",
                Projections: []model.CapabilityProjection{
                    {PredicateURI: "http://ex.com/date"},
                    {PredicateURI: "http://ex.com/amount"},
                },
            },
        },
    }
    
    ruleset := &model.RuleSet{
        Rules: []model.BusinessRule{
            {
                ID:         "rule003",
                Type:       model.RuleTypeRequireEntityFilter,
                TargetIRIs: []string{"http://ex.com/Transaction"},
                Reason:     "prevent full table scan",
                Params:     map[string]string{"required_projection": "http://ex.com/date"},
            },
        },
    }
    
    result, err := applyBusinessRules(catalog, ruleset)
    if err != nil {
        t.Fatal(err)
    }
    
    if len(result.Capabilities[0].RequiredFilters) != 1 {
        t.Error("expected required filter to be added")
    }
    if result.Capabilities[0].RequiredFilters[0] != "http://ex.com/date" {
        t.Error("expected date filter to be required")
    }
}
```

---

## 方案 B：运行期 SQL 改写（按需实现）

### 设计目标

在 **SPARQL → SQL** 转换后，注入业务约束（不修改 CapabilityCatalog）。

### 适用场景

- **多租户隔离**：所有查询自动注入 `WHERE tenant_id = ?`
- **行级权限**：根据用户角色过滤可见数据
- **数据脱敏**：敏感列自动替换为脱敏函数

### 实现位置

```
SPARQL → Ontop reformulation → SQL
                                  ↓
                          【新增】SQL Rewriter
                                  ↓
                          Final SQL (含约束)
```

### 数据模型

```go
// 运行期规则元数据（不存入 CapabilityCatalog）
type SQLRewriteRule struct {
    RuleID      string `json:"rule_id"`
    Type        string `json:"type"` // sql_inject_where, sql_column_mask
    Condition   string `json:"condition,omitempty"`   // WHERE 子句片段
    TargetTable string `json:"target_table,omitempty"`
    Column      string `json:"column,omitempty"`
    MaskFunc    string `json:"mask_func,omitempty"` // MASK(column, 'XXX')
}
```

### 实现示例

```go
// 文件：internal/skill/service/sql_rewriter.go

func applySQLRules(sql string, rules []model.SQLRewriteRule, userContext map[string]any) (string, error) {
    for _, rule := range rules {
        switch rule.Type {
        case model.RuleTypeSQLInjectWhere:
            sql = injectWhereClause(sql, rule, userContext)
        case model.RuleTypeSQLColumnMask:
            sql = maskColumn(sql, rule)
        }
    }
    return sql, nil
}

func injectWhereClause(sql string, rule model.SQLRewriteRule, ctx map[string]any) string {
    // 简化示例：实际需要 SQL 解析器
    condition := strings.ReplaceAll(rule.Condition, "${tenant_id}", fmt.Sprint(ctx["tenant_id"]))
    
    if strings.Contains(strings.ToUpper(sql), " WHERE ") {
        return strings.Replace(sql, " WHERE ", fmt.Sprintf(" WHERE %s AND ", condition), 1)
    } else {
        return strings.Replace(sql, " FROM ", fmt.Sprintf(" FROM ... WHERE %s ", condition), 1)
    }
}
```

**挑战**：
- 需要 SQL 解析器（推荐 `github.com/xwb1989/sqlparser`）
- 必须处理子查询、JOIN、UNION 等复杂场景
- 性能开销（每次查询都改写）

**建议**：优先实现方案 A，B 类规则等有明确需求时再做。

---

## 方案 C：查询规划提示（未来扩展）

### 设计目标

影响 Ontop 的查询重写行为（JOIN 顺序、索引选择）。

### 实现方式

通过 Ontop 配置或 SPARQL hint 语法：

```sparql
# 示例：JOIN 顺序提示
SELECT ?company ?employee
WHERE {
  ?company :employs ?employee .
  HINT:JOIN_ORDER(?company, ?employee)
}
```

**建议**：当前不实施，等 Ontop 性能成为瓶颈时再评估。

---

## 集成到摄取流程

### 摄取 API 扩展

```go
// 文件：internal/ontology/dto/ontology.go

type IngestOntologyRequest struct {
    Namespace     string  `json:"namespace"`
    OntologyID    string  `json:"ontology_id"`
    Version       string  `json:"version"`
    Title         string  `json:"title"`
    Description   string  `json:"description,omitempty"`
    OntologyType  string  `json:"ontology_type"`
    OntologyFile  TTLFile `json:"ontology_file"`
    MappingFile   TTLFile `json:"mapping_file"`
    
    // 新增：规则集文件
    RuleSetFile   *RuleSetFile `json:"ruleset_file,omitempty"`
}

type RuleSetFile struct {
    FileName  string `json:"file_name"`
    Content   string `json:"content"` // JSON 格式的 RuleSet
    SHA256    string `json:"sha256,omitempty"`
}
```

### 示例规则集 JSON

```json
{
  "schema_version": "1.0",
  "rules": [
    {
      "id": "disable_salary_path",
      "type": "disable_path",
      "target_iris": ["http://example.com/onto#hasSalary"],
      "reason": "Salary data is sensitive and disabled for general queries",
      "priority": 100
    },
    {
      "id": "forbid_description_filter",
      "type": "forbid_projection_filter",
      "target_iris": ["http://example.com/onto#description"],
      "reason": "Description field is not indexed, cannot be used in WHERE clauses",
      "priority": 90
    },
    {
      "id": "require_transaction_date_filter",
      "type": "require_entity_filter",
      "target_iris": ["http://example.com/onto#Transaction"],
      "reason": "Transaction queries must include date filter to prevent full table scan",
      "params": {
        "required_projection": "http://example.com/onto#transactionDate"
      },
      "priority": 80
    },
    {
      "id": "deprecate_legacy_entity",
      "type": "deprecate_capability",
      "target_iris": ["http://example.com/onto#LegacyEntity"],
      "reason": "LegacyEntity is deprecated. Use NewEntity instead. This will be removed in v2.0",
      "priority": 70
    }
  ]
}
```

---

## 实施路线图

### Phase 1：基础架构（2 周）

**目标**：搭建规则编译框架，支持 1 种规则类型

- [ ] 扩展 `CapabilityCatalog` 数据模型（AppliedRules 字段）
- [ ] 实现 `applyBusinessRules` 框架
- [ ] 实现 `RuleTypeDisablePath` 规则
- [ ] 单元测试 + 集成测试
- [ ] 更新摄取 API（支持 RuleSetFile）

**交付物**：
- `rule_compiler.go` (框架)
- `rule_compiler_test.go`
- 摄取流程集成

### Phase 2：完善规则类型（1 周）

**目标**：支持 A 类所有规则

- [ ] 实现 `RuleTypeForbidProjectionFilter`
- [ ] 实现 `RuleTypeRequireEntityFilter`
- [ ] 实现 `RuleTypeDeprecateCapability`
- [ ] 扩展 `QueryCapability` / `CapabilityProjection` 模型
- [ ] 完整测试覆盖

### Phase 3：运行时验证（1 周）

**目标**：在查询执行时强制规则

- [ ] 在 `validateOntologyQueryForCapability` 中检查 `Deprecated`
- [ ] 检查 `RequiredFilters` 是否满足
- [ ] 检查 `Filterable = false` 的投影未被用于 WHERE
- [ ] 友好的错误消息（引用规则 ID 和原因）

### Phase 4：文档和示例（3 天）

- [ ] 规则集 JSON Schema
- [ ] 规则编写指南
- [ ] 典型场景示例（多租户、敏感数据、性能优化）
- [ ] API 文档更新

### Phase 5：SQL 改写（按需，4 周）

**仅在有明确需求时实施**

- [ ] 引入 SQL 解析器
- [ ] 实现 `RuleTypeSQLInjectWhere`
- [ ] 实现 `RuleTypeSQLColumnMask`
- [ ] 性能测试和优化

---

## 决策清单

在开始实施前，请确认以下问题：

### 业务需求

- [ ] **是否有明确的业务规则需求？** 如果没有真实场景，不要提前实现
- [ ] **哪类规则优先级最高？** A（编译期）vs B（运行期）vs C（查询规划）
- [ ] **规则变更频率？** 如果频繁变更，需要热加载机制
- [ ] **规则验证责任？** 摄取时拒绝非法规则 vs 运行时降级

### 技术实现

- [ ] **规则格式？** JSON（推荐）vs YAML vs 自定义 DSL
- [ ] **规则存储？** 与本体一起摄取 vs 独立 API vs 配置文件
- [ ] **向后兼容？** 无 ruleset 时必须降级为当前行为
- [ ] **测试覆盖？** 每种规则至少 4 个测试（正例、负例、边界、集成）

### 风险评估

- [ ] **性能影响？** 规则应用耗时必须 < 50ms（摄取期可接受）
- [ ] **安全性？** SQL 注入规则必须经过严格验证
- [ ] **可观测性？** AppliedRuleLog 必须记录所有规则影响

---

## 推荐决策

基于当前项目状况，**推荐实施方案 A（编译期结构约束）**：

### 理由

1. **成本低**：只需扩展 CapabilityCatalog 数据模型，无需 SQL 解析器
2. **收益高**：覆盖 80% 的业务规则需求（禁用路径、禁止过滤、强制条件、弃用标记）
3. **风险小**：规则在摄取时应用，运行时零开销
4. **可测试**：规则影响完全体现在结构化输出中，容易验证
5. **向后兼容**：无 ruleset 时降级为当前行为

### 不推荐 B/C 方案的原因

- **B（SQL 改写）**：需要 SQL 解析器，性能开销，复杂度高，等有明确需求再做
- **C（查询规划）**：依赖 Ontop 能力，收益不确定，优先级最低

### 下一步

1. **确认业务需求**：列出 3-5 个真实的规则场景（不要假设）
2. **原型验证**：用一个最简单的规则（如 disable_path）验证架构
3. **增量实施**：按 Phase 1 → Phase 2 → Phase 3 顺序，每个 Phase 独立可用
4. **文档先行**：先写规则编写指南，确保易用性

---

## 附录：规则示例场景

### 场景 1：多租户隔离

**需求**：所有查询必须过滤 `tenant_id`

**方案 A 实现**：
```json
{
  "id": "tenant_isolation",
  "type": "require_entity_filter",
  "target_iris": ["http://ex.com/Order", "http://ex.com/Customer"],
  "reason": "Multi-tenant isolation required",
  "params": {"required_projection": "http://ex.com/tenantId"}
}
```

**方案 B 实现**（如果需要自动注入）：
```json
{
  "id": "tenant_isolation_sql",
  "type": "sql_inject_where",
  "condition": "tenant_id = ${tenant_id}",
  "target_table": "order,customer"
}
```

### 场景 2：敏感数据保护

**需求**：`salary` 和 `ssn` 字段不能查询

**方案 A 实现**：
```json
{
  "id": "disable_salary",
  "type": "disable_path",
  "target_iris": ["http://ex.com/hasSalary", "http://ex.com/hasSSN"],
  "reason": "Sensitive data, disabled by privacy policy"
}
```

### 场景 3：性能优化

**需求**：`description` 字段无索引，不能用于 WHERE

**方案 A 实现**：
```json
{
  "id": "no_description_filter",
  "type": "forbid_projection_filter",
  "target_iris": ["http://ex.com/description"],
  "reason": "Not indexed, would cause full table scan"
}
```

### 场景 4：迁移期弃用

**需求**：`LegacyProduct` 已弃用，提示用 `Product`

**方案 A 实现**：
```json
{
  "id": "deprecate_legacy_product",
  "type": "deprecate_capability",
  "target_iris": ["http://ex.com/LegacyProduct"],
  "reason": "Use http://ex.com/Product instead. LegacyProduct will be removed in v2.0"
}
```

---

## 总结

**推荐方案**：优先实现 **方案 A（编译期结构约束）**

**核心价值**：
1. 在保持 CapabilityCatalog 契约的前提下，增加业务约束能力
2. 规则在摄取时应用，运行时零开销
3. 结构化输出，易测试、易验证
4. 向后兼容，无 ruleset 时降级

**实施建议**：
1. 先确认 3-5 个真实业务场景
2. 用最简单的规则（disable_path）验证架构
3. 按 Phase 1 → 2 → 3 增量实施
4. 每个 Phase 独立可用，可随时停止

**何时考虑方案 B/C**：
- B：有明确的多租户隔离或行级权限需求时
- C：Ontop 性能成为瓶颈时

---

**维护者**：竹子 + Claude Sonnet 5  
**创建日期**：2026-08-17  
**版本**：1.0
