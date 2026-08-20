# 规则指导架构：工作流 vs 规则引擎 vs rule_guidance

本文档定义了 SPARQL 查询生成链路中三层职责的边界。

## 三层架构

```
┌─────────────────────────────────────────────────────────────┐
│  规则引擎 (Rule Engine)                                      │
│  数据约束的唯一来源                                            │
│  inject_filter / forbid_filter / hide_capability ...         │
│                                                             │
│  通过 API 管理：POST /api/rules                              │
│  运行时写入：capability.RequiredFilters + FilterConstraints   │
└──────────────────────────────┬──────────────────────────────┘
                               │ 运行时读取
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  rule_guidance (动态渲染层)                                   │
│  将规则翻译为 LLM 可理解的自然语言指令                           │
│                                                             │
│  输出位置：semantic_context 返回的 rule_guidance 字段           │
│  生成逻辑：buildRuleGuidance() / buildSkillPromptHint()       │
│  内容来源：capability.FilterConstraints 中的 operator          │
└──────────────────────────────┬──────────────────────────────┘
                               │ 作为上下文数据传给 LLM
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  工作流 Prompt (Agent 节点 system_prompt)                     │
│  结构性指令：输出格式、输入使用方式、通用模式                      │
│                                                             │
│  不包含具体业务逻辑（如"必须精确匹配企业名称"）                    │
│  只说"遵循 semantic_context 中的约束"                          │
└─────────────────────────────────────────────────────────────┘
```

## 各层职责边界

### 规则引擎（数据层）

| 管什么 | 不管什么 |
|--------|----------|
| 哪些谓词必须过滤 | 输出格式 |
| 允许什么操作符（equals/contains） | SPARQL 语法规则 |
| 禁止使用哪些谓词/类 | 如何选择 capability |
| 隐藏哪些能力 | 如何组合 input_mappings |
| 注入额外投影 | LLM 温度、模型选择 |

**特征**：通过 API 动态管理，不需要改代码或重启；按 ontology_id 和 target_iris 精确作用。

**示例**：
```json
{
  "type": "inject_filter",
  "target_iris": ["http://ontofly.dev/ontology/Enterprise"],
  "config": {
    "projection_uri": "http://ontofly.dev/ontology/entity_name",
    "operator": "equals"
  }
}
```

### rule_guidance（翻译层）

| 管什么 | 不管什么 |
|--------|----------|
| 将 operator 渲染为自然语言 | 定义规则本身 |
| 告知 LLM 过滤模式 | 验证 SPARQL 是否合规 |
| 传递业务约束上下文 | 执行查询 |

**特征**：纯函数，从 `FilterConstraints` 到字符串的确定性映射；不持久化、不缓存。

**渲染规则**：
- `operator: "equals"` → `"过滤 X 时必须使用精确匹配 FILTER(?X = \"值\")，严禁 CONTAINS/REGEX"`
- `operator: "contains"` → `"过滤 X 时使用 FILTER(CONTAINS(?X, \"值\"))"`
- 其他 → 使用 `description` 字段原文输出

**代码位置**：
- 工作流 skill 路径：`internal/skill/service/ontology.go` → `buildRuleGuidance()`
- MCP tool 路径：`internal/ontology/tool/query_context.go` → `buildRuleGuidance()`

### 工作流 Prompt（结构层）

| 管什么 | 不管什么 |
|--------|----------|
| 输出 JSON 格式 | 具体用哪个谓词过滤 |
| 如何使用 semantic_bindings | 什么操作符是允许的 |
| DISTINCT / LIMIT 要求 | 哪些能力被隐藏 |
| 选择 capability 的策略 | 具体业务规则内容 |

**特征**：写在 `examples/default_data_query_agent.json` 的 `system_prompt` 中；变更需要重新发布 agent。

**当前 query_plan prompt**：
```
从 semantic_context.capabilities 中选择与 question 数据意图最匹配的 capability。
生成规则：
- 用 semantic_bindings.bindings 中对应所选 capability class 的 predicate 做精确过滤
- 只使用所选 capability 的 projections 和 verified query_paths，禁止猜测 IRI
- 必须 DISTINCT，LIMIT ≤ 50
输出 JSON：{"capability_id": "", "purpose": "", "sparql": ""}
```

## 判断标准

当你需要新增一条查询约束时，按以下标准决定放在哪一层：

```
这个约束是否因 ontology/业务场景不同而变化？
  ├─ 是 → 规则引擎（通过 API 创建规则）
  └─ 否 → 这个约束是关于输出格式还是数据过滤？
           ├─ 数据过滤 → 规则引擎
           └─ 输出格式/流程控制 → 工作流 prompt
```

**永远不要**在 Go 代码中硬编码业务规则（如"企业名称必须精确匹配"）。这类约束必须通过规则引擎管理，通过 `rule_guidance` 动态传递。

## 数据流完整路径

```
1. 管理员通过 POST /api/rules 创建 inject_filter 规则
2. 规则引擎 EnhanceCatalog() 在运行时将规则写入 capability：
   - RequiredFilters: ["http://ontofly.dev/ontology/entity_name"]
   - FilterConstraints: {"entity_name": {operator: "equals"}}
3. semantic_context 工具执行时：
   - 搜索相关 capabilities
   - 读取 FilterConstraints
   - buildRuleGuidance() 渲染为："过滤 entity_name 时必须精确匹配..."
   - 输出 rule_guidance 字段
4. query_plan 节点接收 semantic_context（含 rule_guidance）作为 LLM 上下文
5. LLM 生成符合约束的 SPARQL
6. validate_query 验证 RequiredFilters 是否被满足
7. execute 发送 SPARQL 到 Ontop
```

## 相关文件

- `internal/rule/engine/engine.go` — 规则应用逻辑
- `internal/ontology/model/ontology.go` — FilterConstraint 类型定义
- `internal/skill/service/ontology.go` — skill 路径的 rule_guidance 生成
- `internal/ontology/tool/query_context.go` — MCP 路径的 rule_guidance 生成
- `docs/rule-engine-implementation-spec.md` — 规则引擎完整规范
