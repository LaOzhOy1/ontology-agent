# 多租户持久化生产实施计划

> 日期：2026-08-21
> 状态：Round 0-6 完成；Round 7 代码与清单完成，等待发布窗口上线验收
> 关联设计：`docs/multi-tenant-persistence-design.md`

## 1. 目标与执行原则

本计划将多租户隔离、Agent/Builder 对话持久化和运行态数据治理拆成可独立验收的实施轮次。每轮必须完成代码、迁移、自动化测试、人工验证和回滚演练后才能进入下一轮。

生产目标：

1. 用户只能访问本组织内被授权的 Agent，以及自己的 Chat、Builder Thread 和运行数据。
2. 组织管理员只能管理本组织资源，不能访问其他组织。
3. 平台级系统 Agent 只能由 `platform_admin` 管理，普通组织管理员只能使用已发布版本。
4. Agent、Chat、Thread、Run、HITL Snapshot、Session Memory、Chat Variables 和 Trace 均可追溯到组织和用户。
5. 所有写接口支持幂等、防并发重复执行和服务端权限校验。
6. 生产环境不依赖本地文件保存业务数据，支持 API 多副本部署。
7. 数据库变更可前向兼容、可灰度、可验证，回滚应用时不丢失新数据。

执行规则：

- 每轮只在上一轮验收通过后开始。
- 先做 additive migration，再切换读写路径，最后清理旧字段和旧接口。
- 权限必须在 service 层执行；handler 校验只负责快速拒绝，repository 查询必须再次带租户条件。
- 所有“未找到”和“无权限”对普通用户统一返回 `404`，避免资源枚举。
- `user_id`、`organization_id`、角色和原始 JWT 只能来自认证 context，禁止从请求 body/query 接收。
- 每轮新增的 Make 目标和测试脚本必须纳入 `make check` 或独立的 CI gate。

## 2. 已定架构决策

### 2.1 身份和管理边界

| 身份 | 范围 | 权限 |
| --- | --- | --- |
| `user` | 当前组织 | 自己的 Agent、Chat、Builder Thread 和 Run |
| `admin` | 当前组织 | 本组织全部用户资源；不能修改 global system Agent |
| `platform_admin` | 全局 | system Agent、Builder 模板和跨组织运维查询 |

需要同步修改 JWT claim 校验，使角色支持 `platform_admin`。如果上游 SSO 暂时不能签发该角色，则 system 管理 API 默认关闭，只允许配置的服务账号执行迁移和 seed；不能用任意组织的 `admin` 代替。

### 2.2 Agent 标识

现有 `agent_id` 同时承担业务名称和数据库定位，不适合多租户。生产模型拆分为：

- `agent_uid`：服务端生成的 UUID，全局唯一，作为 API、Chat 和 Run 的稳定引用。
- `agent_key`：用户可读标识，在 `scope_key` 内唯一。
- `scope_key`：system Agent 固定为 `system`；用户 Agent 为 `org:{organization_id}:user:{owner_id}`。

兼容期：

- 现有 `/agents/{agent_id}` 继续工作，但只用于迁移后的唯一 alias。
- 新前端和新 API 一律使用 `agent_uid`。
- system key，例如 `agent-builder`，加入保留字列表，用户不能创建同名 Agent。

### 2.3 数据库职责

MySQL 保存生产业务权威数据：

- Agent 资源和定义版本
- Chat、Builder Thread 和可见消息
- Run 状态和 HITL Snapshot
- 审计日志和幂等请求记录

现有 PostgreSQL `session_messages`、`chat_variables` 可在兼容期继续使用，但必须增加组织、用户和 Chat/Thread 归属。最终是否迁入 MySQL 不影响 API 合约。

生产环境禁止回退到文件仓储。文件仓储仅保留给单用户本地开发和单元测试，启动时若 `ALITASENSE_ENABLED=true` 且生产仓储未配置，进程必须失败。

### 2.4 对话和运行职责

- `chat_messages` / `builder_turns` 是用户可见记录的权威来源。
- `session_messages` 是 workflow engine 的裁剪上下文，不直接暴露给浏览器。
- Chat/Builder service 只向 workflow 传当前 input 和服务端生成的 `session_id`，不重复注入完整历史。
- 每次发送创建一个 `conversation_run`，负责 `queued/running/waiting_human/completed/failed/interrupted` 状态。
- 同一 Chat/Thread 默认只允许一个非终态 Run。
- `client_request_id` 用于消息发送幂等；同一用户、同一会话、同一 ID 只能产生一次 Run。

## 3. 目标数据模型

### 3.1 Agent 资源

新增 `ontofly_agents`：

```text
id, agent_uid, agent_key, scope_key,
owner_type, owner_id, organization_id,
status, created_by, created_at, updated_at, deleted_at,
lock_version
```

关键约束：

- `UNIQUE(agent_uid)`
- `UNIQUE(scope_key, agent_key)`
- system 记录必须满足 `owner_id=''`、`organization_id=''`
- user 记录必须有 `owner_id` 和 `organization_id`

改造 `ontofly_agent_definitions`：

- 新增 `agent_uid`
- owner 不再复制到每个版本，由 `ontofly_agents` 统一管理
- 所有 draft/publish/version 查询通过 `agent_uid` 关联资源表
- 使用事务和行锁保证每个 Agent 只有一个 draft 和一个 current published

### 3.2 对话

`chats` 和 `builder_threads` 均增加：

```text
organization_id, user_id, status,
last_run_id, last_message_at,
created_at, updated_at, archived_at, lock_version
```

`chats.agent_uid`、`builder_threads.target_agent_uid` 引用 `ontofly_agents.agent_uid`。

`chat_messages` 和 `builder_turns` 增加：

```text
message_uid/turn_uid, run_id, status,
content, metadata, error_code, error_message,
created_at, updated_at
```

索引至少包括：

- `(organization_id, user_id, status, updated_at, id)`
- `(chat_id/thread_id, created_at, id)`
- `(run_id)`

消息分页使用 `(created_at, id)` cursor，禁止无上限加载全部消息。

### 3.3 Run、HITL 和幂等

新增 `conversation_runs`：

```text
run_id, conversation_type, conversation_id,
organization_id, user_id, agent_uid,
status, client_request_id,
definition_record_id, session_id,
started_at, completed_at, error_code, error_message,
created_at, updated_at
```

关键约束：

- `UNIQUE(organization_id, user_id, conversation_id, client_request_id)`
- 一个会话只能有一个非终态 Run，由事务锁或数据库租约保证
- Run 保存实际使用的 `definition_record_id`，Resume 不读取后来发布的新版本

新增 `run_snapshots`：

```text
run_id, organization_id, user_id,
snapshot_json, expires_at, created_at, updated_at
```

新增 `audit_events`：

```text
event_id, organization_id, actor_user_id, actor_role,
action, resource_type, resource_id,
result, request_id, metadata, created_at
```

审计 metadata 禁止写入 JWT、完整对话正文、模型密钥和工具凭证。

## 4. API 目标合约

用户接口：

```text
POST   /chats
GET    /chats?status=&cursor=&limit=
GET    /chats/{chat_id}
GET    /chats/{chat_id}/messages?before=&limit=
POST   /chats/{chat_id}/messages
POST   /chats/{chat_id}/runs/{run_id}/resume
DELETE /chats/{chat_id}

POST   /builder/threads
GET    /builder/threads?status=&cursor=&limit=
GET    /builder/threads/{thread_id}
GET    /builder/threads/{thread_id}/turns?before=&limit=
POST   /builder/threads/{thread_id}/messages
POST   /builder/threads/{thread_id}/runs/{run_id}/resume
DELETE /builder/threads/{thread_id}
```

`POST .../messages` 必须接收：

```json
{
  "content": "用户消息",
  "client_request_id": "前端生成的 UUID",
  "variables": {}
}
```

首个 SSE 事件必须包含：

```json
{
  "type": "run_started",
  "run_id": "...",
  "message_id": "...",
  "conversation_id": "..."
}
```

终态 SSE 事件必须是 `run_completed`、`run_failed`、`run_interrupted` 或 `run_waiting_human` 之一。客户端断开不等于 Run 成功。

管理接口：

```text
GET /admin/organizations/{organization_id}/agents
GET /admin/organizations/{organization_id}/chats
GET /admin/organizations/{organization_id}/builder/threads
GET /admin/audit-events

GET  /platform/system-agents/{agent_key}
PUT  /platform/system-agents/{agent_key}/draft
POST /platform/system-agents/{agent_key}/publish
```

组织管理员只能把 path 中的 `organization_id` 设为自己的组织。跨组织接口仅 `platform_admin` 可用。

## 5. 分轮实施计划

### Round 0：合约冻结和测试基建

目标：先建立后续所有轮次共同依赖的身份、错误、迁移和测试约定，不改变线上业务行为。

实施状态（2026-08-21）：

- 已完成 `internal/tenancy`、`platform_admin` 认证、request ID 和新 API 错误 envelope。
- 已完成 MySQL/PostgreSQL 版本化 migration runner、checksum、dirty 检测和数据库锁。
- 已完成 `cmd/migrate`、容器 migration binary、Make 验收入口和 integration test tag。
- `make check` 已通过：全部 Go 测试、153 个前端测试和 `go vet`。
- MySQL 环境验收已完成：`dev-109/ido-mysql`，数据库 `alita_agent`。
- 发现集群已有其他框架使用的 `schema_migrations` 后，runner 改用专属表 `ontofly_schema_migrations`，未修改原表。
- `migrate up` 连续执行两次均返回 `000001 applied round0 baseline`；独立 status 和 integration test 通过。
- 数据库核对结果：1 条 migration、`version=1`、`dirty=0`。
- 当前未提供 PostgreSQL 测试 DSN；Round 0 的 MySQL 生产主数据门禁已通过，PostgreSQL baseline 验收保留为运行态数据改造前置门禁。

实施步骤：

1. 新增 `internal/tenancy`：
   - `AccessScope`
   - `ScopeFromContext`
   - `RequireUser`、`RequireOrgAdmin`、`RequirePlatformAdmin`
   - `ErrNotFound`、`ErrConflict`、`ErrForbidden`
2. JWT claims 支持 `platform_admin`，增加非法角色、无组织用户和过期身份测试。
3. 引入版本化 SQL migration 目录：
   - `migrations/mysql`
   - `migrations/postgres`
   - `ontofly_schema_migrations` 版本表（使用应用专属表名，避免与集群已有迁移框架冲突）
   - 独立 `cmd/migrate`，API 进程不自动执行破坏性迁移
4. 新增真实数据库集成测试入口：
   - `make test-integration`
   - `make migrate-up`
   - `make migrate-status`
5. 建立双租户测试 fixture：
   - `org-a/user-a`
   - `org-b/user-b`
   - `org-a/admin-a`
   - `platform-admin`
6. 固化 API 错误结构和 request ID：

```json
{"error":{"code":"not_found","message":"resource not found","request_id":"..."}}
```

多步验收：

1. `make check` 全部通过。
2. 对空数据库执行两次 `make migrate-up`，第二次不得产生变化或错误。
3. 执行 migration status，确认 MySQL/PostgreSQL 版本一致且无 dirty 状态。
4. 运行 tenancy/auth 测试，覆盖 user、admin、platform_admin 和非法组合。
5. 启动当前 API，验证原有 `/agents`、run 和 Builder 行为没有变化。

验收出口：

- migration 可以重复执行。
- 所有后续 service 都能只依赖 `tenancy.AccessScope`，不直接解析 JWT。
- CI 已具备真实数据库测试能力。

回滚：

- 本轮只有 additive 基建，可以回滚应用；数据库 migration 表保留。

预估：2 人天。

### Round 1：Agent 资源模型和权限闭环

目标：先解决 Agent 的租户定位，使后续 Chat 和 Builder 不再依赖裸 `agent_id`。

实施状态（2026-08-21）：

- 已完成 MySQL migration `000002_agent_tenancy_resources`：
  - 新增 `ontofly_agents` 和 `audit_events`
  - `ontofly_agent_definitions` 增加可空 `agent_uid` 和索引
  - `agent-builder`、`default-data-query-agent` 迁移为 system 资源
- 已完成 `cmd/migrate-agent-tenancy`：
  - 默认 dry-run
  - 支持显式 owner mapping 和 `-apply`
  - 重复 draft/current published、未映射 Agent、重复 scoped key 会阻断执行
- `dev-109/alita_agent` dry-run 与 apply 均通过：2 个 system Agent，0 unresolved，0 conflicts。
- 已完成 MySQL repository scope ACL：
  - user 只能管理自己的 Agent
  - admin 可管理本组织用户 Agent，不能修改 system Agent
  - platform_admin 可管理 system Agent
  - runtime 可读取可见的 published definition
- 旧路由同时接受 `agent_uid` 和兼容 `agent_key`；key 在管理员范围内不唯一时返回 `409`，不猜测目标。
- 已完成 `POST /agents` 创建和 `DELETE /agents/{agent_uid|agent_key}` 归档。
- publish 使用 Agent resource 行锁串行化；真实 MySQL 并发测试确认最终只有一个 current published。
- create、update draft、publish、rollback、archive 在同一事务内写审计事件，不保存 DSL、JWT 或 metadata 正文。
- Builder MCP 内部调用已同步传播 bearer，使外层 JWT 中间件可以恢复完整 tenancy scope。
- 已完成 `/platform/system-agents/{agent_key}`、`/draft`、`/publish` 专用路由：
  - handler 和 service 仅接受 `platform_admin`
  - repository 强制限定 `owner_type=system` 和 `scope_key=system`
  - 同 key 用户 Agent 不会被平台路由误选
- 已完成 handler 权限矩阵测试，固化 403/404/409 和 request ID error envelope。
- 已完成真实签名 JWT + JWKS + HTTP MCP + Builder tool 越权测试；user-a 修改 user-b Agent 被拒绝且无写入。
- 修复 MySQL no-op update 的 `RowsAffected=0` 兼容问题，避免内容未变化时误插入第二条 draft。
- 修复通过 `agent_uid` 更新时 DSL `id` 被改写为 UUID 的问题；持久化内容始终使用 canonical `agent_key`。
- `make check` 通过：全部 Go 测试、153 个前端测试和 `go vet`。
- `make test-integration` 通过：migration 幂等测试及 Agent 双租户/并发 publish 测试。

验收结论：Round 1 完成。

- 旧 key 路由仅作为兼容定位入口，repository 会先解析资源并执行 scope ACL；key 不再作为授权依据。
- 管理员范围内 key 不唯一时返回 `409`，不会猜测目标。
- 前端切换 `agent_uid` 后，在 Round 5 灰度阶段关闭旧 key 写入，不提前破坏现有编辑器。

实施步骤：

1. 创建 `ontofly_agents`，为现有定义回填 `agent_uid`。
2. seed Agent 迁移为 system 资源；其他历史 Agent 根据审核后的映射文件分配组织和 owner。
3. 新增 migration dry-run 报告：
   - 未找到 owner 的 Agent
   - 重复 draft/current published
   - 重复 agent key
   - 无法识别的 system seed
4. 改造 AgentDSL repository：
   - 所有接口使用 `agent_uid`
   - 所有写 SQL 同时带 scope 或先锁定资源行
   - Publish 使用事务、`SELECT ... FOR UPDATE` 和固定 definition record
5. 改造 AgentDSL service：
   - 普通 user 仅访问自己的 draft
   - org admin 可访问本组织用户 Agent
   - platform admin 管理 system Agent
   - runtime 只能加载可用的 published definition
6. 改造 Builder MCP `AgentService`，从 context 获取 scope，禁止绕过 service ACL。
7. 改造 workflow draft run、node run 和 publish 权限。
8. 增加 Agent create/archive API；旧 `agent_id` 路由只作为兼容 alias。
9. Agent create/update/publish/archive 写入 `audit_events`。

多步验收：

1. migration dry-run 对生产快照输出零未决冲突后，才允许执行正式回填。
2. repository 集成测试验证同 key 的两个用户 Agent 可共存，且 `agent_uid` 不同。
3. API 权限矩阵逐项验证：
   - user-a 不能读取、修改、运行 user-b 的 Agent。
   - admin-a 可以管理 org-a，但不能访问 org-b。
   - admin-a 不能修改 system Agent。
   - platform-admin 可以修改 system Agent。
4. 并发执行两次 publish，只能产生一个 current published。
5. Builder MCP 尝试修改其他用户 Agent，必须返回 not found。
6. `make check && make test-integration` 通过。
7. 检查审计事件包含 actor、resource、result，不包含 DSL 正文和 JWT。

验收出口：

- 裸 `agent_id` 不再作为授权依据。
- workflow、Builder MCP 和 HTTP API 使用同一 service ACL。
- system Agent 管理边界生效。

回滚：

- 保留旧字段和 alias 读取；应用可回滚到上一版本。
- 不删除 `ontofly_agents` 和已回填的 `agent_uid`。

预估：3～4 人天。

### Round 2：Agent Chat 持久化和可靠执行

目标：完成用户 Chat 的生产持久化、幂等发送、状态管理和 Agent 运行。

实施状态（2026-08-21）：

- 已完成 MySQL migration `000003_chat_persistence`，新增：
  - `chats`
  - `chat_messages`
  - `conversation_runs`
  - `run_snapshots`
- migration 已在 `dev-109/alita_agent` 应用，版本 1～3 均为 clean。
- 已完成 `internal/chat/model` 和 MySQL repository 第一阶段：
  - 创建 Chat 时只允许绑定当前 scope 可见且已有 published definition 的 Agent
  - Chat Get/List/Archive 查询始终包含 `organization_id` 和 `user_id`
  - 发送消息时锁定 Chat，并在一个事务中写入 queued Run、user message、assistant placeholder
  - 同一 `client_request_id` 优先返回原 Run，不重复写入
  - 不同请求遇到 queued/running/waiting_human Run 时返回 active Run 冲突
  - Run 终态和 assistant message 在同一事务提交
- 已完成 Chat service、HTTP API 和 SSE 聚合阶段：
  - `POST/GET /chats`、`GET/DELETE /chats/{chat_id}`
  - `GET/POST /chats/{chat_id}/messages`
  - Chat 和 Message 均使用不透明 keyset cursor，单页最多 100 条
  - SSE 首事件固定返回持久化 `run_id`、`message_id`、`conversation_id`
  - 客户端断开后 workflow 仍在后台消费并提交终态，不把断开误判为成功
  - End 节点输出作为 assistant 正文，think/todo/HITL 信息写入 JSON metadata
  - workflow 内部 Run ID 不覆盖持久化 conversation Run ID
  - 幂等重试不会重复启动 workflow
  - 执行按 `definition_record_id` 读取已固定的 published/archived 定义版本
  - AlitaSense 模式缺少 MySQL 时启动失败，且浏览器 `/sessions/*` 路由返回 404
- 已完成 Chat HITL 持久化与 Resume 阶段：
  - workflow 使用持久化 `conversation_runs.run_id`，Snapshot 外键和业务 Run ID 一致
  - Snapshot 保存 `definition_record_id`，恢复后仍运行原固定版本
  - AlitaSense 模式使用租户隔离的 MySQL Snapshot repository
  - `POST /chats/{chat_id}/runs/{run_id}/resume` 原子抢占 waiting Run
  - 跨租户、重复和并发 Resume 分别返回 not found 或 conflict
  - Resume 后完成、失败或再次等待人工均复用同一 Run/message 终态聚合
  - 生产模式关闭旧 `/runs/{run_id}/resume`，避免绕过 Chat 状态机
- 已完成多副本 Run lease 与崩溃恢复：
  - 每个 API 实例使用独立 `lease_owner`
  - Run 启动和 Resume 时领取 90 秒 lease，每 30 秒 heartbeat 续租
  - heartbeat 失败会取消 workflow 并进入 `interrupted`
  - waiting/terminal 状态转换清空 lease
  - waiting 和 terminal 提交必须匹配当前 owner，形成 fencing
  - API 启动时及每分钟扫描过期 running Run 和超过 5 分钟未领取的 queued Run
  - stale recovery 在同一事务中更新 Run 与 assistant message，并删除失效 Snapshot
- 真实 MySQL 集成测试已通过：
  - 同一请求重试三次仅产生一个 Run 和两条消息
  - active Run 期间第二个请求被拒绝
  - 首轮完成后可创建第二轮 Run
  - user-b 使用已知 Chat ID读取返回 not found
  - 两轮最终产生 2 个 Run、4 条消息
  - 跨租户读取消息、归档和发消息均返回 not found
  - 消息 keyset 分页和 assistant metadata 持久化正确
  - 已归档的 published definition record 仍可按固定版本加载
  - MySQL Snapshot Save/Get/Delete 跨租户隔离正确
  - waiting_human Run 可原子 Resume，重复 Resume 被拒绝
  - 过期 lease 被 recovery 标记 interrupted，旧 worker 不能提交迟到结果

当前剩余：

- 前端切换到新的 Chat API（Round 5）。

实施步骤：

1. 创建 `chats`、`chat_messages`、`conversation_runs`、`run_snapshots`。
2. 实现 `internal/chat/model`、`repo`、`service`、`handler`。
3. repository 所有读写都包含 `organization_id` 和 `user_id`；admin 查询走独立方法。
4. 创建 Chat 时验证 Agent：
   - user Agent 必须是自己或本组织管理员可管理的资源
   - system Agent 必须已发布
5. 发送消息事务：
   - 锁定 Chat
   - 检查 active Run
   - 根据 `client_request_id` 做幂等判断
   - 插入 user message、streaming assistant message 和 queued Run
   - 提交后启动 workflow
6. Run 固定 `definition_record_id` 和服务端 `session_id`，客户端不能覆盖。
7. SSE event aggregator 将 text、think、todo、tool summary 和 End output写入同一个 assistant message。
8. 成功、失败、断开和等待人工时更新 message/run/chat 状态。
9. 增加 stale Run recovery：
   - 启动时或定时任务扫描超时 `queued/running`
   - 无租约 Run 标记 `interrupted`
   - 不自动重复执行有外部副作用的 workflow
10. 禁止浏览器直接访问 `/sessions/:id/messages`。

多步验收：

1. 创建 Chat、发送两轮消息、刷新后分页加载，内容和顺序一致。
2. 使用同一 `client_request_id` 重试三次，只产生一个 user message、一个 assistant message 和一个 Run。
3. 同一 Chat 并发发送两条不同消息，第二条返回 `409 active_run_exists`。
4. user-b 使用已知 chat ID读取、归档或发消息，全部返回 `404`。
5. 模拟模型失败，Run 和 assistant message 进入 `failed`，用户消息仍保留。
6. 在 SSE 中途断开客户端，后台状态最终为 `completed` 或 `interrupted`，不能永久停在 `running`。
7. 删除或重新发布 Agent 后，已开始 Run 仍使用记录的 definition version。
8. `/sessions/:id/messages` 在生产认证模式下不可访问。
9. `make check && make test-integration` 通过。

验收出口：

- Chat 刷新和换设备可恢复。
- 发送接口幂等且禁止同会话并发运行。
- 所有异常路径都有终态。

回滚：

- 新 `/chats` 路由可通过 feature flag 关闭。
- 已写入的 Chat 数据保留；旧 workflow run 接口暂时继续可用。

预估：4 人天。

### Round 3：Builder Thread、MCP 身份传播和 HITL

目标：让 Builder 完全使用后端 Thread，并保证其工具调用、目标 Agent 修改和 HITL Resume 都属于当前用户。

实施状态（2026-08-21）：

- 已应用 migration `000004_builder_threads`：
  - `builder_threads`
  - `builder_turns`
- 已完成 Thread repository 第一阶段：
  - Create/Get/List/Archive 均包含 `organization_id` 和 `user_id`
  - Thread/Turn 使用稳定 keyset cursor
  - target Agent 只允许绑定当前 scope 可编辑的用户 Agent
  - 归档事务中断 active Builder Run 并删除 Snapshot
- 内部 Builder MCP 在签名 JWT 身份之外继续传播 request ID。
- 已完成可靠 Builder Turn/Run 状态机：
  - queued Run、user Turn 和 assistant placeholder 在同一事务创建
  - `client_request_id` 幂等和单 active Run 冲突
  - 固定 published `agent-builder` definition record
  - lease、heartbeat、stale recovery 和旧 worker fencing
- 已完成 Builder service、SSE 聚合和 Thread-specific HITL Resume。
- 已完成 `/builder/threads` 全部 HTTP 路由、严格 JSON、稳定错误码和 request ID。
- Builder 页面已切换到 Thread create/list/get/turn/send/resume API。
- localStorage 不再保存正式消息正文、Run ID 或 pending Resume，只保存当前
  Thread、目标输入和未发送草稿。
- Builder send 的 `X-Request-ID` 与 `client_request_id` 相同，Resume 使用
  `run_id`，可将 `conversation_runs` 与 Agent `audit_events` 关联。
- `dev-109` 真实 MySQL 已通过 Thread ACL、三次幂等重试、HITL Resume、
  Turn 分页、过期 lease recovery 和 fencing 测试。
- `make test` 通过：全部 Go 测试和 154 个前端测试。
- 剩余：真实浏览器桌面/移动验收，以及 Builder tool ownership/audit
  chain 端到端验收。

实施步骤：

1. 创建 `builder_threads` 和 `builder_turns`，复用 `conversation_runs`、`run_snapshots`。
2. 实现 `internal/builder/model`、`repo`、`service`、`handler`。
3. Builder Thread 创建时：
   - 校验 target Agent scope
   - 未指定 target 时只保存空引用，不预创建 Agent
4. Builder message 使用固定 system `agent-builder` published version运行。
5. 内部 Builder MCP 请求传播完整可信身份：
   - user ID
   - organization ID
   - role/capability
   - request ID
   - 原始 JWT 仍只用于下游调用，不写数据库
6. MCP handler 从可信内部 context 恢复 tenancy scope，Builder tool 调用继续执行 service ACL。
7. HITL snapshot 与 `thread_id/run_id/user_id/organization_id` 绑定。
8. Resume 只能走 Thread 路由；旧全局 `/runs/{run_id}/resume` 对普通用户关闭。
9. Builder tool 写 Agent draft 时保存审计事件和 target Agent UID。
10. Thread 归档时：
    - 禁止新消息
    - 不删除已生成 Agent
    - waiting_human Run 转为 interrupted 或先要求用户处理

多步验收：

1. user-a 创建 Thread 并生成 Agent，Agent owner 必须是 user-a。
2. user-a 指示 Builder 修改 user-b Agent，工具调用必须失败且不产生 DSL 变更。
3. Builder 进入 waiting_human，换浏览器加载 Thread 后可以继续 Resume。
4. user-b 即使知道 run ID，也不能 Resume user-a 的 Run。
5. 服务重启后 snapshot 仍可 Resume。
6. Builder 发布 system 或其他用户 Agent 的尝试被拒绝。
7. Thread 归档后发送消息返回 `409 archived_conversation`。
8. 审计链能关联 thread、run、Agent 和 actor。
9. `make check && make test-integration` 通过。

验收出口：

- Builder localStorage 不再是权威来源。
- Builder MCP 不存在绕过租户权限的调用路径。
- HITL 支持跨设备和重启恢复。

回滚：

- Builder 新路由可通过 feature flag 关闭。
- 原 Builder 页面在灰度期保留只读 localStorage 导入，不继续写入。

预估：4 人天。

### Round 4：运行态数据全链路租户化

目标：关闭 Session、Chat Variables、Snapshot、Trace 和日志查询中的跨租户缺口。

实施步骤：

1. `session_messages` 增加：
   - `organization_id`
   - `user_id`
   - `conversation_type`
   - `conversation_id`
2. `chat_variables` 增加同样的租户归属，主键包含 conversation scope。
3. workflow context 中加入不可变的 `RunScope`：

```go
type RunScope struct {
    OrganizationID string
    UserID         string
    ConversationID string
    RunID          string
    AgentUID       string
}
```

4. Agent runner、workflow executor、session memory、chat variables、snapshot 和 trace 全部使用 `RunScope`。
5. observability event 和 run summary 增加 organization/user/conversation/agent UID。
6. `/logs/runs`：
   - user 只看自己的 Run
   - admin 看本组织
   - platform_admin 通过显式组织过滤查询
7. `/runs/{run_id}/trace` 和详情按同一 ACL过滤。
8. TTL 清理任务：
   - session memory：默认 24 小时
   - terminal snapshot：立即或短期清理
   - interrupted/failed snapshot：按运维策略保留
   - Chat/Thread 正文不随 session TTL 删除
9. 清理任务支持批量、限速、dry-run 和指标输出。
10. 生产模式禁止 Snapshot、Trace、Session 使用文件 repository。

多步验收：

1. user-a 和 user-b 使用相同伪造 session ID运行，数据仍按租户隔离或请求被拒绝。
2. user-a 不能查询 user-b 的 run list、detail、trace、snapshot 和 chat variables。
3. admin-a 可查询 org-a，不能查询 org-b。
4. 清理任务 dry-run 数量与 SQL 核验一致。
5. 执行 TTL 清理后 Chat 正文仍存在，只有 engine context 被删除。
6. 使用生产配置但缺少数据库 DSN 时，API 启动失败并输出明确错误。
7. 启动两个 API 副本，任一副本创建的 HITL Run 可由另一副本 Resume。
8. `make check && make test-integration` 通过。

验收出口：

- 所有运行态数据都带租户归属。
- API 可以多副本运行，不依赖共享 JSON/JSONL 文件。

回滚：

- additive 字段保留。
- 新查询可临时切回旧 repository，但生产 feature gate 不允许重新开放无租户接口。

预估：3～4 人天。

### Round 5：前端 Chat/Builder 历史和状态恢复

目标：前端切换到服务端会话模型，处理分页、失败、HITL、幂等和多设备恢复。

实施步骤：

1. `web/api.js` 增加 Chat、Builder Thread、Resume 和分页 API。
2. 新增通用 conversation store/controller，避免 Builder 和 Chat 各自实现状态机。
3. Agent Chat 页面：
   - Chat 列表
   - 新建/归档
   - cursor 分页
   - streaming/failed/waiting_human 状态
   - active Run 恢复
4. Builder 页面：
   - Thread 列表
   - target Agent UID
   - 后端 turns 加载
   - HITL Resume
5. 每次发送生成并保留 `client_request_id`，网络重试复用原 ID。
6. localStorage 仅保留：
   - 当前选中的 chat/thread ID
   - 未发送输入草稿
   - 一次性旧会话迁移标记
7. 禁止 localStorage 保存正式消息正文、run snapshot 和 pending resume。
8. 增加旧 Builder localStorage 导入：
   - 用户主动确认后创建新 Thread
   - 导入消息标记为 `imported`
   - 不导入旧 run ID或伪造可 Resume 状态
9. SSE 断开后轮询 Chat/Run 状态，不盲目重发消息。

多步验收：

1. Chat 和 Builder 各完成新建、发送、刷新恢复、归档和历史分页。
2. 浏览器 Network 模拟断网后恢复，不产生重复消息。
3. 两个浏览器登录同一用户，在一端发送后另一端刷新可见。
4. waiting_human 在第二台设备可继续。
5. user 切换账号后看不到前一账号 localStorage 消息正文。
6. 最长标题、长消息、失败文本和流式 think 不发生布局重叠。
7. 运行全部 web unit tests，并使用 Playwright 覆盖桌面和移动视口。
8. `make check` 通过。

验收出口：

- 前端不依赖 localStorage 恢复正式会话。
- 重试、断线和 HITL 状态与后端一致。

回滚：

- feature flag 切回旧 Chat 入口。
- 新数据继续保留，前端回滚不执行反向迁移。

预估：4 人天。

### Round 6：Admin、审计、配额和数据治理

目标：补齐生产运营能力，避免管理接口成为新的越权入口。

实施步骤：

1. 实现组织 admin 和 platform admin 路由及 ACL。
2. 所有敏感写操作记录 audit event：
   - Agent create/update/publish/archive
   - system Agent update/publish
   - admin 查看用户 Chat/Thread
   - 数据导出和删除
3. 管理员查看消息正文必须记录访问审计；默认列表只显示 metadata。
4. 增加配额：
   - 每用户 active Chat/Thread 数
   - 每日 Run 数
   - 单消息大小
   - 单会话消息数
   - metadata 和 snapshot 大小
5. 增加 retention 配置和用户数据删除流程。
6. 增加监控指标：
   - active/running/waiting Run
   - Run duration 和失败率
   - 幂等命中数
   - tenant authorization denial
   - stale Run recovery
   - cleanup rows/duration
7. 日志统一包含 request ID、run ID、conversation ID和 organization ID，不记录消息正文和 token。

多步验收：

1. 执行完整权限矩阵自动化测试，包括跨组织 admin 访问。
2. 达到每项配额时返回稳定的 `429` 或 `413`，数据库不产生半成品记录。
3. 查询审计链，能够还原管理员访问和 system Agent 发布行为。
4. 执行用户删除 dry-run，列出所有关联资源；正式删除后无孤儿记录。
5. 检查日志、trace 和 audit，确认没有 JWT、API key、完整 prompt 泄漏。
6. 压测期间监控指标完整且无无限基数 label。
7. `make check && make test-integration` 通过。

验收出口：

- 管理操作可审计。
- 资源滥用有明确限制。
- 数据保留和删除流程可执行。

回滚：

- 配额和 admin UI 可关闭；审计写入不能关闭。

预估：3 人天。

### Round 7：生产迁移、灰度和多副本上线

目标：在不丢数据、不扩大权限的前提下完成生产切换。

实施步骤：

1. 生产迁移前生成报告：
   - Agent 数和版本数
   - owner 映射
   - 重复 draft/published
   - 无法归属的历史 session
   - 文件仓储待迁移数据
2. 完成数据库备份和恢复演练，记录恢复时间。
3. 执行 additive migration，不立即切换流量。
4. 部署 shadow-read 版本：
   - 主读仍走旧路径
   - 后台比较新旧 Agent 查询结果
   - 不比较包含敏感正文的日志
5. 按 feature flag 灰度：
   - platform_admin/system Agent
   - 内部测试组织
   - 5% 用户
   - 25% 用户
   - 100% 用户
6. 每个阶段至少观察一个完整业务高峰周期，核对错误率、重复消息、stale Run 和权限拒绝。
7. API 扩为两个副本，执行跨副本 Chat、SSE、HITL Resume 验证。
8. 稳定观察期结束后：
   - 关闭旧 `/sessions` 用户接口
   - 禁止旧前端写 localStorage 正文
   - 停止文件仓储写入
9. 旧字段和兼容 alias 至少保留一个发布周期，再单独安排 destructive migration。

多步验收：

1. migration 前后 Agent、版本、Chat、Thread 数量对账一致。
2. 抽样核验至少两个组织、普通用户、组织管理员和 platform admin。
3. 执行跨租户攻击用例，所有越权请求均为 `404/403` 且产生安全指标。
4. 执行故障演练：
   - 一个 API pod 被终止
   - SSE 客户端断开
   - 数据库短暂不可用
   - stale Run recovery
5. 执行数据库恢复演练，恢复后幂等键和 Run 状态仍正确。
6. 观察期内无 P0/P1 数据隔离问题、无持续增长的 running Run、无重复发布。
7. 产品、后端、前端、安全和运维共同签署上线验收记录。

验收出口：

- 100% 用户使用新持久化路径。
- 两副本运行稳定。
- 回滚应用不会丢失新数据。

回滚：

- 停止扩大灰度，关闭新入口 feature flag。
- 回滚应用镜像但不回滚 additive schema。
- 对已进入 queued/running 的 Run 执行 drain；禁止通过数据库回滚重复执行。
- 只有数据校验通过且确认无新写入时，才允许恢复数据库备份。

预估：3～5 人天，不含观察窗口。

## 6. 每轮统一验收模板

每轮验收记录必须包含：

1. 变更范围：migration、包、路由、配置和 feature flag。
2. 自动化结果：

```sh
make check
make test-integration
make migrate-status
```

3. 权限测试：同用户、本组织其他用户、跨组织用户、组织管理员、platform admin。
4. 幂等测试：相同请求重复三次。
5. 并发测试：同资源至少两个并发写请求。
6. 故障测试：客户端断开、依赖超时、进程重启。
7. 数据核验：主表、子表、Run 和 audit 的行数及关联完整性。
8. 安全核验：日志、错误响应、trace 和 audit 中无 token、密钥和越权正文。
9. 回滚演练：应用回滚后可启动、可读旧数据，不执行 destructive schema rollback。
10. 验收结论：通过、带条件通过或拒绝进入下一轮。

## 7. 测试矩阵

最低自动化覆盖：

| 资源 | user own | same-org other | cross-org | org admin | platform admin |
| --- | --- | --- | --- | --- | --- |
| User Agent draft | CRUD | denied | denied | allowed | explicit ops only |
| System Agent draft | denied | denied | denied | denied | allowed |
| Published system Agent run | allowed | allowed | allowed | allowed | allowed |
| Chat/Thread | CRUD | denied | denied | admin read | ops read |
| Run/Resume/Trace | own | denied | denied | org read | ops read |
| Audit events | denied | denied | denied | org scoped | global scoped |

还必须覆盖：

- UUID、cursor、limit、消息大小和非法状态转换。
- archive 后写入、Agent 删除后新建 Chat、发布期间运行。
- 重复 client request、并发发送、并发 publish。
- Run waiting 后 Agent 再发布，Resume 仍使用原 definition record。
- TTL 清理和用户删除不存在孤儿行。

## 8. CI/CD Gate

PR Gate：

- `make check`
- migration lint
- repository integration tests
- 权限矩阵测试
- API contract tests

Release Gate：

- migration dry-run
- 生产数据冲突报告为零
- 镜像使用生产数据库配置启动
- 两副本 smoke test
- 回滚镜像 smoke test

禁止发布条件：

- migration dirty
- 存在未归属 Agent
- 任何跨租户测试失败
- production 配置仍启用 file repository
- Run 没有 stale recovery
- `/sessions` 或全局 Resume 仍对普通用户开放

## 9. 工期和依赖

| 轮次 | 预估 | 主要依赖 |
| --- | ---: | --- |
| Round 0 | 2d | SSO 角色协议、测试数据库 |
| Round 1 | 3～4d | 历史 Agent owner 映射 |
| Round 2 | 4d | Round 1 Agent UID |
| Round 3 | 4d | Round 2 Run 状态机 |
| Round 4 | 3～4d | PostgreSQL/MySQL 生产连接 |
| Round 5 | 4d | Chat/Builder API 稳定 |
| Round 6 | 3d | 管理权限和保留策略确认 |
| Round 7 | 3～5d | 备份、灰度和监控环境 |

总计约 **26～30 人天**，不含产品评审、SSO 上游改造和灰度观察窗口。

可以并行的工作：

- Round 1 后，前端可以基于冻结的 Chat API contract 开发静态状态和单元测试。
- Round 2 与 Round 3 的 repository/model 可并行，但 Run coordinator 必须共用一套实现。
- Round 4 的 trace/session migration 可以与 Round 5 前端开发并行。
- Round 6 的监控 dashboard 可从 Round 2 开始逐步建设。

不能并行绕过的依赖：

- Agent UID 和 ACL 未完成前不能上线 Chat。
- conversation Run 状态机未完成前不能上线 Builder HITL。
- 运行态租户化未完成前不能开放 admin 日志查询或多副本。
- 生产迁移报告存在未决 owner 时不能执行 Round 7。

## 10. 开工前必须确认

1. SSO 是否支持 `platform_admin`；若不支持，system 管理 API 采用什么服务账号机制。
2. 历史非 seed Agent 的 organization/owner 映射文件由谁确认。
3. MySQL 和 PostgreSQL 的生产实例、备份责任人和恢复目标。
4. Chat 正文、think、tool summary 和 audit 的保留周期。
5. 组织管理员是否允许查看用户消息正文；默认建议不允许，需显式授权并审计。
6. 用户 Agent 删除采用仅归档还是达到保留期后物理删除。
7. 单用户配额和单消息/metadata/snapshot 大小上限。
