# OntoFly 动态业务规则层设计方案 v2

> **更新原因**：基于明确的业务需求，从"编译期静态规则"调整为"运行期动态规则 + 可视化配置"
>
> **核心变化**：
> 1. 规则独立存储，支持热更新
> 2. 规则凌驾于本体之上，运行时应用
> 3. 支持用户级权限控制
> 4. 提供可视化规则配置界面

---

## 需求确认

### 1. 业务规则需求

✅ **已明确**：
- **权限控制**：根据用户权限设置可访问数据
- **反哺本体**：提供方数据不完善时，用规则补充约束

### 2. 规则更新频率

✅ **已明确**：
- 规则可以随意修改
- 规则实时在 Agent 上生效（**热加载**）

### 3. 规则存储方式

✅ **已明确**：
- 规则独立于本体存储
- 规则与本体版本解耦

### 4. 向后兼容要求

✅ **已明确**：
- 无 ruleset 时支持运行
- 规则凌驾于本体之上（**覆盖本体约束**）

### 5. 可视化要求

✅ **需要**：可视化规则配置界面

---

## 架构调整：从编译期到运行期

### 旧方案（编译期）❌

```
摄取时：Ontology + Mapping + RuleSet → CapabilityCatalog (含规则影响)
运行时：直接读取 CapabilityCatalog（规则已烘焙进去）
```

**问题**：
- ❌ 规则修改需要重新摄取
- ❌ 不支持用户级权限（规则是全局的）
- ❌ 无法实时生效

### 新方案（运行期）✅

```
摄取时：Ontology + Mapping → CapabilityCatalog (纯净版本)
运行时：CapabilityCatalog + 用户规则 → 动态过滤/增强
```

**优势**：
- ✅ 规则修改立即生效
- ✅ 支持用户级/租户级/全局级规则
- ✅ 规则独立存储和版本管理
- ✅ 可视化配置友好

---

## 数据模型设计

### 1. 规则存储模型

```go
// 文件：internal/rule/model/rule.go

package model

import "time"

// RuleScope 规则作用域
type RuleScope string

const (
    RuleScopeGlobal  RuleScope = "global"  // 全局规则，所有用户
    RuleScopeTenant  RuleScope = "tenant"  // 租户级规则
    RuleScopeUser    RuleScope = "user"    // 用户级规则
)

// RuleStatus 规则状态
type RuleStatus string

const (
    RuleStatusActive   RuleStatus = "active"   // 生效中
    RuleStatusInactive RuleStatus = "inactive" // 已停用
    RuleStatusDraft    RuleStatus = "draft"    // 草稿
)

// Rule 业务规则（独立存储）
type Rule struct {
    ID          string     `json:"id"`
    Name        string     `json:"name"`
    Description string     `json:"description,omitempty"`
    
    // 作用域
    Scope       RuleScope  `json:"scope"`
    ScopeTarget string     `json:"scope_target,omitempty"` // tenant_id 或 user_id
    
    // 规则内容
    Type        RuleType   `json:"type"`
    Config      RuleConfig `json:"config"`
    
    // 状态和生命周期
    Status      RuleStatus `json:"status"`
    Priority    int        `json:"priority"`
    
    // 元数据
    CreatedBy   string     `json:"created_by"`
    CreatedAt   time.Time  `json:"created_at"`
    UpdatedAt   time.Time  `json:"updated_at"`
    Version     int        `json:"version"` // 乐观锁
}

// RuleType 规则类型
type RuleType string

const (
    // 访问控制类
    RuleTypeHideCapability      RuleType = "hide_capability"       // 隐藏某个 capability
    RuleTypeHideProjection      RuleType = "hide_projection"       // 隐藏某个投影属性
    RuleTypeHidePath            RuleType = "hide_path"             // 隐藏某个查询路径
    
    // 数据过滤类
    RuleTypeInjectFilter        RuleType = "inject_filter"         // 自动注入过滤条件
    RuleTypeRequireFilter       RuleType = "require_filter"        // 强制要求过滤条件
    
    // 增强约束类
    RuleTypeForbidFilter        RuleType = "forbid_filter"         // 禁止对某属性过滤
    RuleTypeOverrideDomain      RuleType = "override_domain"       // 覆盖 domain 约束
    RuleTypeOverrideRange       RuleType = "override_range"        // 覆盖 range 约束
    
    // 元数据增强类
    RuleTypeAddProjection       RuleType = "add_projection"        // 补充缺失的投影
    RuleTypeAddPath             RuleType = "add_path"              // 补充缺失的路径
    RuleTypeDeprecate           RuleType = "deprecate"             // 标记弃用
)

// RuleConfig 规则配置（多态）
type RuleConfig struct {
    // 目标选择器
    OntologyID    string   `json:"ontology_id,omitempty"`
    OntologyVer   string   `json:"ontology_version,omitempty"`
    TargetIRIs    []string `json:"target_iris,omitempty"`
    TargetIDs     []string `json:"target_ids,omitempty"` // capability/path ID
    
    // 规则参数（根据 Type 不同而不同）
    Params        map[string]any `json:"params,omitempty"`
    
    // 生效条件（可选）
    Conditions    []RuleCondition `json:"conditions,omitempty"`
}

// RuleCondition 规则生效条件
type RuleCondition struct {
    Field    string `json:"field"`    // user.role, user.department, time.hour 等
    Operator string `json:"operator"` // eq, in, gt, lt, matches
    Value    any    `json:"value"`
}

// RuleEvaluationContext 规则评估上下文
type RuleEvaluationContext struct {
    UserID       string            `json:"user_id"`
    TenantID     string            `json:"tenant_id,omitempty"`
    UserRoles    []string          `json:"user_roles,omitempty"`
    UserAttrs    map[string]any    `json:"user_attrs,omitempty"`
    RequestTime  time.Time         `json:"request_time"`
}
```

### 2. 运行时增强模型

```go
// 文件：internal/rule/model/enhanced_catalog.go

package model

import "ontofly/internal/ontology/model"

// EnhancedCapabilityCatalog 运行时增强的能力目录
type EnhancedCapabilityCatalog struct {
    // 原始目录（不可变）
    BaseCatalog *model.CapabilityCatalog `json:"base_catalog"`
    
    // 应用的规则
    AppliedRules []AppliedRule `json:"applied_rules"`
    
    // 增强后的能力列表（用户可见）
    Capabilities []EnhancedCapability `json:"capabilities"`
    
    // 增强后的路径列表（用户可见）
    QueryPaths []EnhancedQueryPath `json:"query_paths"`
    
    // 评估上下文
    Context RuleEvaluationContext `json:"context"`
}

// AppliedRule 已应用的规则记录
type AppliedRule struct {
    RuleID      string   `json:"rule_id"`
    RuleName    string   `json:"rule_name"`
    Type        RuleType `json:"type"`
    AffectedIDs []string `json:"affected_ids"`
}

// EnhancedCapability 增强后的查询能力
type EnhancedCapability struct {
    model.QueryCapability // 嵌入原始能力
    
    // 运行时增强字段
    Hidden              bool              `json:"hidden,omitempty"`
    HiddenReason        string            `json:"hidden_reason,omitempty"`
    InjectedFilters     []InjectedFilter  `json:"injected_filters,omitempty"`
    EnhancedProjections []EnhancedProjection `json:"enhanced_projections,omitempty"`
}

// EnhancedProjection 增强后的投影
type EnhancedProjection struct {
    model.CapabilityProjection // 嵌入原始投影
    
    // 运行时增强字段
    Hidden         bool   `json:"hidden,omitempty"`
    HiddenReason   string `json:"hidden_reason,omitempty"`
    OverriddenType string `json:"overridden_type,omitempty"` // 覆盖的数据类型
}

// EnhancedQueryPath 增强后的查询路径
type EnhancedQueryPath struct {
    model.QueryPath // 嵌入原始路径
    
    // 运行时增强字段
    Hidden       bool   `json:"hidden,omitempty"`
    HiddenReason string `json:"hidden_reason,omitempty"`
}

// InjectedFilter 自动注入的过滤条件
type InjectedFilter struct {
    ProjectionURI string `json:"projection_uri"`
    Operator      string `json:"operator"` // eq, in, gt, lt
    Value         any    `json:"value"`
    Required      bool   `json:"required"` // 是否必需
    RuleID        string `json:"rule_id"`  // 来源规则
}
```

---

## 规则引擎实现

### 1. 规则仓库接口

```go
// 文件：internal/rule/repo/repository.go

package repo

import (
    "context"
    "ontofly/internal/rule/model"
)

type Repository interface {
    // 规则 CRUD
    Create(ctx context.Context, rule *model.Rule) error
    Update(ctx context.Context, rule *model.Rule) error
    Delete(ctx context.Context, id string) error
    Get(ctx context.Context, id string) (*model.Rule, error)
    
    // 规则查询
    ListByScope(ctx context.Context, scope model.RuleScope, target string) ([]*model.Rule, error)
    ListActive(ctx context.Context) ([]*model.Rule, error)
    
    // 规则应用
    GetEffectiveRules(ctx context.Context, ctx model.RuleEvaluationContext) ([]*model.Rule, error)
}

// PostgreSQL 实现
type PostgresRepository struct {
    db *sql.DB
}

// 表结构
/*
CREATE TABLE rules (
    id VARCHAR(64) PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    description TEXT,
    scope VARCHAR(20) NOT NULL,
    scope_target VARCHAR(255),
    type VARCHAR(50) NOT NULL,
    config JSONB NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'active',
    priority INT NOT NULL DEFAULT 0,
    created_by VARCHAR(255),
    created_at TIMESTAMP NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP NOT NULL DEFAULT NOW(),
    version INT NOT NULL DEFAULT 1,
    CONSTRAINT rules_scope_check CHECK (scope IN ('global', 'tenant', 'user')),
    CONSTRAINT rules_status_check CHECK (status IN ('active', 'inactive', 'draft'))
);

CREATE INDEX idx_rules_scope ON rules(scope, scope_target);
CREATE INDEX idx_rules_status ON rules(status);
CREATE INDEX idx_rules_ontology ON rules((config->>'ontology_id'));
*/

func (r *PostgresRepository) GetEffectiveRules(ctx context.Context, evalCtx model.RuleEvaluationContext) ([]*model.Rule, error) {
    query := `
        SELECT id, name, description, scope, scope_target, type, config, status, priority,
               created_by, created_at, updated_at, version
        FROM rules
        WHERE status = 'active'
          AND (
              scope = 'global'
              OR (scope = 'tenant' AND scope_target = $1)
              OR (scope = 'user' AND scope_target = $2)
          )
        ORDER BY priority DESC, created_at ASC
    `
    
    rows, err := r.db.QueryContext(ctx, query, evalCtx.TenantID, evalCtx.UserID)
    if err != nil {
        return nil, err
    }
    defer rows.Close()
    
    rules := []*model.Rule{}
    for rows.Next() {
        rule := &model.Rule{}
        var configJSON []byte
        err := rows.Scan(
            &rule.ID, &rule.Name, &rule.Description, &rule.Scope, &rule.ScopeTarget,
            &rule.Type, &configJSON, &rule.Status, &rule.Priority,
            &rule.CreatedBy, &rule.CreatedAt, &rule.UpdatedAt, &rule.Version,
        )
        if err != nil {
            return nil, err
        }
        if err := json.Unmarshal(configJSON, &rule.Config); err != nil {
            return nil, err
        }
        rules = append(rules, rule)
    }
    
    return rules, nil
}
```

### 2. 规则引擎核心

```go
// 文件：internal/rule/engine/engine.go

package engine

import (
    "context"
    "fmt"
    "ontofly/internal/ontology/model"
    ruleModel "ontofly/internal/rule/model"
    "ontofly/internal/rule/repo"
)

type Engine struct {
    repo repo.Repository
}

func NewEngine(repo repo.Repository) *Engine {
    return &Engine{repo: repo}
}

// Apply 将规则应用到能力目录，返回增强后的目录
func (e *Engine) Apply(
    ctx context.Context,
    catalog *model.CapabilityCatalog,
    evalCtx ruleModel.RuleEvaluationContext,
) (*ruleModel.EnhancedCapabilityCatalog, error) {
    // 获取生效规则
    rules, err := e.repo.GetEffectiveRules(ctx, evalCtx)
    if err != nil {
        return nil, fmt.Errorf("get effective rules: %w", err)
    }
    
    // 过滤匹配当前本体的规则
    matchedRules := []*ruleModel.Rule{}
    for _, rule := range rules {
        if e.matchesOntology(rule, catalog) && e.evaluateConditions(rule, evalCtx) {
            matchedRules = append(matchedRules, rule)
        }
    }
    
    // 构建增强目录
    enhanced := &ruleModel.EnhancedCapabilityCatalog{
        BaseCatalog:  catalog,
        AppliedRules: []ruleModel.AppliedRule{},
        Capabilities: []ruleModel.EnhancedCapability{},
        QueryPaths:   []ruleModel.EnhancedQueryPath{},
        Context:      evalCtx,
    }
    
    // 初始化增强结构
    for _, cap := range catalog.Capabilities {
        enhanced.Capabilities = append(enhanced.Capabilities, ruleModel.EnhancedCapability{
            QueryCapability: cap,
        })
    }
    for _, path := range catalog.QueryPaths {
        enhanced.QueryPaths = append(enhanced.QueryPaths, ruleModel.EnhancedQueryPath{
            QueryPath: path,
        })
    }
    
    // 应用规则
    for _, rule := range matchedRules {
        applied, err := e.applyRule(enhanced, rule)
        if err != nil {
            return nil, fmt.Errorf("apply rule %s: %w", rule.ID, err)
        }
        if applied != nil {
            enhanced.AppliedRules = append(enhanced.AppliedRules, *applied)
        }
    }
    
    return enhanced, nil
}

func (e *Engine) applyRule(enhanced *ruleModel.EnhancedCapabilityCatalog, rule *ruleModel.Rule) (*ruleModel.AppliedRule, error) {
    switch rule.Type {
    case ruleModel.RuleTypeHideCapability:
        return e.applyHideCapability(enhanced, rule)
    case ruleModel.RuleTypeHideProjection:
        return e.applyHideProjection(enhanced, rule)
    case ruleModel.RuleTypeHidePath:
        return e.applyHidePath(enhanced, rule)
    case ruleModel.RuleTypeInjectFilter:
        return e.applyInjectFilter(enhanced, rule)
    case ruleModel.RuleTypeRequireFilter:
        return e.applyRequireFilter(enhanced, rule)
    case ruleModel.RuleTypeForbidFilter:
        return e.applyForbidFilter(enhanced, rule)
    default:
        return nil, fmt.Errorf("unsupported rule type: %s", rule.Type)
    }
}

func (e *Engine) applyHideCapability(enhanced *ruleModel.EnhancedCapabilityCatalog, rule *ruleModel.Rule) (*ruleModel.AppliedRule, error) {
    affectedIDs := []string{}
    
    for i := range enhanced.Capabilities {
        cap := &enhanced.Capabilities[i]
        if e.matchesTarget(rule.Config.TargetIRIs, cap.SubjectClassURI) ||
           e.matchesID(rule.Config.TargetIDs, cap.ID) {
            cap.Hidden = true
            cap.HiddenReason = rule.Description
            affectedIDs = append(affectedIDs, cap.ID)
        }
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &ruleModel.AppliedRule{
        RuleID:      rule.ID,
        RuleName:    rule.Name,
        Type:        rule.Type,
        AffectedIDs: affectedIDs,
    }, nil
}

func (e *Engine) applyHideProjection(enhanced *ruleModel.EnhancedCapabilityCatalog, rule *ruleModel.Rule) (*ruleModel.AppliedRule, error) {
    affectedIDs := []string{}
    
    for i := range enhanced.Capabilities {
        cap := &enhanced.Capabilities[i]
        newProjs := []ruleModel.EnhancedProjection{}
        
        for _, proj := range cap.Projections {
            enhanced := ruleModel.EnhancedProjection{
                CapabilityProjection: proj,
            }
            if e.matchesTarget(rule.Config.TargetIRIs, proj.PredicateURI) {
                enhanced.Hidden = true
                enhanced.HiddenReason = rule.Description
                affectedIDs = appendUnique(affectedIDs, cap.ID)
            }
            newProjs = append(newProjs, enhanced)
        }
        
        cap.EnhancedProjections = newProjs
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &ruleModel.AppliedRule{
        RuleID:      rule.ID,
        RuleName:    rule.Name,
        Type:        rule.Type,
        AffectedIDs: affectedIDs,
    }, nil
}

func (e *Engine) applyInjectFilter(enhanced *ruleModel.EnhancedCapabilityCatalog, rule *ruleModel.Rule) (*ruleModel.AppliedRule, error) {
    affectedIDs := []string{}
    
    projectionURI, _ := rule.Config.Params["projection_uri"].(string)
    operator, _ := rule.Config.Params["operator"].(string)
    value := rule.Config.Params["value"]
    required, _ := rule.Config.Params["required"].(bool)
    
    if projectionURI == "" || operator == "" || value == nil {
        return nil, fmt.Errorf("rule %s missing required params", rule.ID)
    }
    
    for i := range enhanced.Capabilities {
        cap := &enhanced.Capabilities[i]
        if e.matchesTarget(rule.Config.TargetIRIs, cap.SubjectClassURI) {
            // 检查投影是否存在
            hasProjection := false
            for _, proj := range cap.Projections {
                if proj.PredicateURI == projectionURI {
                    hasProjection = true
                    break
                }
            }
            
            if hasProjection {
                cap.InjectedFilters = append(cap.InjectedFilters, ruleModel.InjectedFilter{
                    ProjectionURI: projectionURI,
                    Operator:      operator,
                    Value:         value,
                    Required:      required,
                    RuleID:        rule.ID,
                })
                affectedIDs = append(affectedIDs, cap.ID)
            }
        }
    }
    
    if len(affectedIDs) == 0 {
        return nil, nil
    }
    
    return &ruleModel.AppliedRule{
        RuleID:      rule.ID,
        RuleName:    rule.Name,
        Type:        rule.Type,
        AffectedIDs: affectedIDs,
    }, nil
}

func (e *Engine) matchesOntology(rule *ruleModel.Rule, catalog *model.CapabilityCatalog) bool {
    if rule.Config.OntologyID == "" {
        return true // 规则适用所有本体
    }
    return rule.Config.OntologyID == catalog.OntologyID
}

func (e *Engine) evaluateConditions(rule *ruleModel.Rule, ctx ruleModel.RuleEvaluationContext) bool {
    for _, cond := range rule.Config.Conditions {
        if !e.evaluateCondition(cond, ctx) {
            return false
        }
    }
    return true
}

func (e *Engine) evaluateCondition(cond ruleModel.RuleCondition, ctx ruleModel.RuleEvaluationContext) bool {
    // 简化示例：实际需要更完整的表达式引擎
    switch cond.Field {
    case "user.role":
        if cond.Operator == "in" {
            roles, _ := cond.Value.([]any)
            for _, role := range roles {
                for _, userRole := range ctx.UserRoles {
                    if userRole == role {
                        return true
                    }
                }
            }
            return false
        }
    case "time.hour":
        hour := ctx.RequestTime.Hour()
        targetHour, _ := cond.Value.(float64)
        switch cond.Operator {
        case "gt":
            return hour > int(targetHour)
        case "lt":
            return hour < int(targetHour)
        }
    }
    return true
}

func (e *Engine) matchesTarget(targets []string, value string) bool {
    if len(targets) == 0 {
        return false
    }
    for _, target := range targets {
        if target == value {
            return true
        }
    }
    return false
}

func (e *Engine) matchesID(ids []string, value string) bool {
    if len(ids) == 0 {
        return false
    }
    for _, id := range ids {
        if id == value {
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

---

## 运行时集成

### 1. Skill 集成

```go
// 文件：internal/skill/service/ontology.go

// 修改 SemanticContextHandler，返回增强后的目录
func (SemanticContextHandler) Execute(ctx context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error) {
    // 构建评估上下文
    evalCtx := ruleModel.RuleEvaluationContext{
        UserID:      runtime.UserID,
        TenantID:    runtime.TenantID,
        UserRoles:   runtime.UserRoles,
        RequestTime: time.Now(),
    }
    
    // 应用规则
    ruleEngine := engine.NewEngine(ruleRepo) // 注入依赖
    enhanced, err := ruleEngine.Apply(ctx, runtime.Capabilities, evalCtx)
    if err != nil {
        return model.Result{}, fmt.Errorf("apply rules: %w", err)
    }
    
    // 过滤隐藏的能力
    visibleCapabilities := []ruleModel.EnhancedCapability{}
    for _, cap := range enhanced.Capabilities {
        if !cap.Hidden {
            visibleCapabilities = append(visibleCapabilities, cap)
        }
    }
    
    payload := map[string]any{
        "capabilities":   visibleCapabilities,
        "query_paths":    filterHiddenPaths(enhanced.QueryPaths),
        "applied_rules":  enhanced.AppliedRules,
        "semantic_bundle": map[string]any{
            "bundle_id": runtime.SemanticBundleID,
            "version":   runtime.SemanticBundleVersion,
        },
    }
    
    return encodedResult(payload)
}

func filterHiddenPaths(paths []ruleModel.EnhancedQueryPath) []ruleModel.EnhancedQueryPath {
    visible := []ruleModel.EnhancedQueryPath{}
    for _, path := range paths {
        if !path.Hidden {
            visible = append(visible, path)
        }
    }
    return visible
}
```

### 2. 查询验证集成

```go
// 文件：internal/skill/service/ontology.go

// 修改 validateOntologyQueryForCapability，检查注入过滤器
func validateOntologyQueryForCapability(sparql, capabilityID string, runtime dto.RuntimeContext) (string, error) {
    // 获取增强能力
    evalCtx := ruleModel.RuleEvaluationContext{
        UserID:    runtime.UserID,
        TenantID:  runtime.TenantID,
        UserRoles: runtime.UserRoles,
        RequestTime: time.Now(),
    }
    
    ruleEngine := engine.NewEngine(ruleRepo)
    enhanced, err := ruleEngine.Apply(context.Background(), runtime.Capabilities, evalCtx)
    if err != nil {
        return "", fmt.Errorf("apply rules: %w", err)
    }
    
    // 查找能力
    var capability *ruleModel.EnhancedCapability
    for i := range enhanced.Capabilities {
        if enhanced.Capabilities[i].ID == capabilityID {
            capability = &enhanced.Capabilities[i]
            break
        }
    }
    
    if capability == nil {
        return "", fmt.Errorf("capability %s not found", capabilityID)
    }
    
    if capability.Hidden {
        return "", fmt.Errorf("capability %s is not accessible: %s", capabilityID, capability.HiddenReason)
    }
    
    // 注入必需的过滤器
    for _, filter := range capability.InjectedFilters {
        if filter.Required {
            sparql, err = injectSPARQLFilter(sparql, filter)
            if err != nil {
                return "", fmt.Errorf("inject filter: %w", err)
            }
        }
    }
    
    // 现有验证逻辑...
    
    return sparql, nil
}

func injectSPARQLFilter(sparql string, filter ruleModel.InjectedFilter) (string, error) {
    // 简化示例：实际需要 SPARQL 解析器
    // 将 filter 转换为 SPARQL FILTER 子句并注入
    filterClause := fmt.Sprintf("FILTER(?%s %s %v)", 
        localName(filter.ProjectionURI), 
        operatorToSPARQL(filter.Operator), 
        filter.Value)
    
    // 注入到 WHERE 子句
    return strings.Replace(sparql, "}", filterClause + "\n}", 1), nil
}

func operatorToSPARQL(op string) string {
    switch op {
    case "eq":
        return "="
    case "gt":
        return ">"
    case "lt":
        return "<"
    case "in":
        return "IN"
    default:
        return "="
    }
}
```

---

## 可视化规则配置界面

### 1. 规则管理 API

```go
// 文件：internal/rule/handler/http.go

package handler

import (
    "encoding/json"
    "net/http"
    "ontofly/internal/rule/model"
    "ontofly/internal/rule/repo"
    "ontofly/internal/rule/service"
)

type RuleHandler struct {
    service *service.Service
}

func NewRuleHandler(svc *service.Service) *RuleHandler {
    return &RuleHandler{service: svc}
}

// POST /api/rules
func (h *RuleHandler) CreateRule(w http.ResponseWriter, r *http.Request) {
    var req model.Rule
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        http.Error(w, err.Error(), http.StatusBadRequest)
        return
    }
    
    // 从请求上下文获取用户信息
    req.CreatedBy = r.Context().Value("user_id").(string)
    
    if err := h.service.CreateRule(r.Context(), &req); err != nil {
        http.Error(w, err.Error(), http.StatusInternalServerError)
        return
    }
    
    w.WriteHeader(http.StatusCreated)
    json.NewEncoder(w).Encode(req)
}

// GET /api/rules
func (h *RuleHandler) ListRules(w http.ResponseWriter, r *http.Request) {
    scope := r.URL.Query().Get("scope")
    target := r.URL.Query().Get("target")
    
    rules, err := h.service.ListRules(r.Context(), model.RuleScope(scope), target)
    if err != nil {
        http.Error(w, err.Error(), http.StatusInternalServerError)
        return
    }
    
    json.NewEncoder(w).Encode(rules)
}

// PUT /api/rules/:id
func (h *RuleHandler) UpdateRule(w http.ResponseWriter, r *http.Request) {
    // 实现省略
}

// DELETE /api/rules/:id
func (h *RuleHandler) DeleteRule(w http.ResponseWriter, r *http.Request) {
    // 实现省略
}

// POST /api/rules/:id/activate
func (h *RuleHandler) ActivateRule(w http.ResponseWriter, r *http.Request) {
    // 实现省略
}

// POST /api/rules/:id/deactivate
func (h *RuleHandler) DeactivateRule(w http.ResponseWriter, r *http.Request) {
    // 实现省略
}

// GET /api/rules/preview
// 预览规则应用效果（不实际保存）
func (h *RuleHandler) PreviewRule(w http.ResponseWriter, r *http.Request) {
    var req struct {
        Rule       model.Rule                   `json:"rule"`
        OntologyID string                       `json:"ontology_id"`
        Context    model.RuleEvaluationContext  `json:"context"`
    }
    
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        http.Error(w, err.Error(), http.StatusBadRequest)
        return
    }
    
    preview, err := h.service.PreviewRule(r.Context(), &req.Rule, req.OntologyID, req.Context)
    if err != nil {
        http.Error(w, err.Error(), http.StatusInternalServerError)
        return
    }
    
    json.NewEncoder(w).Encode(preview)
}
```

### 2. Web UI 设计

创建 `web/rule-config.js`：

```javascript
// 规则配置组件
class RuleConfigPanel {
    constructor(containerId) {
        this.container = document.getElementById(containerId);
        this.render();
    }
    
    render() {
        this.container.innerHTML = `
            <div class="rule-config-panel">
                <div class="rule-list-section">
                    <h2>业务规则</h2>
                    <button onclick="ruleConfig.openRuleEditor()">+ 新建规则</button>
                    <div id="rule-list"></div>
                </div>
                
                <div class="rule-editor-section" id="rule-editor" style="display:none;">
                    <h2>规则编辑器</h2>
                    <form id="rule-form">
                        <!-- 基础信息 -->
                        <div class="form-group">
                            <label>规则名称</label>
                            <input type="text" name="name" required />
                        </div>
                        
                        <div class="form-group">
                            <label>描述</label>
                            <textarea name="description"></textarea>
                        </div>
                        
                        <!-- 作用域 -->
                        <div class="form-group">
                            <label>作用域</label>
                            <select name="scope" onchange="ruleConfig.onScopeChange(this.value)">
                                <option value="global">全局</option>
                                <option value="tenant">租户</option>
                                <option value="user">用户</option>
                            </select>
                        </div>
                        
                        <div class="form-group" id="scope-target-group" style="display:none;">
                            <label>作用域目标</label>
                            <input type="text" name="scope_target" placeholder="tenant_id 或 user_id" />
                        </div>
                        
                        <!-- 规则类型 -->
                        <div class="form-group">
                            <label>规则类型</label>
                            <select name="type" onchange="ruleConfig.onTypeChange(this.value)">
                                <optgroup label="访问控制">
                                    <option value="hide_capability">隐藏查询能力</option>
                                    <option value="hide_projection">隐藏投影属性</option>
                                    <option value="hide_path">隐藏查询路径</option>
                                </optgroup>
                                <optgroup label="数据过滤">
                                    <option value="inject_filter">自动注入过滤</option>
                                    <option value="require_filter">强制要求过滤</option>
                                </optgroup>
                                <optgroup label="增强约束">
                                    <option value="forbid_filter">禁止过滤</option>
                                </optgroup>
                            </select>
                        </div>
                        
                        <!-- 目标选择 -->
                        <div class="form-group">
                            <label>应用本体</label>
                            <select name="ontology_id">
                                <option value="">所有本体</option>
                                <!-- 动态加载本体列表 -->
                            </select>
                        </div>
                        
                        <div class="form-group">
                            <label>目标 IRI</label>
                            <div id="target-iris-container">
                                <input type="text" class="target-iri" placeholder="http://example.com/onto#Entity" />
                                <button type="button" onclick="ruleConfig.addTargetIRI()">+ 添加</button>
                            </div>
                        </div>
                        
                        <!-- 规则参数（动态生成） -->
                        <div id="rule-params-container"></div>
                        
                        <!-- 生效条件（可选） -->
                        <div class="form-group">
                            <label>生效条件（可选）</label>
                            <div id="conditions-container">
                                <button type="button" onclick="ruleConfig.addCondition()">+ 添加条件</button>
                            </div>
                        </div>
                        
                        <!-- 优先级 -->
                        <div class="form-group">
                            <label>优先级</label>
                            <input type="number" name="priority" value="0" />
                        </div>
                        
                        <!-- 操作按钮 -->
                        <div class="form-actions">
                            <button type="button" onclick="ruleConfig.previewRule()">预览效果</button>
                            <button type="submit">保存规则</button>
                            <button type="button" onclick="ruleConfig.closeRuleEditor()">取消</button>
                        </div>
                    </form>
                </div>
                
                <!-- 预览面板 -->
                <div class="rule-preview-section" id="rule-preview" style="display:none;">
                    <h3>规则预览</h3>
                    <div id="preview-content"></div>
                </div>
            </div>
        `;
        
        this.loadRules();
    }
    
    async loadRules() {
        const response = await fetch('/api/rules');
        const rules = await response.json();
        
        const listHtml = rules.map(rule => `
            <div class="rule-item ${rule.status}">
                <div class="rule-header">
                    <h3>${rule.name}</h3>
                    <span class="rule-scope ${rule.scope}">${rule.scope}</span>
                    <span class="rule-type">${this.translateType(rule.type)}</span>
                </div>
                <div class="rule-description">${rule.description || ''}</div>
                <div class="rule-actions">
                    <button onclick="ruleConfig.editRule('${rule.id}')">编辑</button>
                    ${rule.status === 'active' ? 
                        `<button onclick="ruleConfig.deactivateRule('${rule.id}')">停用</button>` :
                        `<button onclick="ruleConfig.activateRule('${rule.id}')">启用</button>`
                    }
                    <button onclick="ruleConfig.deleteRule('${rule.id}')" class="danger">删除</button>
                </div>
            </div>
        `).join('');
        
        document.getElementById('rule-list').innerHTML = listHtml || '<p>暂无规则</p>';
    }
    
    onTypeChange(type) {
        const paramsContainer = document.getElementById('rule-params-container');
        
        switch (type) {
            case 'inject_filter':
                paramsContainer.innerHTML = `
                    <div class="form-group">
                        <label>投影 URI</label>
                        <input type="text" name="param_projection_uri" placeholder="http://example.com/onto#tenantId" />
                    </div>
                    <div class="form-group">
                        <label>操作符</label>
                        <select name="param_operator">
                            <option value="eq">=</option>
                            <option value="in">IN</option>
                            <option value="gt">&gt;</option>
                            <option value="lt">&lt;</option>
                        </select>
                    </div>
                    <div class="form-group">
                        <label>值</label>
                        <input type="text" name="param_value" placeholder="\${tenant_id}" />
                    </div>
                    <div class="form-group">
                        <label>
                            <input type="checkbox" name="param_required" />
                            必需（无法覆盖）
                        </label>
                    </div>
                `;
                break;
                
            case 'require_filter':
                paramsContainer.innerHTML = `
                    <div class="form-group">
                        <label>必需投影 URI</label>
                        <input type="text" name="param_required_projection" placeholder="http://example.com/onto#date" />
                    </div>
                `;
                break;
                
            default:
                paramsContainer.innerHTML = '';
        }
    }
    
    async previewRule() {
        const formData = new FormData(document.getElementById('rule-form'));
        const rule = this.formDataToRule(formData);
        
        const response = await fetch('/api/rules/preview', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({
                rule: rule,
                ontology_id: formData.get('ontology_id'),
                context: {
                    user_id: 'preview_user',
                    tenant_id: 'preview_tenant',
                }
            })
        });
        
        const preview = await response.json();
        
        document.getElementById('rule-preview').style.display = 'block';
        document.getElementById('preview-content').innerHTML = `
            <h4>影响的能力：${preview.affected_capabilities.length}</h4>
            <ul>
                ${preview.affected_capabilities.map(cap => `<li>${cap.subject_class_uri}</li>`).join('')}
            </ul>
        `;
    }
    
    formDataToRule(formData) {
        // 构建规则对象（省略）
    }
    
    translateType(type) {
        const translations = {
            'hide_capability': '隐藏能力',
            'hide_projection': '隐藏投影',
            'hide_path': '隐藏路径',
            'inject_filter': '注入过滤',
            'require_filter': '强制过滤',
            'forbid_filter': '禁止过滤',
        };
        return translations[type] || type;
    }
}

// 初始化
const ruleConfig = new RuleConfigPanel('rule-config-container');
```

### 3. UI 样式

```css
/* web/styles.css */

.rule-config-panel {
    display: grid;
    grid-template-columns: 300px 1fr 300px;
    gap: 20px;
    padding: 20px;
}

.rule-list-section {
    border-right: 1px solid #ddd;
    padding-right: 20px;
}

.rule-item {
    border: 1px solid #e0e0e0;
    border-radius: 4px;
    padding: 12px;
    margin-bottom: 8px;
}

.rule-item.active {
    border-left: 3px solid #4caf50;
}

.rule-item.inactive {
    opacity: 0.6;
    border-left: 3px solid #999;
}

.rule-scope {
    display: inline-block;
    padding: 2px 8px;
    border-radius: 3px;
    font-size: 11px;
    font-weight: bold;
}

.rule-scope.global {
    background: #2196f3;
    color: white;
}

.rule-scope.tenant {
    background: #ff9800;
    color: white;
}

.rule-scope.user {
    background: #9c27b0;
    color: white;
}

.form-group {
    margin-bottom: 16px;
}

.form-group label {
    display: block;
    margin-bottom: 4px;
    font-weight: 500;
}

.form-group input,
.form-group select,
.form-group textarea {
    width: 100%;
    padding: 8px;
    border: 1px solid #ddd;
    border-radius: 4px;
}

.form-actions {
    display: flex;
    gap: 8px;
    margin-top: 20px;
}

.form-actions button {
    padding: 8px 16px;
}

.rule-preview-section {
    border-left: 1px solid #ddd;
    padding-left: 20px;
}

button.danger {
    background: #f44336;
    color: white;
}
```

---

## 实施路线图

### Phase 1：核心架构（3 周）

**目标**：建立规则引擎框架和基础数据模型

- [ ] 规则数据模型设计（`Rule`, `RuleConfig`, `EnhancedCapabilityCatalog`）
- [ ] 规则存储层实现（PostgreSQL Repository）
- [ ] 规则引擎核心（`Engine.Apply`）
- [ ] 实现 3 种规则类型：`hide_capability`, `hide_projection`, `inject_filter`
- [ ] 单元测试 + 集成测试

**交付物**：
- `internal/rule/model/`
- `internal/rule/repo/`
- `internal/rule/engine/`
- 数据库迁移脚本

### Phase 2：运行时集成（2 周）

**目标**：将规则引擎集成到查询流程

- [ ] 修改 `SemanticContextHandler` 返回增强目录
- [ ] 修改 `validateOntologyQueryForCapability` 应用规则
- [ ] 实现 SPARQL 过滤注入
- [ ] 端到端测试

### Phase 3：管理 API（1 周）

**目标**：提供规则 CRUD API

- [ ] 规则 HTTP Handler
- [ ] 规则 CRUD 接口
- [ ] 规则预览接口
- [ ] API 文档

### Phase 4：可视化界面（2 周）

**目标**：提供友好的规则配置 UI

- [ ] 规则列表页面
- [ ] 规则编辑器（表单）
- [ ] 规则预览功能
- [ ] 规则模板库（常见场景）

### Phase 5：高级特性（2 周）

**目标**：完善规则系统

- [ ] 规则版本管理
- [ ] 规则审计日志
- [ ] 规则性能优化（缓存）
- [ ] 规则冲突检测

---

## 规则示例场景

### 场景 1：多租户隔离

```json
{
  "name": "租户数据隔离",
  "scope": "global",
  "type": "inject_filter",
  "config": {
    "target_iris": ["http://ex.com/Order", "http://ex.com/Customer"],
    "params": {
      "projection_uri": "http://ex.com/tenantId",
      "operator": "eq",
      "value": "${tenant_id}",
      "required": true
    }
  },
  "status": "active",
  "priority": 100
}
```

### 场景 2：敏感数据隐藏

```json
{
  "name": "隐藏薪资数据",
  "scope": "global",
  "type": "hide_projection",
  "config": {
    "target_iris": ["http://ex.com/salary", "http://ex.com/bonus"],
    "conditions": [
      {
        "field": "user.role",
        "operator": "not_in",
        "value": ["admin", "hr"]
      }
    ]
  },
  "status": "active",
  "priority": 90
}
```

### 场景 3：部门数据权限

```json
{
  "name": "部门数据权限",
  "scope": "user",
  "scope_target": "user_123",
  "type": "inject_filter",
  "config": {
    "target_iris": ["http://ex.com/Employee"],
    "params": {
      "projection_uri": "http://ex.com/department",
      "operator": "in",
      "value": ["engineering", "product"],
      "required": true
    }
  },
  "status": "active",
  "priority": 80
}
```

### 场景 4：时间窗口限制

```json
{
  "name": "工作时间访问控制",
  "scope": "global",
  "type": "hide_capability",
  "config": {
    "target_iris": ["http://ex.com/SensitiveReport"],
    "conditions": [
      {
        "field": "time.hour",
        "operator": "not_between",
        "value": [9, 18]
      }
    ]
  },
  "status": "active",
  "priority": 70
}
```

---

## 性能优化策略

### 1. 规则缓存

```go
// 文件：internal/rule/engine/cache.go

type CachedEngine struct {
    engine *Engine
    cache  *sync.Map // key: "user:tenant:ontology" -> *EnhancedCapabilityCatalog
    ttl    time.Duration
}

func (e *CachedEngine) Apply(
    ctx context.Context,
    catalog *model.CapabilityCatalog,
    evalCtx ruleModel.RuleEvaluationContext,
) (*ruleModel.EnhancedCapabilityCatalog, error) {
    cacheKey := fmt.Sprintf("%s:%s:%s", evalCtx.UserID, evalCtx.TenantID, catalog.OntologyID)
    
    if cached, ok := e.cache.Load(cacheKey); ok {
        entry := cached.(*cacheEntry)
        if time.Since(entry.cachedAt) < e.ttl {
            return entry.catalog, nil
        }
    }
    
    // 缓存未命中，应用规则
    enhanced, err := e.engine.Apply(ctx, catalog, evalCtx)
    if err != nil {
        return nil, err
    }
    
    e.cache.Store(cacheKey, &cacheEntry{
        catalog:  enhanced,
        cachedAt: time.Now(),
    })
    
    return enhanced, nil
}

type cacheEntry struct {
    catalog  *ruleModel.EnhancedCapabilityCatalog
    cachedAt time.Time
}
```

### 2. 规则索引

```sql
-- 优化规则查询性能
CREATE INDEX idx_rules_scope_target ON rules(scope, scope_target, status);
CREATE INDEX idx_rules_ontology_status ON rules((config->>'ontology_id'), status);
CREATE INDEX idx_rules_priority_created ON rules(priority DESC, created_at ASC) WHERE status = 'active';
```

---

## 总结

### 核心调整

| 维度 | 旧方案（v1） | 新方案（v2） |
|------|------------|------------|
| **应用时机** | 编译期（摄取时） | 运行期（查询时） |
| **规则存储** | 与本体绑定 | 独立存储 |
| **更新方式** | 重新摄取 | 热更新 |
| **权限粒度** | 全局 | 用户/租户/全局 |
| **性能影响** | 零（已烘焙） | 小（可缓存） |

### 核心优势

1. ✅ **灵活性**：规则可随时修改，立即生效
2. ✅ **权限控制**：支持用户级、租户级、全局级规则
3. ✅ **独立管理**：规则与本体解耦，独立版本管理
4. ✅ **可视化配置**：友好的 UI，降低配置门槛
5. ✅ **向后兼容**：无规则时降级为纯净 CapabilityCatalog

### 实施建议

1. **Phase 1 优先**：先建立核心引擎和 3 种基础规则类型
2. **快速验证**：用一个真实场景（如多租户隔离）端到端测试
3. **逐步完善**：UI 可以后做，先用 API 测试规则功能
4. **性能监控**：从一开始就监控规则应用耗时，确保 < 50ms

---

**维护者**：竹子 + Claude Sonnet 5  
**创建日期**：2026-08-17  
**版本**：2.0
