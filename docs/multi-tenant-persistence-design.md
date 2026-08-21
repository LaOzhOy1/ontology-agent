# 多用户隔离与对话持久化设计文档

> 日期：2026-08-21
> 状态：设计评审
> 作者：竹子

---

## 1. 背景与目标

当前 OntoFly 的 Agent 定义、对话消息均为全局共享，没有用户归属。Builder 对话仅存储在前端 localStorage，刷新/换设备即丢失。

**目标：**

1. **Builder 工作流定义**保持全局唯一，仅管理员可查看/编辑（系统级模板）
2. **Builder 对话**（thread）按用户隔离，后端持久化
3. **用户创建的 Agent**（含 Builder 生成的）按用户隔离
4. **Agent 运行对话**（chat）按用户隔离，后端持久化，废弃前端 localStorage 存储

---

## 2. 领域模型

```
User (来自 JWT: UserID, OrganizationID, Role)
 │
 ├── Agent Definitions (owner_id = user_id)
 │     ├── draft
 │     └── published
 │
 ├── Builder Threads (对话：用户与 Builder 的交互)
 │     └── Builder Turns[]
 │
 └── Chats (对话：用户与 Agent 的运行时聊天)
       └── Chat Messages[]

System-level Resources (owner_type = 'system', admin only):
 └── Builder Agent Definition (全局唯一的 builder 工作流)
```

---

## 3. 数据库 Schema

### 3.1 Agent 定义表 — 新增字段

```sql
ALTER TABLE ontofly_agent_definitions
  ADD COLUMN owner_id   VARCHAR(64) NOT NULL DEFAULT '' COMMENT '用户ID，system 类型为空',
  ADD COLUMN owner_type ENUM('user', 'system') NOT NULL DEFAULT 'user' COMMENT 'user=用户创建, system=系统级(如builder)',
  ADD INDEX idx_owner (owner_id, state);
```

**约定：**
- `owner_type = 'system'` 的记录为系统级 Agent（如 Builder 工作流），对所有用户共享使用但仅 admin 可编辑
- `owner_type = 'user'` 的记录归属于 `owner_id` 指定的用户
- 已有的 seed agent（如 `default-data-query-agent`）迁移时标记为 `owner_type = 'system'`

### 3.2 Builder 对话表

```sql
CREATE TABLE builder_threads (
  id              BIGINT AUTO_INCREMENT PRIMARY KEY,
  thread_id       VARCHAR(36)  NOT NULL UNIQUE COMMENT 'UUID',
  user_id         VARCHAR(64)  NOT NULL COMMENT '所属用户',
  target_agent_id VARCHAR(128) DEFAULT NULL COMMENT '正在编辑的目标 Agent ID',
  status          ENUM('active', 'completed', 'archived') NOT NULL DEFAULT 'active',
  title           VARCHAR(256) DEFAULT '' COMMENT '对话标题(可由首条消息生成)',
  created_at      TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at      TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  INDEX idx_user_status (user_id, status, updated_at DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE builder_turns (
  id         BIGINT AUTO_INCREMENT PRIMARY KEY,
  thread_id  VARCHAR(36)  NOT NULL,
  role       ENUM('user', 'assistant', 'system') NOT NULL,
  content    TEXT         NOT NULL COMMENT '消息内容',
  metadata   JSON         DEFAULT NULL COMMENT '附加信息: plan, applied_changes, pending_confirmation 等',
  created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  INDEX idx_thread_time (thread_id, created_at),
  CONSTRAINT fk_turns_thread FOREIGN KEY (thread_id) REFERENCES builder_threads(thread_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 3.3 Agent 聊天表

```sql
CREATE TABLE chats (
  id         BIGINT AUTO_INCREMENT PRIMARY KEY,
  chat_id    VARCHAR(36)  NOT NULL UNIQUE COMMENT 'UUID',
  user_id    VARCHAR(64)  NOT NULL COMMENT '所属用户',
  agent_id   VARCHAR(128) NOT NULL COMMENT '对话的 Agent',
  title      VARCHAR(256) DEFAULT '' COMMENT '聊天标题',
  status     ENUM('active', 'archived') NOT NULL DEFAULT 'active',
  created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  INDEX idx_user_status (user_id, status, updated_at DESC),
  INDEX idx_user_agent (user_id, agent_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE chat_messages (
  id         BIGINT AUTO_INCREMENT PRIMARY KEY,
  chat_id    VARCHAR(36)  NOT NULL,
  role       ENUM('user', 'assistant', 'system', 'tool') NOT NULL,
  content    TEXT         NOT NULL,
  metadata   JSON         DEFAULT NULL COMMENT 'tool_calls, think 等结构化数据',
  created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  INDEX idx_chat_time (chat_id, created_at),
  CONSTRAINT fk_messages_chat FOREIGN KEY (chat_id) REFERENCES chats(chat_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 3.4 与现有 session_messages 的关系

`session_messages` 表保留，仅用于**工作流引擎内部的 LLM 多轮上下文**（短生命周期）。用户可见的对话记录全部走 `chats/chat_messages`（Agent）或 `builder_threads/builder_turns`（Builder）。

关系映射：
```
用户发消息 → 存入 chat_messages (持久化, 用户可见)
           → 同时构造 session context 传入 workflow engine (运行时, 可清理)
```

---

## 4. API 设计

### 4.1 Builder 对话

| 方法 | 路径 | 说明 | 权限 |
|------|------|------|------|
| POST | `/builder/threads` | 创建新对话 | 认证用户 |
| GET | `/builder/threads` | 列出当前用户的对话 | 认证用户 |
| GET | `/builder/threads/:thread_id` | 加载对话（含 turns） | 认证用户(own) |
| POST | `/builder/threads/:thread_id/message` | 发消息，触发 builder workflow | 认证用户(own) |
| DELETE | `/builder/threads/:thread_id` | 归档对话 | 认证用户(own) |

**POST /builder/threads** Request:
```json
{
  "target_agent_id": "my-agent-001"  // 可选，指定要编辑的 agent
}
```

**POST /builder/threads/:thread_id/message** Request:
```json
{
  "content": "帮我添加一个数据校验节点"
}
```
Response: SSE 流，格式与当前 workflow run 一致。后端在流开始前存 user turn，流结束后存 assistant turn。

### 4.2 Agent 聊天

| 方法 | 路径 | 说明 | 权限 |
|------|------|------|------|
| POST | `/chats` | 创建新聊天 | 认证用户 |
| GET | `/chats` | 列出当前用户的聊天 | 认证用户 |
| GET | `/chats/:chat_id` | 加载聊天（含消息） | 认证用户(own) |
| POST | `/chats/:chat_id/message` | 发消息，触发 agent workflow | 认证用户(own) |
| DELETE | `/chats/:chat_id` | 归档聊天 | 认证用户(own) |

**POST /chats** Request:
```json
{
  "agent_id": "default-data-query-agent"
}
```

**POST /chats/:chat_id/message** Request:
```json
{
  "content": "查询所有订单金额大于1000的客户",
  "variables": {}  // 可选：chat_variables 的值
}
```
Response: SSE 流。

### 4.3 Agent 定义（用户隔离）

现有路由 `/agents` 和 `/agents/:id/*` 不变，但查询逻辑加用户过滤：

| 场景 | 行为 |
|------|------|
| `GET /agents` | 返回 `WHERE owner_id = ? OR owner_type = 'system'` |
| `POST /agents` | 创建时自动填充 `owner_id = 当前用户` |
| `PUT /agents/:id/draft` | 校验 `owner_id = 当前用户` 或 `role = admin` |
| `POST /agents/:id/publish` | 同上 |
| `DELETE /agents/:id` | 仅 owner 或 admin |

### 4.4 Builder 工作流管理（Admin Only）

| 方法 | 路径 | 说明 | 权限 |
|------|------|------|------|
| GET | `/admin/builder/workflow` | 查看 builder agent 定义 | admin |
| PUT | `/admin/builder/workflow` | 修改 builder agent 定义 | admin |
| POST | `/admin/builder/workflow/publish` | 发布 builder agent | admin |

Builder 工作流的 `agent_id` 固定为 `agent-builder`（或配置指定），标记 `owner_type = 'system'`。

---

## 5. 后端实现要点

### 5.1 包结构

```
internal/
├── agentdsl/
│   └── repo/
│       └── mysql_repository.go   ← 改造：加 owner_id 过滤
├── builder/
│   ├── model/
│   │   └── thread.go             ← 新增：Thread, Turn 模型
│   ├── repo/
│   │   └── mysql_repository.go   ← 新增：ThreadRepository
│   ├── service/
│   │   └── service.go            ← 新增：Thread CRUD + 消息处理
│   └── handler/
│       └── handler.go            ← 新增：HTTP handler
├── chat/
│   ├── model/
│   │   └── chat.go               ← 新增：Chat, Message 模型
│   ├── repo/
│   │   └── mysql_repository.go   ← 新增：ChatRepository
│   ├── service/
│   │   └── service.go            ← 新增：Chat CRUD + 消息处理
│   └── handler/
│       └── handler.go            ← 新增：HTTP handler
└── auth/
    └── context.go                ← 现有：UserContext 已可用
```

### 5.2 Repository 接口

```go
// internal/builder/repo/repository.go
type ThreadRepository interface {
    Create(ctx context.Context, thread *model.Thread) error
    Get(ctx context.Context, userID, threadID string) (*model.Thread, error)
    List(ctx context.Context, userID string, status string) ([]*model.ThreadSummary, error)
    UpdateStatus(ctx context.Context, threadID string, status string) error
    AppendTurn(ctx context.Context, threadID string, turn *model.Turn) error
    ListTurns(ctx context.Context, threadID string) ([]*model.Turn, error)
}

// internal/chat/repo/repository.go
type ChatRepository interface {
    Create(ctx context.Context, chat *model.Chat) error
    Get(ctx context.Context, userID, chatID string) (*model.Chat, error)
    List(ctx context.Context, userID string, status string) ([]*model.ChatSummary, error)
    UpdateStatus(ctx context.Context, chatID string, status string) error
    AppendMessage(ctx context.Context, chatID string, msg *model.Message) error
    ListMessages(ctx context.Context, chatID string) ([]*model.Message, error)
}
```

### 5.3 AgentDSL Repository 改造

`mysql_repository.go` 中所有查询需要加 owner 维度：

```go
// ListAgents — 返回用户自己的 + 系统级的
func (r *MySQLRepository) ListAgents(ctx context.Context, userID string) ([]model.AgentSummary, error) {
    const query = `
    SELECT agent_id, state, owner_type, ...
    FROM ontofly_agent_definitions
    WHERE (owner_id = ? OR owner_type = 'system')
      AND state IN ('draft', 'published')
    ORDER BY agent_id, state`
    // ...
}

// GetDraft — 加权限校验
func (r *MySQLRepository) GetDraft(ctx context.Context, userID, agentID string) (*model.AgentDefinition, error) {
    const query = `
    SELECT dsl_content FROM ontofly_agent_definitions
    WHERE agent_id = ? AND state = 'draft'
      AND (owner_id = ? OR owner_type = 'system')
    LIMIT 1`
    // ...
}
```

### 5.4 用户身份获取

统一从 `auth.UserFromContext(ctx)` 获取，所有 handler 在入口处提取：

```go
func (h *Handler) handleCreate(w http.ResponseWriter, r *http.Request) {
    user := auth.UserFromContext(r.Context())
    if user == nil {
        http.Error(w, "unauthorized", http.StatusUnauthorized)
        return
    }
    // user.UserID 作为 owner_id
}
```

### 5.5 消息流转时序（以 Chat 为例）

```
POST /chats/:chat_id/message
  │
  ├─ 1. 校验 chat 归属 (chat.user_id == currentUser.UserID)
  ├─ 2. 存入 chat_messages (role=user)
  ├─ 3. 从 chat_messages 加载历史 → 构造 LLM messages
  ├─ 4. 调用 workflow engine (session_id = chat_id)
  ├─ 5. SSE 流式返回
  └─ 6. 流结束后存入 chat_messages (role=assistant, metadata={think, tool_calls})
```

### 5.6 session_messages 表处置

- **不做删除**，保持向后兼容
- Workflow engine 内部仍使用 session_messages 作为 LLM context window
- 新增配置项 `SESSION_TTL_HOURS=24`，定期清理过期的 session 记录
- 用户可见的聊天记录统一从 `chat_messages` / `builder_turns` 读取

---

## 6. 前端改造

### 6.1 Builder 页面

| 现状 | 改为 |
|------|------|
| `localStorage` 存 messages | 调用 `GET /builder/threads/:id` 加载 |
| 前端生成 session_id | 后端返回 thread_id |
| 无历史列表 | 侧栏展示 `GET /builder/threads` |
| 刷新后从 localStorage 恢复 | 刷新后从 API 恢复 |

### 6.2 Agent 聊天页面

| 现状 | 改为 |
|------|------|
| `localStorage` 存对话 | 调用 `GET /chats/:id` 加载 |
| 前端生成 session_id | 后端返回 chat_id |
| 无聊天列表 | 侧栏展示 `GET /chats` |
| SSE 直连 workflow run | SSE 通过 `/chats/:id/message` 触发 |

### 6.3 公共组件

- **ChatList** — 通用的对话列表组件，支持 threads/chats 两种数据源
- **ChatPanel** — 消息渲染组件（已有，需去掉 localStorage 读写）

---

## 7. 权限矩阵

| 资源 | 普通用户 | 管理员 |
|------|----------|--------|
| Builder 工作流定义 | 不可见 | 查看/编辑/发布 |
| Builder 对话 (自己的) | 创建/查看/发消息/归档 | 同左 + 可查看所有用户的 |
| Agent 定义 (自己的) | 创建/查看/编辑/发布/删除 | 同左 + 可查看所有 |
| Agent 定义 (system) | 使用(运行) | 编辑/发布 |
| Chat (自己的) | 创建/查看/发消息/归档 | 同左 + 可查看所有用户的 |

---

## 8. 数据迁移方案

### 8.1 已有 Agent 定义

```sql
-- 系统种子 agent 标记为 system
UPDATE ontofly_agent_definitions
SET owner_type = 'system', owner_id = ''
WHERE agent_id IN ('default-data-query-agent', 'agent-builder');

-- 其余全部标记为第一个 admin 用户 (或按实际需求分配)
UPDATE ontofly_agent_definitions
SET owner_type = 'user', owner_id = 'admin-user-id'
WHERE owner_type = 'user' AND owner_id = '';
```

### 8.2 已有 session_messages

不迁移。历史对话视为不可恢复，新对话从新表开始。如需保留可写一次性脚本将 session_messages 按 session_id 导入 chat_messages。

---

## 9. 实施步骤

| 阶段 | 内容 | 预估 |
|------|------|------|
| **P1** | DB schema 创建 + 数据迁移脚本 | 0.5d |
| **P2** | `internal/chat/` 包：model + repo + service + handler | 2d |
| **P3** | `internal/builder/` 包：model + repo + service + handler | 2d |
| **P4** | AgentDSL repository 加 owner_id 过滤 + admin 权限中间件 | 1d |
| **P5** | API 路由注册 + 集成测试 | 1d |
| **P6** | 前端去 localStorage，接入新 API | 2d |
| **P7** | 联调 + 端到端测试 | 1d |

建议先做 **P1 → P2**（Agent Chat），因为这是用户直接可见的改进，且与 Builder 逻辑解耦。

---

## 10. 开放问题

1. **组织级隔离 vs 用户级隔离**：当前设计按 `user_id` 隔离。如果同一组织的成员需要共享 Agent，是否需要 `organization_id` 维度？
2. **Chat 消息分页**：长对话的消息加载是否需要分页？建议首期加 `LIMIT 100` + cursor 翻页。
3. **Builder HITL 恢复**：Builder 对话中的"待确认"状态持久化后，是否需要支持跨设备恢复确认？
4. **SSE 重连**：前端刷新后通过 API 加载历史，但如果 workflow 仍在执行中，如何重新接入 SSE 流？
