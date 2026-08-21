# 本体、Agent Builder 接口与数据存储说明

本文档按当前代码实现说明 OntoFly 的本体管理、Agent Builder、Agent 管理接口，以及 Agent 与本体相关数据的存储位置。

文档中的地址均为本地默认值。生产环境应使用部署后的域名、HTTPS、平台认证和密钥管理，不要把 API Key、数据库 DSN 或模型密钥写入前端代码、仓库或接口日志。

## 1. 服务与暴露边界

| 服务 | 本地默认地址 | 用途 | 建议暴露范围 |
| --- | --- | --- | --- |
| Agent API | `http://127.0.0.1:8080` | Agent 管理、工作流执行、Builder 对话、本体管理代理 | 对外入口 |
| Ontology Service | `http://127.0.0.1:8081` | 本体摄取、产物读取、规则管理、Ontology MCP | 内网 |
| Builder MCP | `POST /_internal/builder-mcp` | Builder Agent 修改 Agent DSL 时调用的工具集 | 仅服务内部 |

推荐调用拓扑：

```text
Browser / External Client
        |
        v
Agent API :8080
  |-- /agents/*                 Agent 管理与运行
  |-- /runs/*                   HITL 恢复
  |-- /api/ontologies/*         本体管理代理
  |-- /api/rules/*              规则管理代理
  |
  +--> Ontology Service :8081
         |-- /ontologies/*
         |-- /rules/*
         +-- /mcp
```

`/_internal/builder-mcp` 和 Ontology Service 的 `:8081` 端口不应直接暴露到公网。Agent API 的本体代理会移除调用方的 `Authorization`、Cookie、`X-API-Key` 等凭据，再注入内部 Ontology Service API Key。

## 2. 认证

### 2.1 本地模式

Agent API 使用：

```http
X-API-Key: <agent-api-key>
```

Ontology Service 直连使用：

```http
X-API-Key: <ontology-service-api-key>
```

当对应服务配置的 API Key 为空时，处理器不会执行 API Key 校验。生产环境不应依赖这种配置。

### 2.2 AlitaSense 模式

启用 AlitaSense 后，Agent API 由外层 JWT 中间件统一认证，内部 Agent/Workflow 处理器不再检查 `X-API-Key`。

本体代理权限：

| 角色 | 权限 |
| --- | --- |
| `admin` | 本体和规则读写 |
| `user` | 仅 `GET`、`HEAD` |
| 其他角色 | 禁止访问 |

未启用 AlitaSense 的本地模式中，本体代理允许匿名转发，主要用于开发环境。

## 3. Agent 管理接口

以下接口位于 Agent API。

### 3.1 接口列表

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/agents` | 列出 Agent |
| `GET` | `/agents/{agent_id}/draft` | 读取草稿 |
| `POST` / `PUT` | `/agents/{agent_id}/draft` | 保存完整草稿 |
| `POST` | `/agents/{agent_id}/publish` | 发布草稿 |
| `GET` | `/agents/{agent_id}/versions` | 查询发布历史 |
| `POST` | `/agents/{agent_id}/rollback` | 将历史版本复制回草稿 |

### 3.2 保存草稿

```http
POST /agents/customer-query/draft
Content-Type: application/json
X-API-Key: <agent-api-key>
```

```json
{
  "definition": {
    "id": "customer-query",
    "ontology_binding": {
      "ontology_id": "enterprise",
      "version": "1",
      "mapping_ids": []
    },
    "nodes": [
      {
        "id": "start",
        "type": "trigger",
        "trigger_config": {
          "input_variable": "query"
        }
      },
      {
        "id": "finish",
        "type": "end",
        "end_config": {
          "outputs": []
        }
      }
    ],
    "edges": [
      {
        "from": "start",
        "to": "finish"
      }
    ]
  }
}
```

响应：

```json
{
  "definition": {
    "id": "customer-query",
    "ontology_binding": {
      "ontology_id": "enterprise",
      "version": "1"
    },
    "nodes": [],
    "edges": []
  }
}
```

服务端以路径中的 `{agent_id}` 覆盖 `definition.id`。新建 Agent 时必须满足以下任一条件：

- 提供 `ontology_binding`；
- 提供兼容期字段 `ontology_ref`；
- 同时提供 `ontology_file` 和 `mapping_file`。

非 Builder Agent 发布时，当前实现要求存在 `ontology_binding` 或内嵌的 `ontology_file`。

### 3.3 发布与版本

发布：

```http
POST /agents/customer-query/publish
X-API-Key: <agent-api-key>
```

```json
{
  "version": {
    "record_id": "pub_123",
    "agent_id": "customer-query",
    "state": "published",
    "published_at": "2026-08-20T10:00:00Z"
  }
}
```

查询版本：

```http
GET /agents/customer-query/versions
X-API-Key: <agent-api-key>
```

回滚到草稿：

```http
POST /agents/customer-query/rollback
Content-Type: application/json
X-API-Key: <agent-api-key>
```

```json
{
  "record_id": "rec_122"
}
```

回滚不会直接发布，只会用指定历史记录覆盖当前草稿。

## 4. 工作流与 Builder 对外接口

### 4.1 通用运行接口

| 方法 | 路径 | 定义来源 |
| --- | --- | --- |
| `POST` | `/agents/{agent_id}/run` | 最新已发布版本 |
| `POST` | `/agents/{agent_id}/draft/run` | 当前草稿 |
| `POST` | `/agents/{agent_id}/nodes/{node_id}/run` | 已发布版本中的单节点 |
| `POST` | `/agents/{agent_id}/draft/nodes/{node_id}/run` | 草稿中的单节点 |
| `POST` | `/runs/{run_id}/resume` | 恢复 HITL 暂停的运行 |

通用请求体：

```json
{
  "input": {},
  "session_id": "session-id",
  "input_overrides": {}
}
```

`input_overrides` 主要用于单节点调试，在上游节点没有执行时直接提供节点声明的输入变量。

这些接口返回 `text/event-stream`，不能按普通 JSON 响应处理。

### 4.2 Builder 对话

Builder 是 ID 为 `agent-builder` 的普通 Agent。对外调用入口：

```http
POST /agents/agent-builder/run
Content-Type: application/json
Accept: text/event-stream
X-API-Key: <agent-api-key>
```

新建 Agent：

```json
{
  "input": {
    "request": "创建一个查询企业及其分支机构的 Agent",
    "ontology_id": "enterprise",
    "target_agent_id": ""
  },
  "session_id": "builder-session-001"
}
```

修改已有 Agent：

```json
{
  "input": {
    "request": "把回答温度调整为 0.2，并在最终输出中增加来源说明",
    "ontology_id": "enterprise",
    "target_agent_id": "customer-query"
  },
  "session_id": "builder-session-001"
}
```

字段语义：

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `input.request` | 是 | 用户的自然语言需求 |
| `input.ontology_id` | 否 | 新建 Agent 时指定已有本体；修改时应传目标 Agent 当前绑定的本体 |
| `input.target_agent_id` | 否 | 修改已有 Agent 时填写；新建时为空 |
| `session_id` | 建议 | Builder 多轮上下文键；同一会话应持续复用 |

### 4.3 修改已有 Agent 时的本体规则

已有 Agent 的以下字段在 Builder 修改流程中是只读的：

- `ontology_binding`
- `ontology_ref`
- `semantic_bundle_ref`
- `ontology_file`
- `mapping_file`

行为规则：

1. 修改已有 Agent 时默认沿用已有本体绑定。
2. Builder 保存完整草稿时，若请求没有携带原绑定，服务会复制原值。
3. 如果候选草稿尝试新增、删除或替换上述字段，Builder 工具会拒绝。
4. 用户要求修改或替换本体时，本轮不应继续修改 Agent。
5. 新建 Agent 应优先通过 `list_ontologies` 选择已发布本体并写入 `ontology_binding`。

部分 MCP schema 的字段说明把空 `version` 描述为“最新版本”，但当前本体服务和 Agent DSL 校验器实际都会回落到版本 `1`，并没有查询最新版本。调用方应显式填写版本，避免依赖这处不一致。

### 4.4 SSE 事件

每个 SSE 帧格式：

```text
event: text_delta
data: {"type":"text_delta","run_id":"run-...","node_id":"builder","node_type":"agent","status":"streaming","delta":"..."}
```

事件 JSON 可能包含：

| 字段 | 说明 |
| --- | --- |
| `type` | 事件类型 |
| `run_id` | 运行 ID，HITL 恢复时必须保存 |
| `agent_id` | Agent ID |
| `node_id` / `node_type` | 当前节点 |
| `status` | 生命周期状态 |
| `timestamp` | UTC 时间 |
| `input` / `output` / `process` | 节点输入、输出和过程信息 |
| `error` | 失败原因 |
| `duration_ms` | 节点耗时 |
| `delta` | 流式文本或思考增量 |
| `todos` | Builder TodoList 的完整快照 |

当前事件类型包括：

- 默认节点事件 `node`
- `text_delta`
- `text_reset`
- `think_delta`
- `todo_update`

当前状态包括：

- `started`
- `completed`
- `failed`
- `waiting_human`
- `streaming`

`think_delta` 是瞬时事件，不写入 trace。客户端应增量拼接，不要把每个增量当成一条独立消息。

### 4.5 HITL 确认与恢复

Builder 在首次保存草稿前通过 HITL 请求用户确认。收到 `status=waiting_human` 后，客户端应：

1. 保存 `run_id`、提示内容和选项；
2. 保持当前 Builder `session_id`；
3. 展示确认、调整输入和停止操作；
4. 用户提交后调用恢复接口。

```http
POST /runs/{run_id}/resume
Content-Type: application/json
Accept: text/event-stream
X-API-Key: <agent-api-key>
```

纯文本确认：

```json
{
  "human_input": "确认，按这个方案保存"
}
```

结构化选项：

```json
{
  "human_input": "",
  "option": {
    "id": "confirm",
    "label": "确认",
    "value": true,
    "allow_text_input": false
  }
}
```

恢复接口仍返回 SSE。运行完成后，服务会删除对应的 HITL 快照。

### 4.6 停止与刷新恢复

HTTP 客户端可通过取消请求连接停止接收当前 SSE，例如浏览器使用 `AbortController`。这属于客户端取消，不等价于服务端持久化的“取消运行”状态。

当前前端持久化：

| 场景 | localStorage key | 内容 |
| --- | --- | --- |
| Builder 独立页 | `ontoagent.builder.session` | `sessionID`、消息、待恢复 `runID` |
| 编辑器需求模式 | `ontoagent.requirement.session` | 目标 Agent、会话、运行 ID、消息、看门狗时间 |

编辑器需求模式的默认看门狗是 10 分钟。页面刷新后可恢复对话 UI 和编辑锁定状态，但后端会话消息、HITL 快照是否仍存在取决于对应持久化配置。

## 5. Builder MCP 内部接口

接口：

```http
POST /_internal/builder-mcp
Content-Type: application/json
X-API-Key: <agent-api-key>
```

该接口仅供 `agent-builder` 的 MCP 客户端调用，不是面向普通前端或第三方系统的 Builder API。

协议：

- JSON-RPC `2.0`
- MCP protocol version `2024-11-05`
- 请求体最大 8 MiB
- 支持 `initialize`、`ping`、`tools/list`、`tools/call`
- 工具业务错误返回 HTTP 200，并在 `result.isError=true` 中表达
- JSON-RPC 协议错误也返回 HTTP 200，并使用 `error` 字段

工具列表：

| 工具 | 用途 |
| --- | --- |
| `get_workflow_schema` | 获取 Agent DSL 节点类型、图约束和最小示例 |
| `get_skill_catalog` | 获取可用 Skill、MCP Server 和工具绑定信息 |
| `list_agents` | 列出 Agent |
| `get_agent_definition` | 读取完整草稿 |
| `get_agent_node` | 读取单个草稿节点 |
| `update_agent_node` | 递归合并单节点补丁，禁止修改节点 `id` 和 `type` |
| `save_agent_draft` | 保存完整草稿并检查是否可运行、可发布 |
| `publish_agent` | 发布已验证草稿 |
| `clone_agent` | 深拷贝现有草稿到新 Agent ID |
| `list_ontologies` | 列出新 Agent 可绑定的本体 |
| `list_rules` | 列出规则，可按 `ontology_id` 过滤 |
| `create_rule` | 创建本体业务规则 |

`tools/call` 示例：

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/call",
  "params": {
    "name": "get_agent_node",
    "arguments": {
      "agent_id": "customer-query",
      "node_id": "answer"
    }
  }
}
```

成功结果中的工具数据被编码在 `result.content[0].text` 字符串中：

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "{\"agent_id\":\"customer-query\",\"node\":{}}"
      }
    ],
    "isError": false
  }
}
```

## 6. 本体管理对外接口

推荐通过 Agent API 代理访问：

```text
http://127.0.0.1:8080/api
```

直连 Ontology Service 时去掉 `/api` 前缀并使用内部 API Key。

内部服务另提供：

| 方法 | 内部路径 | 说明 |
| --- | --- | --- |
| `GET` | `/health` | 本体服务及产物存储健康检查 |
| `POST` | `/mcp` | Ontology MCP JSON-RPC 入口 |

### 6.1 接口列表

| 方法 | 对外路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/ontologies` | 列出本体 |
| `GET` | `/api/ontologies?ontology_id=...` | 按查询参数读取本体 |
| `GET` | `/api/ontologies/{ontology_id}` | 按路径读取本体 |
| `POST` | `/api/ontologies/ingest` | 摄取一个本体和 R2RML 映射 |
| `GET` | `/api/ontologies/artifacts?ontology_id=...` | 读取可信产物 |
| `GET` | `/api/ontologies/{ontology_id}/artifacts` | 读取可信产物 |
| `GET` | `/api/ontologies/capabilities?ontology_id=...` | 读取能力目录 |
| `GET` | `/api/ontologies/{ontology_id}/capabilities` | 读取能力目录 |

通用查询参数：

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `namespace` | `default` | 本体命名空间 |
| `version` | `1` | 本体版本 |
| `ontology_id` | 无 | 查询参数形式的本体 ID |
| `apply_rules` | `false` | 能力接口是否返回规则增强后的只读预览 |

`apply_rules=true` 不会修改已保存的 `capabilities.json`，也不会写回本体注册表。

### 6.2 摄取本体

```http
POST /api/ontologies/ingest
Content-Type: application/json
```

```json
{
  "namespace": "default",
  "ontology_id": "enterprise",
  "version": "1",
  "title": "Enterprise",
  "description": "企业与分支机构本体",
  "ontology_type": "uploaded",
  "ontology": {
    "file_name": "ontology.ttl",
    "media_type": "text/turtle",
    "content": "<Turtle content>",
    "sha256": ""
  },
  "mapping": {
    "file_name": "mapping.ttl",
    "media_type": "text/turtle",
    "content": "<R2RML Turtle content>",
    "sha256": ""
  }
}
```

限制与默认值：

- HTTP 请求体最大 42 MiB；
- `ontology` 和 `mapping` 每个文件最大 20 MiB；
- `namespace` 默认 `default`；
- `version` 默认 `1`；
- `ontology_type` 默认 `uploaded`；
- 同一 `(namespace, ontology_id, version)` 已存在且状态不是 `failed` 时返回 `409 Conflict`；
- 成功返回 `201 Created`。

摄取是同步过程，依次写入注册信息、图、向量和可信产物。失败时注册记录状态会变为 `failed`，并记录错误。

### 6.3 本体记录

本体查询响应包裹在 `ontology` 或 `ontologies` 字段中。主要字段：

```json
{
  "ontology": {
    "namespace": "default",
    "ontology_id": "enterprise",
    "uri": "http://example.com/enterprise",
    "version": "1",
    "title": "Enterprise",
    "description": "",
    "ontology_type": "uploaded",
    "status": "published",
    "parse_status": "ok",
    "graph_uri": "http://ontofly.dev/graphs/default/enterprise/1",
    "embedding_index": "ontofly-ontology-embeddings",
    "embedding_model_id": "<embedding-model>",
    "class_count": 10,
    "mapped_class_count": 8,
    "property_count": 20,
    "axiom_count": 40,
    "embedding_count": 30,
    "capability_count": 8,
    "mapping_binding_count": 20,
    "query_path_count": 6,
    "ontology_file_name": "ontology.ttl",
    "ontology_sha256": "<sha256>",
    "mapping_file_name": "mapping.ttl",
    "mapping_sha256": "<sha256>",
    "capability_sha256": "<sha256>",
    "artifact_path": "<server-side-path>",
    "created_at": "2026-08-20T10:00:00Z",
    "updated_at": "2026-08-20T10:00:00Z"
  }
}
```

状态值：

- `ingesting`
- `published`
- `failed`

### 6.4 可信产物与能力目录

产物响应：

```json
{
  "artifacts": {
    "namespace": "default",
    "ontology_id": "enterprise",
    "version": "1",
    "ontology": {},
    "mapping": {},
    "capabilities": {}
  }
}
```

`capabilities` 是服务端从本体和 R2RML 映射编译出的确定性查询面，包含：

- `terms`
- `mappings`
- `query_paths`
- `capabilities`
- `applied_rules`

运行时应优先消费能力目录，而不是让模型直接从原始 Turtle 猜测可查询字段和关系。

## 7. 业务规则接口

对外使用 `/api/rules`，直连内部服务时使用 `/rules`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/rules` | 列出规则 |
| `POST` | `/api/rules` | 创建规则 |
| `GET` | `/api/rules/{id}` | 读取规则 |
| `PUT` | `/api/rules/{id}` | 覆盖规则 |
| `DELETE` | `/api/rules/{id}` | 删除规则 |
| `POST` | `/api/rules/{id}/toggle` | 切换启用状态 |
| `POST` | `/api/rules/preview` | 预览临时规则对能力目录的影响，不持久化 |

规则示例：

```json
{
  "name": "隐藏薪资字段",
  "description": "普通查询不得访问薪资",
  "type": "hide_projection",
  "status": "active",
  "priority": 100,
  "ontology_id": "enterprise",
  "target_iris": [
    "http://example.com/enterprise#salary"
  ],
  "target_ids": [],
  "config": {}
}
```

支持的规则类型：

- `hide_capability`
- `hide_projection`
- `hide_path`
- `reject_path`
- `forbid_filter`
- `inject_filter`
- `add_projection`
- `add_path`
- `override_constraint`
- `allow_path`

状态：

- `active`
- `inactive`

规则通过 `ontology_id` 与本体建立逻辑关联，当前仓储层没有数据库外键约束。

## 8. Ontology MCP 内部接口

内部接口：

```http
POST http://127.0.0.1:8081/mcp
Content-Type: application/json
X-API-Key: <ontology-service-api-key>
```

协议与 Builder MCP 相同，当前工具：

| 工具 | 主要参数 | 用途 |
| --- | --- | --- |
| `get_query_context` | `ontology_id`、`mapping_ids`、`question`，可选 `version` | 根据自然语言问题返回相关能力、术语和路径 |
| `search_ontology` | `ontology_id`、`mapping_ids`、`keywords`，可选 `version`、`kind`、`limit` | 定向检索能力、术语或路径 |
| `get_capability_detail` | `ontology_id`、`mapping_ids`、`capability_id`，可选 `version` | 获取一个能力的完整投影、路径和约束 |
| `validate_sparql` | `ontology_id`、`mapping_ids`、`sparql`、`capability_id`，可选 `version` | 按能力白名单和业务规则校验 SPARQL |
| `execute_sparql` | `ontology_id`、`sparql` | 重新执行安全校验后通过 Ontop 执行只读查询 |

Agent 的 `ontology_binding` 会在运行时为声明了同名参数的 MCP 工具注入 `ontology_id`、`version` 和 `mapping_ids` 默认值。

## 9. 错误与状态码

普通 HTTP 接口使用：

| 状态码 | 含义 |
| --- | --- |
| `200` | 查询、更新、发布、恢复请求已接受 |
| `201` | 本体或规则创建成功 |
| `204` | 删除成功或 CORS 预检 |
| `400` | JSON、参数、DSL、本体或运行状态错误 |
| `401` | API Key/JWT 未认证 |
| `403` | 角色权限不足 |
| `404` | 资源或路径不存在 |
| `405` | 方法不允许 |
| `409` | 同版本本体已存在 |
| `413` | 请求超过处理器限制 |
| `415` | MCP Content-Type 不是 `application/json` |
| `502` | 本体代理无法连接 Ontology Service |

普通错误响应：

```json
{
  "error": "error message"
}
```

工作流启动成功后，节点失败通过 SSE 的 `status=failed` 和 `error` 字段报告。

## 10. Agent 与本体的数据关系

```text
ontofly_agent_definitions.dsl_content
        |
        | ontology_binding.ontology_id + version
        v
ontofly_ontology_registry
        |
        | logical ontology_id
        +----------------------> ontofly_business_rules
        |
        +--> artifact directory
        +--> named graph store
        +--> vector store / OpenSearch
        +--> Ontop query endpoint
```

关键点：

- Agent 与本体的绑定保存在 Agent DSL JSON 内，不是独立关系表。
- `ontology_binding` 没有数据库外键。
- Agent DSL 服务会在保存和发布时通过本体注册仓储检查绑定的本体是否存在且已发布。
- 规则只保存 `ontology_id`，不保存 namespace/version，当前是跨版本逻辑规则。
- 本体注册表只保存元数据和外部产物位置，不保存完整图和全部向量。

## 11. MySQL 存储

配置 `ONTOAGENT_MYSQL_DSN` 后，以下数据切换到 MySQL：

- Agent 定义；
- 本体注册表；
- 业务规则。

当前仓储代码没有为这三个表执行 `CREATE TABLE`。Agent 仓储的 `Migrate()` 只执行 seed 数据写入，因此部署前必须先建表。

以下 DDL 是与当前查询字段兼容的推荐基线，不代表项目已经内置迁移。

### 11.1 `ontofly_agent_definitions`

用途：保存 Agent 草稿、当前发布版本和历史版本。

```sql
CREATE TABLE ontofly_agent_definitions (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  agent_id VARCHAR(191) NOT NULL,
  state VARCHAR(32) NOT NULL,
  dsl_content JSON NOT NULL,
  published_at DATETIME(6) NULL,
  archived_at DATETIME(6) NULL,
  PRIMARY KEY (id),
  KEY idx_agent_definitions_agent_state (agent_id, state),
  KEY idx_agent_definitions_agent_published (agent_id, published_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
```

字段：

| 字段 | 说明 |
| --- | --- |
| `id` | 数据库记录 ID；版本接口转换为 `rec_{id}` |
| `agent_id` | 稳定 Agent ID |
| `state` | `draft`、`published`、`archived` |
| `dsl_content` | 完整 AgentDefinition JSON |
| `published_at` | 发布版本时间 |
| `archived_at` | 被后续版本替换的时间 |

生命周期：

1. 每个 Agent 预期只有一条可编辑 `draft`。
2. 运行已发布 Agent 时读取 `published_at` 最新的 `published` 记录。
3. 发布时先把当前 `published` 改为 `archived`，再插入新的 `published`。
4. 历史版本就是 `archived` 记录。
5. 回滚把指定历史记录的 `dsl_content` 复制回 `draft`。

表中不单独存储 `ontology_binding`，它位于 `dsl_content`：

```json
{
  "ontology_binding": {
    "ontology_id": "enterprise",
    "version": "1",
    "mapping_ids": []
  }
}
```

当前代码依赖应用逻辑维持“单草稿、单当前发布版本”，DDL 没有部分唯一索引保证该不变量。

### 11.2 `ontofly_ontology_registry`

用途：保存本体每个版本的注册状态、统计信息和产物位置。

```sql
CREATE TABLE ontofly_ontology_registry (
  namespace VARCHAR(191) NOT NULL,
  ontology_id VARCHAR(191) NOT NULL,
  version VARCHAR(64) NOT NULL,
  title VARCHAR(255) NOT NULL,
  ontology_type VARCHAR(64) NOT NULL,
  status VARCHAR(32) NOT NULL,
  parse_status VARCHAR(32) NOT NULL,
  graph_uri TEXT NULL,
  metadata JSON NOT NULL,
  file_metadata JSON NOT NULL,
  artifact_path TEXT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  PRIMARY KEY (namespace, ontology_id, version),
  KEY idx_ontology_registry_created (created_at),
  KEY idx_ontology_registry_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
```

复合主键：

```text
(namespace, ontology_id, version)
```

`metadata` JSON 保存：

- 类、属性、公理、映射、路径、能力和向量数量；
- 向量索引与 embedding model ID；
- 能力目录 SHA-256；
- 摄取失败信息。

`file_metadata` JSON 保存：

- 上传文件名；
- 原始和清洗后本体 SHA-256；
- 映射文件名与 SHA-256。

当前实现缺口：`model.Record` 中的 `uri` 和 `description` 没有写入 MySQL 查询使用的列或 JSON。使用 MySQL 后，这两个字段在服务重启、重新读取时会丢失；如业务依赖它们，应先扩展表结构和仓储查询。

### 11.3 `ontofly_business_rules`

用途：保存叠加到本体能力目录上的业务规则。

```sql
CREATE TABLE ontofly_business_rules (
  id VARCHAR(191) NOT NULL,
  name VARCHAR(255) NOT NULL,
  description TEXT NULL,
  type VARCHAR(64) NOT NULL,
  status VARCHAR(32) NOT NULL,
  priority INT NOT NULL DEFAULT 0,
  ontology_id VARCHAR(191) NOT NULL DEFAULT '',
  target_iris JSON NOT NULL,
  target_ids JSON NOT NULL,
  config JSON NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_business_rules_status_priority (status, priority),
  KEY idx_business_rules_ontology (ontology_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
```

逻辑关系：

```text
ontofly_business_rules.ontology_id
    -> ontofly_ontology_registry.ontology_id
```

当前没有外键，且规则不区分 namespace/version。

当前实现缺口：直接调用 `POST /rules` 时，HTTP Handler 会清空调用方传入的 `id`，但 MySQL Repository 不会像文件仓储一样自动生成 ID 和时间戳。Builder 的 `create_rule` 会生成这些值，因此 Builder 路径可用；MySQL 下直接 HTTP 创建规则需要先修复 Handler/Repository 的 ID 与时间戳生成逻辑。

## 12. PostgreSQL 会话存储

配置 `ONTOAGENT_POSTGRES_DSN` 后，服务自动迁移以下表。

### 12.1 `session_messages`

```sql
CREATE TABLE IF NOT EXISTS session_messages (
  id BIGSERIAL PRIMARY KEY,
  session_id TEXT NOT NULL,
  role TEXT NOT NULL,
  content TEXT NOT NULL,
  tool_calls TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_session_messages_session_created
  ON session_messages(session_id, created_at, id);
```

Builder 只在 Agent 节点启用 memory 时通过 `session_id` 使用该表保存多轮消息。

### 12.2 `chat_variables`

```sql
CREATE TABLE IF NOT EXISTS chat_variables (
  session_id TEXT NOT NULL,
  name TEXT NOT NULL,
  value JSONB NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (session_id, name)
);
```

该表保存工作流声明的会话变量，采用最后写入覆盖。

Builder 没有专用数据库表：

- Builder 自身定义存于 Agent 定义仓储；
- 对话消息复用 `session_messages`；
- 会话变量复用 `chat_variables`；
- HITL 快照当前仍是本地 JSON 文件；
- 前端对话与编辑锁状态在浏览器 localStorage。

## 13. 无数据库时的文件存储

未配置 MySQL/PostgreSQL 时的默认路径：

| 数据 | 默认位置 |
| --- | --- |
| Agent 定义 | `/tmp/ontofly-agent-definitions.json` |
| 会话消息 | `/tmp/ontofly-session-messages.jsonl` |
| 会话变量 | `/tmp/ontofly-chat-variables.jsonl` |
| HITL 快照 | `/tmp/ontofly-run-snapshots.json` |
| 本体注册表 | `/tmp/ontofly-ontology-registry.json` |
| 本体可信产物 | `/tmp/ontofly-ontology-artifacts` |
| 本地图存储 | `/tmp/ontofly-ontology-graphs` |
| 本地向量存储 | `/tmp/ontofly-ontology-vectors.json` |
| 业务规则 | `/tmp/ontofly-rules/{rule_id}.json` |

每个本体版本的可信产物目录：

```text
<artifact-root>/<namespace>/<ontology_id>/<version>/
  ontology.ttl
  mapping.ttl
  capabilities.json
  manifest.json
```

本地 `/tmp` 目录通常不适合作为生产持久卷。容器部署必须挂载持久化存储或启用外部数据库、图存储和向量存储。

## 14. 图、向量、Embedding 与 Ontop

本体注册表不是完整本体数据仓库：

| 数据 | 本地实现 | 外部实现开关 |
| --- | --- | --- |
| RDF named graph | 文件目录 | `ONTOLOGY_GRAPH_STORE_ENDPOINT` |
| 向量文档 | JSON 文件 | `ONTOLOGY_OPENSEARCH_ENDPOINT` |
| Embedding | 本地确定性 HashEmbedder | `ONTOLOGY_EMBEDDING_ENDPOINT` |
| SPARQL 执行 | 无本地执行器 | Ontop `base_url` / `ONTOP_BASE_URL` |

外部服务凭据分别通过 Token、用户名/密码或 API Key 环境变量注入。不要把这些值放入本体记录、Agent DSL 或 Builder 对话。

## 15. 关键配置

| 环境变量 | 作用 |
| --- | --- |
| `ONTOAGENT_API_KEY` | Agent API Key |
| `ONTOAGENT_MYSQL_DSN` | Agent、本体注册表、规则的 MySQL |
| `ONTOAGENT_POSTGRES_DSN` | 会话消息与会话变量的 PostgreSQL |
| `ONTOAGENT_DEFINITION_STORE_PATH` | 文件型 Agent 定义路径 |
| `ONTOAGENT_SESSION_STORE_PATH` | 文件型会话消息路径 |
| `ONTOAGENT_SNAPSHOT_STORE_PATH` | HITL 快照路径 |
| `ONTOLOGY_SERVICE_BASE_URL` | Agent API 代理连接的 Ontology Service 地址 |
| `ONTOLOGY_SERVICE_API_KEY` | Ontology Service 内部 API Key |
| `ONTOLOGY_REGISTRY_STORE_PATH` | 文件型本体注册表路径 |
| `ONTOLOGY_ARTIFACT_STORE_PATH` | 本体可信产物目录 |
| `ONTOLOGY_RULE_STORE_PATH` | 文件型规则目录 |
| `ONTOLOGY_GRAPH_STORE_PATH` | 本地图目录 |
| `ONTOLOGY_VECTOR_STORE_PATH` | 本地向量文件 |
| `ONTOLOGY_GRAPH_STORE_ENDPOINT` | 外部 Graph Store endpoint |
| `ONTOLOGY_OPENSEARCH_ENDPOINT` | OpenSearch endpoint |
| `ONTOLOGY_EMBEDDING_ENDPOINT` | Embedding endpoint |
| `ONTOP_BASE_URL` | Ontop 服务地址 |

## 16. 当前实现注意事项

1. MySQL 三张业务表需要部署方预先建表，当前没有内置建表迁移。
2. MySQL 本体仓储未持久化 `Record.URI` 和 `Record.Description`。
3. MySQL 下直接 HTTP 创建规则的 ID/时间戳生成存在缺口。
4. Agent 与本体、规则与本体均为逻辑关联，没有数据库外键。
5. 已有 Agent 的本体相关字段在 Builder 修改流程中不可变。
6. HITL 快照当前只写本地 JSON，不会随 PostgreSQL 配置迁移。
7. 前端“停止”主要取消当前 SSE 请求，不是完整的服务端运行取消协议。
8. `artifact_path` 是服务端文件系统路径，对外响应时应评估是否需要脱敏。
