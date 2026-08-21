# Agent Builder 实现方案（修订版）

基于最新代码状态更新。核心变化：
- ✅ 已有 `todo_write` 内置工具 — Builder 的 plan 节点可以直接用 TodoList 展示进度
- ✅ 已有 MCP 分层搜索工具（`search_ontology` + `get_capability_detail`）— Builder 帮用户选择本体绑定时可用
- ✅ 已有 session memory — Builder 多轮对话可记住上下文
- ✅ 已有 MySQL 存储 — Agent 定义持久化
- ✅ 已有 `chat_display` 配置 — 控制前端渲染 todolist

---

## 一、定位

Builder 是内置 Agent 工作流（agent_id: `agent-builder`），开发者通过对话创建/调整其他 Agent。

---

## 二、入口

**主页**：Agent 列表上方 "AI 创建 Agent" 按钮 → 跳转 `/builder`

**Builder 页**（路由 `/builder`）：

```
┌────────────────────────────────────────────────────────┐
│  /builder                                              │
├────────────────────────┬───────────────────────────────┤
│                        │                               │
│  对话面板               │  工作流预览（实时渲染 draft）   │
│  （复用 SSE 对话组件）  │  （复用 workflow canvas）      │
│                        │                               │
│  内嵌 TodoList 面板     │                               │
│  （通过 todo_update    │                               │
│   事件自动渲染）       │                               │
│                        │                               │
├────────────────────────┴───────────────────────────────┤
│  状态栏：当前操作的 agent_id + 发布状态                  │
└────────────────────────────────────────────────────────┘
```

TodoList 不需要额外实现 — 直接启用 `enable_todo_list: true` + `chat_display.todolist: true`，前端已有 `buildTodoPanel` 组件。

---

## 三、工作流结构

```
trigger
  → builder_agent [agent, MCP + todo_list + memory + HITL]
  → end
```

**核心变化**：不需要拆成多个节点。Builder 用**单个 agent 节点 + MCP 工具循环**实现全部功能。

### 为什么是单节点而非多节点管道？

1. Builder 的交互是**多轮、非线性**的 — 用户可能中途改主意、追加要求、回退
2. 已有 `session memory` 支持跨轮对话
3. 已有 `todo_write` 让 LLM 自己管理进度
4. 已有 `HITL` 支持中间确认
5. MCP 工具循环让 LLM 按需调用（加载 schema → 规划 → 生成 → 校验 → 发布）

单节点 + 工具循环 = 最灵活的交互模式，避免固定管道限制对话自由度。

---

## 四、Agent 节点配置

```json
{
  "id": "builder_agent",
  "type": "agent",
  "agent_config": {
    "provider": "deepseek",
    "model_id": "deepseek-v4-pro",
    "temperature": 0,
    "system_prompt": "...(见下文）",
    "mcp_server_ids": ["agent-builder-service"],
    "enable_todo_list": true,
    "hitl": true,
    "memory_config": { "enabled": true, "window_size": 20 },
    "chat_display": { "todolist": true },
    "max_tool_rounds": 30
  }
}
```

---

## 五、MCP Server：`agent-builder-service`

新增一个内部 MCP server（和 `ontology-service` 同级），提供 Builder 专属工具：

### 工具列表

| 工具 | 输入 | 输出 | 用途 |
|------|------|------|------|
| `get_workflow_schema` | — | 节点类型 + config schema | LLM 了解可用构件 |
| `get_skill_catalog` | — | skill/tool 列表 + 参数 | 选择 tool 节点绑定 |
| `list_agents` | — | Agent 摘要列表 | 模板选择 |
| `get_agent_definition` | `{agent_id}` | 完整 definition JSON | 加载待修改 Agent |
| `save_agent_draft` | `{agent_id, definition}` | `{ok, errors?}` | 保存（含校验） |
| `publish_agent` | `{agent_id}` | `{version}` | 发布 |
| `clone_agent` | `{source_id, new_id}` | `{definition}` | 克隆模板 |
| `list_ontologies` | — | 可用本体列表 | 选择绑定 |
| `list_rules` | `{ontology_id?}` | 规则列表 | 查看现有规则 |
| `create_rule` | `{rule}` | `{rule_id}` | 创建配套规则 |

### 实现位置

```
internal/agentbuilder/
  service.go      — MCP server 实现（tools/list + tools/call）
  schema.go       — 节点类型 schema 生成
  management.go   — Agent CRUD 代理（调 DraftRepository）
```

注册方式：在 `configs/app.json` 的 `mcp_servers` 中添加：
```json
{
  "id": "agent-builder-service",
  "transport": "http",
  "url": "http://localhost:8080/_internal/builder-mcp"
}
```

或者直接做成 in-process MCP server（和 ontology-service 的 stdio 方式类似但走内部调用）。

---

## 六、System Prompt

```
# Agent Builder

你是 OntoFly Agent 工作流构建助手。通过对话帮助用户创建和调整 Agent 工作流。

## 工作模式
① 开始工作前调用 todo_write 建立任务清单
② 理解用户需求后，调用 get_workflow_schema + get_skill_catalog 了解可用构件
③ 如果是修改现有 Agent，调用 get_agent_definition 加载当前定义
④ 规划方案后暂停（HITL），展示方案等用户确认
⑤ 确认后生成完整 definition JSON
⑥ 调用 save_agent_draft 保存（自动校验）
⑦ 如果校验通过且用户同意，调用 publish_agent 发布
⑧ 每完成一步更新 todo_write

## Agent 节点 prompt 写作规范
- 格式：# 角色名 → ## 规则（①②③） → ## 禁忌 → ## 输出
- 第一条规则必须声明输入变量
- 克制精准，每句话有存在理由
- 禁止"赋能、抓手、闭环"等套话

## 约束
- tool 节点的 skill_id/tool_name 必须来自 get_skill_catalog 返回
- agent 节点可以配置 mcp_server_ids 使用 MCP 工具
- edges 必须覆盖所有节点，不能有孤立节点
- 每个 agent 必须有 trigger 和 end 节点
- 如果涉及本体数据查询，调用 list_ontologies 选择合适的绑定
```

---

## 七、TodoList 交互

Builder 自动维护 TodoList，前端通过已有 `todo_update` SSE 事件渲染：

```
事件流示例：
event: todo_update
data: {"todos":[
  {"title":"解析需求","status":"done"},
  {"title":"加载工作流 schema","status":"in_progress"},
  {"title":"规划工作流方案","status":"pending"},
  {"title":"生成 Agent 定义","status":"pending"},
  {"title":"校验并发布","status":"pending"}
]}
```

前端已有的 `buildTodoPanel` 组件自动渲染，不需要额外代码。

---

## 八、和现有系统的关系

```
┌─────────────────────────────────────────────────┐
│  agent-builder (单 agent 节点 + MCP 工具循环)    │
│                                                 │
│  LLM (deepseek-v4-pro)                          │
│    ├─ todo_write (内置)                          │
│    ├─ get_workflow_schema (MCP)                  │
│    ├─ get_skill_catalog (MCP)                   │
│    ├─ get_agent_definition (MCP)                │
│    ├─ save_agent_draft (MCP)                    │
│    ├─ publish_agent (MCP)                       │
│    └─ ...                                       │
│                                                 │
│  session memory (跨轮对话)                       │
│  HITL (方案确认)                                │
│  chat_display.todolist (前端渲染)                │
└─────────────────────────────────────────────────┘
         │
         ▼ 调用
┌─────────────────────────────────┐
│  已有基础设施                     │
│  ├─ DraftRepository (MySQL)      │
│  ├─ ui_catalog.json              │
│  ├─ agentdsl/model (schema)      │
│  ├─ rule repo                    │
│  └─ ontology registry            │
└─────────────────────────────────┘
```

---

## 九、实施步骤

### Phase 1：Builder MCP Server（2 天）

1. 新建 `internal/agentbuilder/` 包
2. 实现 MCP tools：schema/catalog/CRUD
3. 注册为内部 MCP server
4. 在 `configs/app.json` 和 `ui_catalog.json` 添加配置

### Phase 2：Builder Agent 定义（0.5 天）

1. 编写 `examples/agent_builder.json`
2. 单节点配置：enable_todo_list + memory + HITL + MCP
3. 编写 system prompt
4. 加入 seed paths

### Phase 3：前端 Builder 页（1-2 天）

1. 新增 `/builder` 路由
2. 左侧对话面板（复用 SSE 对话组件）
3. 右侧工作流预览（复用 canvas 组件，绑定到目标 agent 的 draft）
4. TodoList 已有组件自动渲染

### Phase 4：调试优化（1-2 天）

1. 测试从零创建
2. 测试修改现有 Agent
3. 测试模板克隆
4. 调优 prompt 和 max_tool_rounds

---

## 十、对比之前方案的变化

| 方面 | 之前方案 | 修订方案 |
|------|----------|----------|
| 工作流结构 | 6+ 节点管道 | **单 agent 节点 + MCP 循环** |
| TodoList | 自定义事件 + 前端实现 | **复用已有 todo_write + buildTodoPanel** |
| 多轮对话 | 无 | **session memory** |
| 进度展示 | 按节点状态映射 | **LLM 自己 todo_write** |
| Skill 实现 | 内置 skill handler | **MCP server**（和 ontology-service 同架构） |
| 灵活度 | 固定管道 | **LLM 自由编排工具调用顺序** |

关键简化：利用已有的 todo_write + memory + HITL + MCP 基础设施，Builder 只需要**一个 MCP server + 一个 agent 定义文件**。
