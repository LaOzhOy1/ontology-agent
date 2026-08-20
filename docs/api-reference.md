# Agent Builder API 接口文档

## 概述

Agent Builder 通过对话驱动 Agent 的创建和调整。本文档只包含 Builder 需要暴露和调用的接口。

认证：`X-API-Key` 头（开启 AlitaSense 时使用 JWT Bearer token）。

---

## 一、Builder 对话接口

Builder 本身是一个 Agent，通过标准工作流执行接口对话：

### POST /agents/agent-builder/run

启动 Builder 对话。

```json
// Request
{
  "input": "帮我创建一个查询企业股东信息的 agent",
  "session_id": "builder-session-001"
}

// Response: SSE event stream
event: node
data: {"run_id":"run_xxx","node_id":"plan","status":"waiting_human","output":{"human_prompt":"方案如下...确认？","options":[{"id":"confirm","label":"确认"},{"id":"adjust","label":"需要调整"}]}}

event: builder_preview
data: {"agent_id":"shareholder-query-agent","nodes":16,"edges":17,"preview_url":"/agents/shareholder-query-agent/draft"}

event: builder_action
data: {"action":"published","agent_id":"shareholder-query-agent","version":"v1"}
```

**SSE 事件类型**：

| event | 说明 |
|-------|------|
| `node` | 标准节点执行事件（status: started/completed/failed/waiting_human） |
| `builder_preview` | 生成了 Agent 定义预览，前端可渲染工作流图 |
| `builder_action` | Builder 完成了一个操作（create/update/publish） |

### POST /runs/{run_id}/resume

恢复 Builder HITL 暂停（确认方案、选择模板等）。

```json
// Request
{
  "human_input": "确认，但把 summarize 换成 deepseek-v4-pro",
  "option": { "id": "confirm" }
}

// Response: SSE event stream（继续后续步骤）
```

---

## 二、Builder 内部调用的已有接口

Builder 工作流内部通过 Skill 调用以下接口（不额外暴露新端点）：

### Agent 管理

| 操作 | 方法 | 路径 | Builder 用途 |
|------|------|------|------|
| 列出 Agent | GET | `/agents` | 展示可用模板 |
| 读取定义 | GET | `/agents/{id}/draft` | 加载待调整的 Agent |
| 写入定义 | PUT | `/agents/{id}/draft` | 保存生成/修改的 Agent |
| 发布 | POST | `/agents/{id}/publish` | 用户确认后发布 |
| 版本列表 | GET | `/agents/{id}/versions` | 回滚参考 |
| 回滚 | POST | `/agents/{id}/rollback` | 撤销操作 |

### 本体服务

| 操作 | 方法 | 路径 | Builder 用途 |
|------|------|------|------|
| 列出本体 | GET | `/api/ontologies` | 选择本体绑定 |
| 获取能力 | GET | `/api/ontologies/{id}/capabilities` | 确定可查询的数据维度 |

### 规则引擎

| 操作 | 方法 | 路径 | Builder 用途 |
|------|------|------|------|
| 创建规则 | POST | `/api/rules` | 为新 Agent 配套创建 inject_filter 等规则 |
| 列出规则 | GET | `/api/rules` | 查看现有规则避免冲突 |

### 辅助

| 操作 | 方法 | 路径 | Builder 用途 |
|------|------|------|------|
| Skill 目录 | GET | `/ui-catalog` | 获取可绑定到 tool 节点的 skill 列表 |
| 模型列表 | GET | `/model-providers` | 选择 agent 节点的 LLM 模型 |

---

## 三、Builder 内部 Skill 工具（待实现）

这些是 Builder 工作流中 LLM 可调用的工具，不直接暴露为 HTTP 端点：

### Skill: `workflow_schema`

| 工具 | 输入 | 输出 | 说明 |
|------|------|------|------|
| `get_node_types` | — | 节点类型 + config schema | LLM 了解可用节点 |
| `get_skill_catalog` | — | skill/tool 列表 + 参数定义 | LLM 选择 tool 节点绑定 |
| `validate_definition` | `{definition}` | `{valid, errors}` | 校验生成的 JSON |

### Skill: `agent_management`

| 工具 | 输入 | 输出 | 说明 |
|------|------|------|------|
| `list_agents` | — | Agent 摘要列表 | 模板选择 |
| `get_agent` | `{agent_id}` | 完整定义 | 加载现有 Agent |
| `create_agent` | `{definition}` | `{agent_id, status}` | 创建 + 发布 |
| `update_agent` | `{agent_id, patches}` | `{definition}` | 增量更新 |
| `publish_agent` | `{agent_id}` | `{version}` | 发布 |
| `clone_agent` | `{source_id, new_id}` | `{definition}` | 克隆为模板 |

### Skill: `prompt_writer`

| 工具 | 输入 | 输出 | 说明 |
|------|------|------|------|
| `generate_prompt` | `{role, inputs, output_schema, constraints}` | 结构化 prompt | 按规范生成节点 prompt |
| `review_prompt` | `{prompt, context}` | 优化建议 | 审查现有 prompt |

---

## 四、数据格式

### Agent Definition

```json
{
  "id": "agent-id",
  "execution": { "max_steps": 50, "timeout_ms": 300000 },
  "ontology_binding": {
    "ontology_id": "ontobiz-enterprise",
    "version": "1",
    "mapping_ids": ["ontobiz-enterprise-mapping"]
  },
  "nodes": [...],
  "edges": [...]
}
```

### 节点类型

| type | config 字段 | 用途 |
|------|-------------|------|
| `trigger` | `trigger_config` | 入口，定义输入变量 |
| `tool` | `tool_config` | 调用 skill tool |
| `agent` | `agent_config` | LLM 推理 |
| `if_else` | `if_else_config` | 条件分支 |
| `code` | `code_config` | JavaScript 执行 |
| `variable_aggregator` | `aggregator_config` | 多路汇聚 |
| `end` | — | 结束 |

### 边

```json
{ "from": "node_a", "to": "node_b" }
{ "from": "branch_node", "to": "target", "fromHandle": "case_id_or_else" }
```

---

## 五、对话场景

### 从零创建

```
用户: 创建一个查询企业法人信息的 agent
Builder: [HITL] 方案：trigger → safety → intent → entity_resolution →
  semantic_bind → semantic_context → query_plan → validate → execute → summarize → end
  本体：ontobiz-enterprise，目标：Enterprise (legal_person)
  确认？
用户: 确认
Builder: [builder_action] ✅ published "legal-person-query-agent"
```

### 基于模板

```
用户: 基于企业数据查询 agent，创建只查风险的版本
Builder: [HITL] 克隆 default-data-query-agent，调整 query_plan prompt 聚焦风险类，
  添加 inject_filter 规则。确认？
用户: 确认
Builder: [builder_action] ✅ published "enterprise-risk-agent"
```

### 调整现有

```
用户: 把 summarize 节点换成 deepseek-v4-pro
Builder: [builder_action] ✅ updated + published v2
```
