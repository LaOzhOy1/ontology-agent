# OntoFly 工作流编辑指南（AI 辅助编排）

> **目标读者**：使用 AI 编辑器（如 Claude Code）辅助编排 OntoFly Agent 工作流的工程师
>
> **核心原则**：优先通过变量传递和工作流编排解决问题，不轻易修改节点内部逻辑

---

## 一、获取当前可用工具和能力

### 1.1 查看已注册的 Skill 列表

```bash
# 获取 UI Catalog 中注册的所有 Skill
curl -s http://localhost:8080/ui-catalog -H "X-API-Key: dev-api-key" | python3 -c "
import json, sys
data = json.load(sys.stdin)
for skill in data.get('skills', []):
    tools = [t['id'] for t in skill.get('tools', [])]
    print(f\"  {skill['id']:30s} tools: {tools}\")
"
```

### 1.2 查看当前 Agent 的工作流结构

```bash
# 获取 Agent 定义（draft 版本）
curl -s "http://localhost:8080/agents/{agent_id}/draft" \
  -H "X-API-Key: dev-api-key" | python3 -m json.tool

# 获取 Agent 摘要
curl -s "http://localhost:8080/agents" -H "X-API-Key: dev-api-key"
```

### 1.3 查看本体能力（Capabilities）

```bash
# 查看已发布本体的能力目录
cat /tmp/ontofly-ontology-artifacts/*/capabilities.json | python3 -c "
import json, sys
data = json.load(sys.stdin)
for cap in data.get('capabilities', []):
    projs = [p['name'] for p in cap.get('projections', [])]
    print(f\"{cap['subject_class_uri'].split('/')[-1]:20s} projections={projs}\")
"
```

### 1.4 查看业务规则

```bash
curl -s http://localhost:8080/rules -H "X-API-Key: dev-api-key"
```

---

## 二、工作流基础结构

### 2.1 节点类型

| 类型 | JSON type | 用途 | 关键配置 |
|------|-----------|------|---------|
| **触发器** | `trigger` | 工作流入口，接收用户输入 | `trigger_config.input_variable` |
| **工具** | `tool` | 调用注册的 Skill Tool | `tool_config.skill_id`, `tool_config.tool_name`, `tool_config.inputs` |
| **Agent** | `agent` | LLM 推理节点 | `agent_config.system_prompt`, `agent_config.input_mappings`, `agent_config.structured_output` |
| **代码** | `code` | JavaScript 确定性逻辑 | `code_config.code`, `code_config.outputs` |
| **条件分支** | `if_else` | 根据变量值分流 | `if_else_config.cases`, `if_else_config.else_case_id` |
| **聚合器** | `variable_aggregator` | 合并多个分支输出 | `aggregator_config.variables` |
| **结束** | `end` | 工作流终止 | — |

### 2.2 变量传递机制

**Selector 语法**：`["节点ID", "输出字段", "子字段"]`

```json
// 引用用户原始输入
{"selector": ["sys", "input"]}

// 引用某个 tool 节点的 data 字段
{"selector": ["semantic_context", "data"]}

// 引用 agent 节点的结构化输出
{"selector": ["entity_resolution", "structured_output", "entity_names"]}

// 引用 code 节点的输出变量
{"selector": ["danger", "answer"]}
```

**Tool 节点输入绑定**：
```json
{
  "tool_config": {
    "skill_id": "entity_filters",
    "tool_name": "build_entity_filters",
    "inputs": [
      {"name": "entity_names", "selector": ["entity_resolution", "structured_output", "entity_names"]}
    ]
  }
}
```

**Agent 节点输入映射**：
```json
{
  "agent_config": {
    "input_mappings": [
      {"name": "question", "selector": ["sys", "input"]},
      {"name": "filters", "selector": ["build_filters", "data", "filters"]},
      {"name": "semantic_context", "selector": ["semantic_context", "data"]}
    ]
  }
}
```

**常量输入**：
```json
{"name": "limit", "source": "constant", "value": 30}
```

### 2.3 边（Edges）

```json
// 普通连接
{"from": "safety", "to": "risk_branch"}

// 条件分支连接（source_handle 对应 case id）
{"from": "risk_branch", "source_handle": "safe", "to": "intent_classify"}
{"from": "risk_branch", "source_handle": "danger", "to": "danger"}
```

---

## 三、编排原则

### 3.1 核心原则：不轻易修改节点逻辑

❌ **不要这样做**：
- 修改 tool handler 的 Go 代码来适应特定场景
- 修改 agent system_prompt 中的硬编码逻辑
- 在代码节点中实现本应由工具完成的逻辑

✅ **应该这样做**：
- 通过 **变量传递** 将上游结果传给下游
- 通过 **增加节点** 在工作流中间插入处理步骤
- 通过 **条件分支** 让不同场景走不同路径
- 通过 **结构化输出** 让 agent 节点产出确定性数据
- 通过 **代码节点** 做数据变换（不做业务逻辑）

### 3.2 问题解决优先级

遇到工作流问题时，按以下顺序尝试：

1. **调整变量传递**：上游输出没有正确传给下游？检查 selector 路径
2. **插入中间节点**：数据格式不匹配？加一个 code 节点做转换
3. **增加条件分支**：不同场景需要不同处理？加 if_else 分流
4. **修改 system_prompt**：LLM 理解错误？调整提示而非代码
5. **增加新的 tool**：需要新的确定性能力？注册新 skill（最后手段）

### 3.3 典型编排模式

#### 模式 A：确定性处理 + LLM 理解

```
[Tool 节点: 确定性计算] → [Agent 节点: 用 LLM 解释结果]
```

示例：`build_filters`(确定性生成过滤条件) → `query_plan`(LLM 生成 SPARQL)

#### 模式 B：LLM 决策 + 条件路由

```
[Agent 节点: 分类/判断] → [If/Else: 路由] → [不同分支处理]
```

示例：`intent_classify`(判断意图) → `intent_branch`(路由) → query/general

#### 模式 C：数据收集 + 聚合

```
[分支 A] ──┐
            ├── [Aggregator: 合并输出]
[分支 B] ──┘
```

示例：danger/general/summarize → `result_merge`

---

## 四、当前可用的 Skills

### 4.1 实时获取方式

```bash
# 方法 1: 从 UI Catalog 获取（含中英文名称和描述）
curl -s http://localhost:8080/ui-catalog -H "X-API-Key: dev-api-key"

# 方法 2: 从代码获取（权威来源）
grep -A5 'Name:.*"' internal/skill/service/ontology.go | grep 'Name:\|Description:'
```

### 4.2 当前 Skill 清单

| Skill ID | Tool Name | 类型 | 功能 |
|----------|-----------|------|------|
| `input_safety` | `check_input_safety` | 确定性 | 检测输入安全风险 |
| `entity_resolution` | `resolve_entity` | LLM+HITL | 企业名称消歧 |
| `entity_filters` | `build_entity_filters` | 确定性 | 将企业名称映射为 SPARQL 过滤条件 |
| `semantic_context` | `get_semantic_context` | 确定性 | 加载本体能力和约束上下文 |
| `semantic_query` | `validate_semantic_query` | 确定性 | 校验 SPARQL 合法性 |
| `semantic_query` | `execute_semantic_query` | 确定性 | 执行 SPARQL 查询 |

### 4.3 每个 Tool 的输入输出

#### check_input_safety
- **输入**: `input` (string) — 用户原始输入
- **输出**: `{risk_level: "safe"|"danger", reason: string}`

#### resolve_entity
- **输入**: `entity_name` (string) — 企业简称或关键词
- **输出**: `{candidates: [...], total: int}` 或 HITL 等待用户选择

#### build_entity_filters
- **输入**: `entity_names` (string[]) — 消歧后的企业全称列表
- **输出**: `{filters: [{capability_id, predicate_uri, predicate_name, operator, values}], entity_names: [...]}`

#### get_semantic_context
- **输入**: `query` (string), `limit` (int, 可选)
- **输出**: `{mode, catalog, counts, capabilities: [...], constraints: [...]}`

#### validate_semantic_query
- **输入**: `sparql` (string), `purpose` (string), `capability_id` (string)
- **输出**: `{valid: true, sparql, capability_id, purpose}`

#### execute_semantic_query
- **输入**: `sparql` (string), `purpose` (string), `capability_id` (string)
- **输出**: `{columns: [...], rows: [...], row_count: int, sparql: string}`

---

## 五、修改工作流的操作步骤

### 5.1 读取当前工作流

```bash
curl -s "http://localhost:8080/agents/default-data-query-agent/draft" \
  -H "X-API-Key: dev-api-key" > /tmp/current_agent.json
```

### 5.2 修改工作流（Python 推荐）

```python
import json

with open('/tmp/current_agent.json') as f:
    data = json.load(f)
    agent = data['definition']

# 修改节点/边/映射...

# 保存
with open('/tmp/updated_agent.json', 'w') as f:
    json.dump({"definition": agent}, f, indent=2, ensure_ascii=False)
```

### 5.3 保存并发布

```bash
# 保存 draft
curl -s -X PUT "http://localhost:8080/agents/default-data-query-agent/draft" \
  -H "X-API-Key: dev-api-key" \
  -H "Content-Type: application/json" \
  -d @/tmp/updated_agent.json

# 发布
curl -s -X POST "http://localhost:8080/agents/default-data-query-agent/publish" \
  -H "X-API-Key: dev-api-key"
```

### 5.4 测试

```bash
# 触发一次运行（SSE 流式响应）
curl -s -N --max-time 60 -X POST \
  "http://localhost:8080/agents/default-data-query-agent/run" \
  -H "X-API-Key: dev-api-key" \
  -H "Content-Type: application/json" \
  -d '{"input": "华为技术有限公司的注册资本"}'
```

### 5.5 更新 Seed 文件

如果修改需要持久化为默认 Agent，同步更新：
```bash
cp examples/default_data_query_agent.json examples/default_data_query_agent.json.bak
# 将修改后的 agent 写入 seed
python3 -c "
import json
with open('/tmp/current_agent.json') as f:
    data = json.load(f)
with open('examples/default_data_query_agent.json', 'w') as f:
    json.dump(data['definition'], f, indent=2, ensure_ascii=False)
    f.write('\n')
"
# 清除 store 重启验证
rm -f /tmp/ontofly-agent-definitions.json
```

---

## 六、常见场景示例

### 6.1 增加一个中间处理步骤

**场景**：上游输出格式不符合下游需求

**方案**：插入 code 节点做数据变换

```json
{
  "id": "transform_data",
  "type": "code",
  "code_config": {
    "language": "javascript",
    "code": "function main(inputs) { return { result: inputs.raw_data.map(x => x.name) }; }",
    "inputs": [{"name": "raw_data", "selector": ["upstream_node", "data"]}],
    "outputs": {"result": {"type": "array"}}
  }
}
```

### 6.2 增加条件分支

**场景**：不同意图走不同处理逻辑

```json
{
  "id": "intent_branch",
  "type": "if_else",
  "if_else_config": {
    "cases": [
      {
        "id": "query",
        "conditions": [
          {"selector": ["classify", "structured_output", "intent"], "operator": "equals", "value": "query"}
        ]
      }
    ],
    "else_case_id": "general"
  }
}
```

### 6.3 修改 Agent 节点的输入上下文

**场景**：LLM 理解错误，需要给更多上下文

**不要**：修改 system_prompt 硬编码  
**应该**：在 input_mappings 中传入结构化数据

```json
{
  "agent_config": {
    "input_mappings": [
      {"name": "question", "selector": ["sys", "input"]},
      {"name": "filters", "selector": ["build_filters", "data", "filters"]},
      {"name": "context", "selector": ["some_tool", "data"]}
    ],
    "system_prompt": "依据 question、filters 和 context 生成查询。filters 已提供确定性的过滤条件，直接使用。"
  }
}
```

---

## 七、调试方法

### 7.1 查看运行日志

```bash
# 查看最近的运行事件
curl -s "http://localhost:8080/logs/runs" -H "X-API-Key: dev-api-key" | python3 -m json.tool | tail -50
```

### 7.2 查看单次运行的节点输出

```bash
# SSE 流中每个节点完成时会输出完整的 input/output
curl -s -N --max-time 60 -X POST \
  "http://localhost:8080/agents/{agent_id}/run" \
  -H "X-API-Key: dev-api-key" \
  -H "Content-Type: application/json" \
  -d '{"input": "测试输入"}' 2>&1 | grep "status.*completed"
```

### 7.3 直接测试单个 Tool

```bash
curl -s -X POST "http://localhost:8080/tools/debug" \
  -H "X-API-Key: dev-api-key" \
  -H "Content-Type: application/json" \
  -d '{
    "tool": "build_entity_filters",
    "arguments": {"entity_names": ["华为技术有限公司"]},
    "agent_id": "default-data-query-agent"
  }'
```

---

## 八、注意事项

1. **Seed 同步**：修改工作流后，同步更新 `examples/default_data_query_agent.json`，确保新部署自动加载最新版本
2. **Store 清除**：修改 seed 后需删除 `/tmp/ontofly-agent-definitions.json` 并重启，seed 才会重新加载
3. **JSON 校验**：修改 JSON 后用 `python3 -c "import json; json.load(open('file.json'))"` 验证
4. **向后兼容**：新增节点和边不会影响现有流程；修改 selector 路径需要同时检查所有引用该变量的下游节点
5. **确定性优先**：能用 tool/code 节点确定性完成的逻辑，不要交给 agent 节点猜测
