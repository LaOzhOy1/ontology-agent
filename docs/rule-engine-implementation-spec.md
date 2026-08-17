# 动态业务规则层：实现方案与验收标准

> **交付目标**：为 OntoFly 实现独立的业务规则引擎，运行时叠加在编译后的 CapabilityCatalog 之上
>
> **交付人**：同事
> **验收人**：竹子
> **创建日期**：2026-08-17

---

## 一、需求摘要

| # | 需求 | 约束 |
|---|------|------|
| 1 | 根据规则控制用户可访问的数据 | 双向：可收窄（隐藏）也可扩展（补充） |
| 2 | 规则可随时修改，实时生效 | 热加载，无需重新摄取本体 |
| 3 | 规则独立于本体存储 | 不绑定本体版本 |
| 4 | 无规则时正常运行 | 向后兼容 |
| 5 | 规则凌驾于本体之上 | 规则可覆盖本体推理结果 |
| 6 | 可视化配置界面 | 权限管理预留入口，暂不实现 |

---

## 二、架构设计

### 运行时数据流

```
摄取时（不变）：
  Ontology + Mapping → compileCapabilityCatalog → CapabilityCatalog (不可变)

运行时（新增）：
  Agent 查询请求
       ↓
  从存储加载 CapabilityCatalog
       ↓
  从规则存储加载 active rules
       ↓
  engine.ApplyRules(catalog, rules) → 增强后的 CapabilityCatalog
       ↓
  Skill Handlers 消费增强后的 catalog（无需改动 Handler 内部逻辑）
```

### 关键设计决策

1. **规则引擎输出类型不变**：`ApplyRules` 返回 `*ontologymodel.CapabilityCatalog`，不引入新的 `EnhancedCatalog` 类型。下游 Handler 无需改动。

2. **规则在 Handler 入口应用**：在 `runtime.Capabilities` 被消费之前，插入一层规则应用。

3. **规则存储用 JSON 文件**：与现有 `internal/ontology/repo/file_repository.go` 模式一致，后续可替换为数据库。

4. **无缓存（第一版）**：规则文件少且小，每次请求从磁盘读取。未来可加内存缓存+文件 watch。

---

## 三、目录结构

```
internal/rule/
├── model/
│   └── rule.go                # Rule, RuleType, AppliedRuleEntry
├── repo/
│   ├── repository.go          # Repository 接口定义
│   ├── file_repository.go     # JSON 文件存储实现
│   └── file_repository_test.go
├── engine/
│   ├── engine.go              # ApplyRules 核心逻辑
│   └── engine_test.go
└── handler/
    ├── http.go                # HTTP CRUD + preview
    └── http_test.go
```

---

## 四、数据模型

### 4.1 Rule（规则主体）

```go
// internal/rule/model/rule.go

package model

import "time"

type RuleType string

// 收窄类规则
const (
    RuleTypeHideCapability RuleType = "hide_capability"
    RuleTypeHideProjection RuleType = "hide_projection"
    RuleTypeHidePath       RuleType = "hide_path"
    RuleTypeForbidFilter   RuleType = "forbid_filter"
    RuleTypeInjectFilter   RuleType = "inject_filter"
)

// 扩展类规则
const (
    RuleTypeAddProjection      RuleType = "add_projection"
    RuleTypeAddPath            RuleType = "add_path"
    RuleTypeOverrideConstraint RuleType = "override_constraint"
)

type RuleStatus string

const (
    RuleStatusActive   RuleStatus = "active"
    RuleStatusInactive RuleStatus = "inactive"
)

type Rule struct {
    ID          string         `json:"id"`
    Name        string         `json:"name"`
    Description string         `json:"description,omitempty"`
    Type        RuleType       `json:"type"`
    Status      RuleStatus     `json:"status"`
    Priority    int            `json:"priority"`       // 数字越大越先应用
    OntologyID  string         `json:"ontology_id,omitempty"` // 空 = 全局
    TargetIRIs  []string       `json:"target_iris,omitempty"`
    TargetIDs   []string       `json:"target_ids,omitempty"`
    Config      map[string]any `json:"config,omitempty"`
    CreatedAt   time.Time      `json:"created_at"`
    UpdatedAt   time.Time      `json:"updated_at"`
}

type AppliedRuleEntry struct {
    RuleID   string   `json:"rule_id"`
    RuleName string   `json:"rule_name"`
    Type     RuleType `json:"type"`
    Affected []string `json:"affected,omitempty"`
}
```

### 4.2 CapabilityCatalog 扩展字段

在 `internal/ontology/model/ontology.go` 中新增：

```go
// QueryCapability 新增字段
RequiredFilters []string `json:"required_filters,omitempty"`
Deprecated      bool     `json:"deprecated,omitempty"`
DeprecateReason string   `json:"deprecate_reason,omitempty"`

// CapabilityProjection 新增字段
FilterDisabledReason string `json:"filter_disabled_reason,omitempty"`

// CapabilityCatalog 新增字段
AppliedRules []AppliedRuleEntry `json:"applied_rules,omitempty"`
```

**注意**：`AppliedRuleEntry` 定义在 `internal/rule/model/` 中，为避免循环依赖，在 `ontology/model` 中只用简单类型：

```go
// internal/ontology/model/ontology.go
type AppliedRuleEntry struct {
    RuleID   string `json:"rule_id"`
    RuleName string `json:"rule_name"`
    Type     string `json:"type"`
    Affected []string `json:"affected,omitempty"`
}
```

---

## 五、规则引擎核心

### 5.1 入口函数签名

```go
// internal/rule/engine/engine.go

package engine

import (
    ontologymodel "ontofly/internal/ontology/model"
    "ontofly/internal/rule/model"
)

// ApplyRules 将规则应用到 catalog 副本上并返回增强后的 catalog。
// 原始 catalog 不会被修改。无规则时返回原始 catalog 的拷贝。
func ApplyRules(catalog *ontologymodel.CapabilityCatalog, rules []model.Rule) *ontologymodel.CapabilityCatalog
```

### 5.2 处理逻辑伪代码（两阶段应用，安全关键）

**⚠️ 安全要求**：收窄规则永远在扩展规则之后应用。这保证了 `hide_projection(X)` 不可能被 `add_projection(X)` 覆盖。

```
1. 深拷贝 catalog（不修改原始数据）
2. 过滤 rules：只保留 status=active 且匹配当前 ontologyID 的规则
3. 按 priority 降序排序

4. ──── Phase 1: 扩展规则（先执行）────
   遍历排序后的规则，仅处理扩展类型：
     add_projection:
       向匹配的 Capability.Projections 追加新投影
     add_path:
       向 catalog.QueryPaths 追加新路径
       向相关 Capability.QueryPathIDs 追加新路径 ID
     override_constraint:
       修改匹配 Capability 的 Verification 字段

5. ──── Phase 2: 收窄规则（后执行，最终裁定）────
   遍历排序后的规则，仅处理收窄类型：
     hide_capability:
       从 catalog.Capabilities 中移除匹配 TargetIRIs/TargetIDs 的条目
     hide_projection:
       从每个 Capability.Projections 中移除匹配的投影
     hide_path:
       从 catalog.QueryPaths 中移除匹配的路径
       从每个 Capability.QueryPathIDs 中移除对应 ID
     forbid_filter:
       将匹配投影的 Filterable 设为 false，写入 FilterDisabledReason
     inject_filter:
       向匹配 Capability 的 RequiredFilters 追加 projection_uri

6. 记录 AppliedRules 审计日志（包含每条规则影响的 IRI 列表）
7. 返回增强后的 catalog
```

**关键保证**：Phase 2 的 hide 操作会覆盖 Phase 1 的 add 操作。如果同时存在 `add_projection(salary)` 和 `hide_projection(salary)`，最终结果是 salary 被隐藏。

**AppliedRules.Affected 字段**：对于 hide 类规则，`Affected` 中记录被隐藏的 **URI 列表**（不是 ID），供验证器做黑名单二次校验。

### 5.3 各规则类型的 Config 参数

| RuleType | Config 键 | 类型 | 必需 | 说明 |
|----------|-----------|------|------|------|
| `hide_capability` | — | — | — | 仅需 target_iris (class URI) |
| `hide_projection` | — | — | — | 仅需 target_iris (predicate URI) |
| `hide_path` | — | — | — | 仅需 target_iris (predicate URI) |
| `forbid_filter` | `reason` | string | 是 | 禁止原因 |
| `inject_filter` | `projection_uri` | string | 是 | 要注入过滤的投影 URI |
| `inject_filter` | `operator` | string | 是 | eq/in/gt/lt/contains |
| `inject_filter` | `value` | any | 是 | 过滤值（运行时替换变量） |
| `add_projection` | `capability_class` | string | 是 | 目标 capability 的 class URI |
| `add_projection` | `predicate_uri` | string | 是 | 新投影的谓词 URI |
| `add_projection` | `column` | string | 是 | 数据库列名 |
| `add_projection` | `datatype` | string | 否 | XSD 数据类型 URI |
| `add_projection` | `filterable` | bool | 否 | 默认 true |
| `add_path` | `from_class` | string | 是 | 起始类 URI |
| `add_path` | `to_class` | string | 是 | 目标类 URI |
| `add_path` | `predicate_uri` | string | 是 | 路径谓词 URI |
| `add_path` | `child_column` | string | 是 | JOIN 子列 |
| `add_path` | `parent_column` | string | 是 | JOIN 父列 |
| `override_constraint` | `target_id` | string | 是 | capability/path ID |
| `override_constraint` | `field` | string | 是 | mapping_valid/domain_range_valid/verified |
| `override_constraint` | `value` | bool | 是 | 新值 |

---

## 六、规则存储层

### 6.1 接口定义

```go
// internal/rule/repo/repository.go

type Repository interface {
    List(ctx context.Context) ([]model.Rule, error)
    ListActive(ctx context.Context) ([]model.Rule, error)
    Get(ctx context.Context, id string) (*model.Rule, error)
    Create(ctx context.Context, rule *model.Rule) error
    Update(ctx context.Context, rule *model.Rule) error
    Delete(ctx context.Context, id string) error
}
```

### 6.2 文件存储

- 存储路径：`data/rules/` 目录
- 每个规则一个文件：`data/rules/{id}.json`
- ID 生成：`rule_` + 8 位随机十六进制
- `ListActive` = 读取所有文件 → 过滤 `status == "active"`

---

## 七、运行时集成

### 7.1 集成位置：单一入口强制（安全关键）

**⚠️ 安全要求**：规则必须在 RuntimeContext 构建时统一应用，**不在各 Handler 中分散调用**。

原因：如果在 Handler 层逐个插入规则调用，新增 Handler 时可能遗漏，造成安全绕过。

集成位置：构建 `dto.RuntimeContext` 的地方（`internal/agentrun/service/service.go` 或 skill 分发入口），在 `Capabilities` 字段赋值时完成规则应用：

```go
// 在构建 RuntimeContext 时统一应用规则
func buildRuntimeContext(catalog *ontologymodel.CapabilityCatalog, ...) dto.RuntimeContext {
    // 加载规则并应用 —— 这是唯一的规则应用入口
    rules, _ := ruleRepo.ListActive(ctx)
    if catalog != nil && len(rules) > 0 {
        catalog = engine.ApplyRules(catalog, rules)
    }
    
    return dto.RuntimeContext{
        Capabilities: catalog, // 所有 Handler 拿到的都是规则增强版本
        // ...
    }
}
```

如果当前架构中 RuntimeContext 是在多个地方构建的，则将规则应用封装为一个公共函数，所有构建点必须调用：

```go
// internal/rule/engine/middleware.go

// EnhanceCatalog 是规则引擎的唯一公共入口。
// 所有构建 RuntimeContext 的代码路径必须调用此函数。
func EnhanceCatalog(ctx context.Context, catalog *ontologymodel.CapabilityCatalog, repo repo.Repository) *ontologymodel.CapabilityCatalog {
    if catalog == nil {
        return nil
    }
    rules, err := repo.ListActive(ctx)
    if err != nil || len(rules) == 0 {
        return catalog
    }
    return ApplyRules(catalog, rules)
}
```

### 7.2 依赖注入

`ruleRepo` 通过 `OntologyToolConfig` 或构造函数注入。具体方式参考现有 `ontologyService` 的注入模式。

### 7.3 RuntimeContext 结构不变

`dto.RuntimeContext` 字段不修改。规则对外透明——Handler 不知道也不需要知道规则是否被应用过。

### 7.4 SPARQL 验证器增强（纵深防御）

在 `validateCompiledCapabilityQuery`（`internal/skill/service/ontology.go:704`）中增加两道校验：

**校验 A：谓词 Allowlist**

```go
// 从 SPARQL WHERE 中提取所有三元组谓词 URI
predicatesInQuery := extractAllPredicateURIs(sparql)

// 构建允许列表 = projections + paths 中的谓词
allowedPredicates := map[string]bool{}
for _, proj := range capability.Projections {
    allowedPredicates[proj.PredicateURI] = true
}
for _, pathID := range capability.QueryPathIDs {
    if path, ok := pathsByID[pathID]; ok {
        allowedPredicates[path.PredicateURI] = true
    }
}

// 拒绝不在允许列表中的谓词
for _, pred := range predicatesInQuery {
    if !allowedPredicates[pred] {
        return fmt.Errorf("predicate %q is not permitted by capability %s", pred, capabilityID)
    }
}
```

**校验 B：黑名单二次检查**

```go
// 从 catalog.AppliedRules 中提取被 hide 规则明确禁止的 URI
hiddenURIs := map[string]bool{}
for _, entry := range catalog.AppliedRules {
    if entry.Type == "hide_projection" || entry.Type == "hide_path" || entry.Type == "hide_capability" {
        for _, uri := range entry.Affected {
            hiddenURIs[uri] = true
        }
    }
}

// 即使 allowlist 有遗漏，黑名单也能兜底
for _, pred := range predicatesInQuery {
    if hiddenURIs[pred] {
        return fmt.Errorf("predicate %q is restricted by business rule", pred)
    }
}
```

**效果**：即使规则引擎的 catalog 修改有 bug（比如 hide 了但 projections 中没删干净），验证器也能拦截。

---

## 八、HTTP API

### 8.1 路由注册

在 `cmd/api/main.go` 中新增：

```go
ruleHandler := rulehandler.New(ruleRepo, config.APIKey)
mux.Handle("/rules", ruleHandler)
mux.Handle("/rules/", ruleHandler)
```

### 8.2 端点定义

| Method | Path | 功能 | Request Body | Response |
|--------|------|------|-------------|----------|
| GET | `/rules` | 列出所有规则 | — | `[]Rule` |
| POST | `/rules` | 创建规则 | `Rule` (不含 id/时间) | `Rule` |
| GET | `/rules/{id}` | 获取单条规则 | — | `Rule` |
| PUT | `/rules/{id}` | 更新规则 | `Rule` | `Rule` |
| DELETE | `/rules/{id}` | 删除规则 | — | 204 |
| POST | `/rules/{id}/toggle` | 切换启用/停用 | — | `Rule` |
| POST | `/rules/preview` | 预览规则效果 | `{rule: Rule, ontology_id: string}` | `{affected_capabilities: [...], affected_paths: [...]}` |

### 8.3 Preview 逻辑

1. 加载指定 ontology 的 CapabilityCatalog
2. 将请求中的临时规则与已有 active rules 合并
3. 调用 `engine.ApplyRules`
4. 对比原始和增强后的 catalog，输出 diff

---

## 九、可视化界面

### 9.1 入口位置

在现有本体管理页面新增"规则"标签页（tab）。

### 9.2 页面结构

```
┌─────────────────────────────────────────────────┐
│ [本体] [映射] [能力] [规则] [权限(预留)]         │
├────────────────────┬────────────────────────────┤
│ 规则列表           │ 规则编辑器                  │
│                    │                            │
│ ┌──────────────┐  │  名称: [__________]        │
│ │ 隐藏薪资    ⚡│  │  类型: [hide_projection ▾] │
│ │ global/active│  │  目标 IRI: [+ 添加]        │
│ └──────────────┘  │  参数: (根据类型动态渲染)   │
│ ┌──────────────┐  │  优先级: [0]               │
│ │ 补充邮箱列  ⚡│  │                            │
│ │ global/active│  │  [预览效果] [保存] [取消]   │
│ └──────────────┘  │                            │
│                    ├────────────────────────────┤
│ [+ 新建规则]      │ 预览面板（点预览后显示）     │
│                    │ 影响的能力: 3 个            │
│                    │ - Enterprise (隐藏 salary) │
│                    │ - Employee (隐藏 salary)   │
└────────────────────┴────────────────────────────┘
```

### 9.3 前端实现要点

- 新建 `web/rule-config.js`
- 规则列表：调用 `GET /rules`，卡片式展示
- 编辑器：表单，`type` 选择后动态渲染对应参数字段
- 预览：调用 `POST /rules/preview`，展示影响的 capability 列表
- 状态切换：调用 `POST /rules/{id}/toggle`
- 权限 tab：预留空页面，显示"即将推出"

---

## 十、验收标准

### 10.1 功能验收

#### AC-1：规则 CRUD

- [ ] `POST /rules` 创建规则，返回带 ID 和时间戳的完整规则
- [ ] `GET /rules` 返回所有规则
- [ ] `PUT /rules/{id}` 更新规则，`updated_at` 变更
- [ ] `DELETE /rules/{id}` 删除规则，再 GET 返回 404
- [ ] `POST /rules/{id}/toggle` 切换状态（active ↔ inactive）

#### AC-2：收窄类规则

- [ ] **hide_capability**：创建规则隐藏某个 class → `InspectOntologyHandler` 返回结果中不含该 capability
- [ ] **hide_projection**：创建规则隐藏某个 predicate → capability 的 projections 中不含该投影
- [ ] **hide_path**：创建规则隐藏某个 path predicate → catalog 的 QueryPaths 中不含该路径，capability 的 QueryPathIDs 中不含该 ID
- [ ] **forbid_filter**：创建规则 → 匹配投影的 `Filterable` 变为 false，`FilterDisabledReason` 非空
- [ ] **inject_filter**：创建规则 → 匹配 capability 的 `RequiredFilters` 包含指定 URI

#### AC-3：扩展类规则

- [ ] **add_projection**：创建规则 → 匹配 capability 增加新的 projection 条目
- [ ] **add_path**：创建规则 → catalog.QueryPaths 增加新路径，对应 capability.QueryPathIDs 更新
- [ ] **override_constraint**：创建规则设置 `mapping_valid=true` → 匹配 capability 的 Verification 变更

#### AC-4：向后兼容

- [ ] 无规则时：所有现有测试通过，行为不变
- [ ] 规则存储目录不存在时：不报错，等同于空规则集
- [ ] 规则全部 inactive 时：等同于无规则

#### AC-5：热更新

- [ ] 创建规则后，下次 Agent 查询立即使用新规则（无需重启）
- [ ] 停用规则后，下次查询立即不再应用该规则
- [ ] 修改规则后，下次查询使用新版本

#### AC-6：优先级和冲突

- [ ] 优先级高的规则先应用
- [ ] 同类规则可叠加（如两条 hide_projection 分别隐藏不同属性）
- [ ] 冲突处理：收窄规则优先于扩展规则（先加后减 = 最终被减）

#### AC-7：预览功能

- [ ] `POST /rules/preview` 返回规则影响的 capability 和 path 列表
- [ ] 预览不会实际保存规则
- [ ] 预览结果与实际应用结果一致

#### AC-8：审计

- [ ] 应用规则后，返回的 catalog 中 `applied_rules` 字段包含所有生效规则的记录
- [ ] 每条记录包含 `rule_id`、`rule_name`、`type`、`affected`

### 10.2 性能验收

- [ ] `ApplyRules` 函数处理 10 条规则 + 典型 catalog（50 capabilities）耗时 < 10ms
- [ ] `ListActive` 在 100 条规则文件下耗时 < 50ms
- [ ] 整体请求延迟增加 < 20ms（对比无规则场景）

### 10.3 测试验收

- [ ] `engine_test.go`：每种规则类型至少 2 个测试（正例 + 空目标）
- [ ] `engine_test.go`：优先级排序测试
- [ ] `engine_test.go`：空规则列表 → 返回原始 catalog 拷贝
- [ ] `file_repository_test.go`：CRUD 完整测试
- [ ] `http_test.go`：每个端点至少 1 个 happy path 测试
- [ ] 现有 `capability_compiler_test.go` 全部通过（无回归）

### 10.4 代码质量验收

- [ ] `go build ./...` 无错误
- [ ] `go vet ./...` 无警告
- [ ] 新增代码有函数级注释（说明功能和参数含义）
- [ ] 不引入循环依赖（`rule` 可依赖 `ontology/model`，反过来不行）
- [ ] JSON 字段使用 `omitempty`，空值不序列化

### 10.5 UI 验收

- [ ] 规则列表页面可展示所有规则
- [ ] 可通过表单创建新规则
- [ ] 可编辑已有规则
- [ ] 可启用/停用规则
- [ ] 可删除规则
- [ ] 预览按钮显示规则影响范围
- [ ] "权限" tab 存在但标注为"即将推出"
- [ ] UI 国际化：中英文支持（至少中文）

### 10.6 安全性验收（⚠️ 必须全部通过）

#### AC-9：单一入口强制

- [ ] 规则在 RuntimeContext 构建时统一应用，**不在**各 Handler 中分散调用
- [ ] 所有 Handler 获取的 `runtime.Capabilities` 都是规则增强版本，无法接触原始 catalog
- [ ] 代码中只有一个调用 `engine.ApplyRules` / `engine.EnhanceCatalog` 的位置（或通过公共函数封装后的调用点）

#### AC-10：两阶段应用保证

- [ ] 引擎内部先执行扩展规则（add_projection, add_path, override_constraint），再执行收窄规则（hide_*, forbid_*, inject_filter）
- [ ] 测试：同时创建 `add_projection(salary)` 和 `hide_projection(salary)` → salary 最终**被隐藏**
- [ ] 测试：同时创建 `add_path(X)` 和 `hide_path(X)` → 路径最终**被隐藏**
- [ ] 测试：收窄规则的优先级数字无论高低，都在扩展规则之后执行

#### AC-11：SPARQL 验证器纵深防御

- [ ] `validateCompiledCapabilityQuery` 对 SPARQL WHERE 中每个三元组谓词做 allowlist 校验（只允许当前 capability 的 projections + paths 中的谓词）
- [ ] `validateCompiledCapabilityQuery` 从 `catalog.AppliedRules` 中提取 hide 类规则的 URI，做黑名单二次校验
- [ ] 测试：创建 hide_projection(salary) 规则后，构造包含 salary URI 的 SPARQL → 验证器返回错误
- [ ] 测试：不经过 InspectOntology，直接用被隐藏的 URI 手写 SPARQL → 验证器拒绝
- [ ] 测试：规则引擎故意不移除某 projection（模拟 bug），但黑名单校验仍然拦截该 URI

#### AC-12：catalog 不可变性

- [ ] `ApplyRules` 返回的是 catalog 的**深拷贝**，原始 catalog 不被修改
- [ ] 测试：调用 ApplyRules 后，原始 catalog 的 Capabilities/QueryPaths/Projections 数量不变
- [ ] 并发安全：多个请求同时读取同一 catalog + 不同规则，互不影响

---

## 十一、示例规则（用于开发自测）

### 隐藏薪资字段

```json
{
  "name": "隐藏薪资数据",
  "type": "hide_projection",
  "status": "active",
  "priority": 100,
  "target_iris": ["http://example.com/onto#salary", "http://example.com/onto#bonus"]
}
```

### 补充缺失的邮箱列

```json
{
  "name": "补充企业邮箱",
  "type": "add_projection",
  "status": "active",
  "priority": 50,
  "target_iris": ["http://example.com/onto#Enterprise"],
  "config": {
    "capability_class": "http://example.com/onto#Enterprise",
    "predicate_uri": "http://example.com/onto#email",
    "column": "contact_email",
    "datatype": "http://www.w3.org/2001/XMLSchema#string",
    "filterable": true
  }
}
```

### 强制过滤条件

```json
{
  "name": "交易必须带日期过滤",
  "type": "inject_filter",
  "status": "active",
  "priority": 90,
  "target_iris": ["http://example.com/onto#Transaction"],
  "config": {
    "projection_uri": "http://example.com/onto#transactionDate",
    "operator": "gt",
    "value": "2024-01-01"
  }
}
```

### 覆盖验证约束

```json
{
  "name": "强制启用旧路径",
  "type": "override_constraint",
  "status": "active",
  "priority": 80,
  "config": {
    "target_id": "path:abc123",
    "field": "verified",
    "value": true
  }
}
```

---

## 十二、实施顺序建议

```
Week 1: Step 1 (model) + Step 2 (engine + tests)
Week 2: Step 3 (repo) + Step 4 (运行时集成)
Week 3: Step 5 (HTTP API) + Step 6 (UI)
```

每步完成后可独立提 PR，我来 review。

---

## 十三、注意事项

1. **不要修改 `compileCapabilityCatalog`**：规则在运行时应用，不在编译期
2. **深拷贝 catalog**：`ApplyRules` 必须拷贝 catalog，不能修改原始数据（多个请求并发读）
3. **循环依赖**：`internal/rule` 可以 import `internal/ontology/model`，反过来不行。如果需要 `AppliedRuleEntry` 在 ontology model 中，定义为简单 struct（不引用 rule 包）
4. **ID 稳定性**：`add_projection` 和 `add_path` 生成的 ID 要稳定（基于规则 ID + 参数 hash），保证幂等
5. **规则删除安全**：删除规则 = 下次查询时不再应用，不需要回滚 catalog
6. **⚠️ 安全：单一入口**：规则应用必须在 RuntimeContext 构建时完成，不在 Handler 中分散调用。这是防止安全绕过的核心保证
7. **⚠️ 安全：两阶段执行顺序**：扩展先、收窄后。收窄结果不可被扩展覆盖。这是防止规则冲突导致数据泄漏的核心保证
8. **⚠️ 安全：AppliedRules.Affected 必须记录 URI**：hide 类规则的 Affected 字段必须记录被隐藏的 IRI（不是 capability ID），供验证器做黑名单校验
9. **⚠️ 安全：验证器纵深防御**：即使规则引擎有 bug，验证器的 allowlist + 黑名单双重校验也能拦截越权访问

---

## 十四、安全模型总结

```
┌─────────────────────────────────────────────────────────┐
│                   不可绕过的安全边界                      │
├─────────────────────────────────────────────────────────┤
│                                                         │
│  ┌─────────────────────────────────────────────────┐   │
│  │  Layer 0: 单一入口                               │   │
│  │  RuntimeContext 构建时强制应用规则               │   │
│  │  → Handler 无法接触原始 catalog                  │   │
│  └────────────────────┬────────────────────────────┘   │
│                       │                                 │
│  ┌────────────────────▼────────────────────────────┐   │
│  │  Layer 1: 信息隔离（软防线）                     │   │
│  │  InspectOntology 返回过滤后的能力列表           │   │
│  │  → LLM 不知道被隐藏的字段存在                   │   │
│  └────────────────────┬────────────────────────────┘   │
│                       │                                 │
│  ┌────────────────────▼────────────────────────────┐   │
│  │  Layer 2: 执行拦截（硬防线）                     │   │
│  │  validateCompiledCapabilityQuery                 │   │
│  │  ├─ Allowlist: 谓词必须在 capability 中存在     │   │
│  │  └─ Blacklist: AppliedRules 中 hide 的 URI 拦截 │   │
│  │  → 即使 LLM 猜到 URI 也无法执行                 │   │
│  └────────────────────┬────────────────────────────┘   │
│                       │                                 │
│  ┌────────────────────▼────────────────────────────┐   │
│  │  Layer 3: 两阶段保证                             │   │
│  │  扩展先执行 → 收窄后执行                         │   │
│  │  → hide 永远不会被 add 覆盖                      │   │
│  └─────────────────────────────────────────────────┘   │
│                                                         │
└─────────────────────────────────────────────────────────┘
```

### 攻击场景与防御对应

| 攻击场景 | 防御层级 | 防御机制 |
|---------|---------|---------|
| LLM 从 InspectOntology 看到隐藏字段 | Layer 0+1 | catalog 已过滤，不返回隐藏字段 |
| LLM hallucinate/猜测隐藏的 URI | Layer 2 | Allowlist 拒绝不在 projections 中的谓词 |
| 规则引擎 bug 导致 projection 未删除 | Layer 2 | Blacklist 二次校验兜底 |
| add_projection 覆盖 hide_projection | Layer 3 | 两阶段保证：收窄永远最后执行 |
| 新 Handler 忘记应用规则 | Layer 0 | 规则在 RuntimeContext 构建时已应用，Handler 拿到的就是最终版本 |
| Prompt injection 让 LLM 跳过验证 | 架构保证 | SPARQL 执行只能通过 QueryOntologyHandler → 必经验证器 |

