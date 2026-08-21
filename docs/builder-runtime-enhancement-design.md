# Builder 运行时增强设计文档

> 日期：2026-08-21
> 状态：设计评审
> 前置文档：[多用户隔离与对话持久化](multi-tenant-persistence-design.md)
> 作者：竹子

---

## 1. 概述

本文档在多用户隔离基础上，进一步完善 Builder 和 Agent 运行时的可靠性和可控性。涵盖以下增强：

| # | 主题 | 核心目标 |
|---|------|----------|
| 1 | 服务端中断 | run 停止由后端执行，而非仅断 SSE |
| 2 | 操作审批策略 | HITL 细化为分级权限审批 |
| 3 | 编辑租约 | 多用户并发编辑保护 |
| 4 | 事件可重放 | SSE 断线重连不丢事件 |
| 5 | 结构化计划 | Builder 方案从 Markdown 升级为可审计 JSON |
| 6 | 对话分支 | Builder Thread 支持 fork/选择 |
| 7 | 任务预算与看门狗 | 后端强制超时/资源限制 |

---

## 2. 服务端中断

### 2.1 现状问题

当前前端通过 `AbortController` 断开 SSE 连接，但后端的 `go s.executeGraph(ctx, run, ...)` goroutine 使用的 `ctx` 来自 HTTP request。连接断开后 ctx 被取消，**大多数情况下 goroutine 会停止**——但如果 Agent 节点正在等待 LLM 流式响应，实际取消时机取决于底层 HTTP client 是否检查 ctx。

另外，当前没有 run 注册表，无法通过 API 主动中断一个已知 run_id 的执行。

### 2.2 方案设计

#### 2.2.1 Run 注册表

```go
// internal/workflow/service/registry.go

type RunEntry struct {
    RunID     string
    AgentID   string
    UserID    string
    Status    RunStatus // running | interrupting | interrupted | completed | failed
    Cancel    context.CancelFunc
    CreatedAt time.Time
}

type RunStatus string

const (
    RunStatusRunning      RunStatus = "running"
    RunStatusInterrupting RunStatus = "interrupting"
    RunStatusInterrupted  RunStatus = "interrupted"
    RunStatusCompleted    RunStatus = "completed"
    RunStatusFailed       RunStatus = "failed"
)

type RunRegistry struct {
    mu      sync.RWMutex
    entries map[string]*RunEntry // key: run_id
}

func (r *RunRegistry) Register(entry *RunEntry) { ... }
func (r *RunRegistry) Get(runID string) (*RunEntry, bool) { ... }
func (r *RunRegistry) Cancel(runID string) error { ... }
func (r *RunRegistry) Remove(runID string) { ... }
func (r *RunRegistry) ListByUser(userID string) []*RunEntry { ... }
```

#### 2.2.2 执行器改造

```go
// executor.go — run() 方法改造

func (s *Service) run(ctx context.Context, ...) (<-chan Event, error) {
    // 创建可取消的 context
    runCtx, cancel := context.WithCancel(ctx)

    runID := s.newRunID()
    entry := &RunEntry{
        RunID:  runID,
        Cancel: cancel,
        Status: RunStatusRunning,
        // ...
    }
    s.registry.Register(entry)

    go func() {
        defer s.registry.Remove(runID)
        s.executeGraph(runCtx, run, definition, input, events)
    }()

    return events, nil
}
```

#### 2.2.3 API 端点

```
POST /runs/{run_id}/interrupt
```

**Request:** 空 body 或 `{"reason": "user_cancelled"}`

**逻辑：**
1. 从 RunRegistry 查找 entry
2. 校验权限：`entry.UserID == currentUser.UserID` 或 admin
3. 设置 `entry.Status = RunStatusInterrupting`
4. 调用 `entry.Cancel()` 取消 context
5. 执行器的各 node 在下一个 ctx 检查点退出
6. 最终状态变为 `RunStatusInterrupted`

**Response:**
```json
{
  "run_id": "run_abc123",
  "status": "interrupting"
}
```

#### 2.2.4 状态流转

```
running → interrupting → interrupted
running → completed
running → failed
```

`executeGraph` 在关键检查点检测 ctx：
- 每个 node 执行前
- Agent 节点的 LLM 流式循环中
- Tool 节点 dispatch 前
- For 循环每次迭代前

---

## 3. 操作审批策略（HITL 细化）

### 3.1 现状

当前 Builder HITL 仅有一个触发点：Agent 节点配置 `hitl: true` 时暂停，等待 `POST /runs/{run_id}/resume`。

### 3.2 分级审批模型

#### 3.2.1 操作类型与默认策略

```go
// internal/builder/policy/policy.go

type OperationType string

const (
    OpReadAgent     OperationType = "read_agent"      // 查询 Agent/本体/Schema
    OpModifyDraft   OperationType = "modify_draft"    // 修改节点草稿
    OpRestructure   OperationType = "restructure"     // 重构整个工作流
    OpCreateRule    OperationType = "create_rule"     // 创建业务规则
    OpPublishAgent  OperationType = "publish_agent"   // 发布 Agent
    OpModifyOntology OperationType = "modify_ontology" // 修改本体 (永久拒绝)
)

type ApprovalPolicy string

const (
    PolicyAutoApprove    ApprovalPolicy = "auto"          // 自动执行
    PolicyPlanConfirm    ApprovalPolicy = "plan_confirm"  // 展示方案后确认
    PolicyDiffApproval   ApprovalPolicy = "diff_approval" // 展示 diff 后审批
    PolicyForceApproval  ApprovalPolicy = "force_approval"// 强制单独审批
    PolicyDeny           ApprovalPolicy = "deny"          // 服务端拒绝
)

var DefaultPolicies = map[OperationType]ApprovalPolicy{
    OpReadAgent:      PolicyAutoApprove,
    OpModifyDraft:    PolicyPlanConfirm,
    OpRestructure:    PolicyDiffApproval,
    OpCreateRule:     PolicyForceApproval,
    OpPublishAgent:   PolicyForceApproval,
    OpModifyOntology: PolicyDeny,
}
```

#### 3.2.2 审批结果

```go
type ApprovalDecision string

const (
    DecisionAllowOnce    ApprovalDecision = "allow_once"    // 本次允许
    DecisionAllowTurn    ApprovalDecision = "allow_turn"    // 本轮允许
    DecisionAllowSession ApprovalDecision = "allow_session" // 当前 thread 允许
    DecisionDeny         ApprovalDecision = "deny"          // 拒绝
    DecisionCancel       ApprovalDecision = "cancel"        // 取消整个任务
)
```

#### 3.2.3 审批上下文持久化

```sql
CREATE TABLE builder_approvals (
  id              BIGINT AUTO_INCREMENT PRIMARY KEY,
  thread_id       VARCHAR(36) NOT NULL,
  turn_id         BIGINT      NOT NULL,
  operation_type  VARCHAR(32) NOT NULL,
  operation_desc  TEXT        NOT NULL COMMENT '操作描述(给用户看)',
  plan_json       JSON        DEFAULT NULL COMMENT '结构化方案',
  decision        VARCHAR(20) DEFAULT NULL,
  decided_at      TIMESTAMP   DEFAULT NULL,
  expires_at      TIMESTAMP   DEFAULT NULL COMMENT 'allow_session 的过期时间',
  created_at      TIMESTAMP   NOT NULL DEFAULT CURRENT_TIMESTAMP,
  INDEX idx_thread_turn (thread_id, turn_id),
  INDEX idx_thread_op (thread_id, operation_type, decision)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

#### 3.2.4 执行流程

```
Builder Agent 调用 tool (如 save_agent_draft)
  │
  ├─ 判断 operation_type → OpModifyDraft
  ├─ 查询 DefaultPolicies → plan_confirm
  ├─ 检查 session 级别已有授权？
  │    ├─ 有 allow_session 且未过期 → 直接执行
  │    └─ 无 → 触发 HITL 暂停
  │           ├─ 生成结构化 plan (见第 6 节)
  │           ├─ SSE 发送 approval_required 事件
  │           ├─ 写入 builder_approvals (pending)
  │           └─ 等待 resume
  │
  └─ resume 到达：
       ├─ decision = allow_once → 执行本次，不缓存
       ├─ decision = allow_turn → 执行，本轮同类操作免审
       ├─ decision = allow_session → 执行，写入 session 缓存
       ├─ decision = deny → 跳过操作，返回拒绝原因给 LLM
       └─ decision = cancel → 中断整个 run
```

#### 3.2.5 本体不可变的服务端强制

`OpModifyOntology` 策略为 `deny`，在 `SkillDispatcher` 层硬编码拒绝，不依赖 LLM 提示词：

```go
func (d *Dispatcher) Dispatch(ctx context.Context, req DispatchRequest) (*DispatchResponse, error) {
    if isOntologyMutation(req.ToolID) {
        return &DispatchResponse{
            Error: "ontology modification is not permitted through Builder",
        }, nil
    }
    // ...
}
```

---

## 4. 工作流编辑租约

### 4.1 数据模型

```sql
CREATE TABLE agent_edit_leases (
  id              BIGINT AUTO_INCREMENT PRIMARY KEY,
  agent_id        VARCHAR(128) NOT NULL,
  thread_id       VARCHAR(36)  DEFAULT NULL COMMENT 'Builder thread 持有时填写',
  owner_id        VARCHAR(64)  NOT NULL COMMENT '持有者 user_id',
  fencing_token   BIGINT       NOT NULL COMMENT '单调递增的围栏令牌',
  acquired_at     TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  expires_at      TIMESTAMP    NOT NULL COMMENT '租约过期时间',
  renewed_at      TIMESTAMP    DEFAULT NULL,
  UNIQUE INDEX uk_agent (agent_id),
  INDEX idx_expires (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 4.2 租约协议

| 操作 | 说明 |
|------|------|
| **获取** | `INSERT ... ON DUPLICATE KEY UPDATE` 仅当 `expires_at < NOW()` 或 `owner_id = 当前用户` 时成功 |
| **续租** | 前端/Builder 每 30s 调用续租，延长 expires_at |
| **释放** | Builder thread 结束或用户主动释放 |
| **看门狗** | 后端定时任务每 60s 扫描过期租约并释放 |
| **围栏校验** | 所有 draft 更新接口必须携带 `fencing_token`，低于当前值的写入被拒绝 |

### 4.3 API

```
POST   /agents/{agent_id}/lease          → 获取租约
PUT    /agents/{agent_id}/lease/renew     → 续租
DELETE /agents/{agent_id}/lease           → 释放
GET    /agents/{agent_id}/lease           → 查看当前租约状态
```

**获取租约 Response:**
```json
{
  "agent_id": "my-agent",
  "fencing_token": 42,
  "expires_at": "2026-08-21T10:35:00Z",
  "owner": "user-123"
}
```

**Draft 更新接口改造：**
```
PUT /agents/{agent_id}/draft
Header: X-Fencing-Token: 42
```

如果 token 不匹配，返回 `409 Conflict`。

### 4.4 Builder 集成

Builder workflow 在修改 Agent 前自动获取租约：

```
Builder 接收用户请求
  → 识别 target_agent_id
  → 调用 acquire_lease tool
  → 成功：携带 fencing_token 执行后续修改
  → 失败：告知用户"该 Agent 正在被 xxx 编辑"
  → thread 结束/归档时释放租约
```

---

## 5. 事件可重放

### 5.1 事件模型增强

现有事件类型（`text_delta`, `think_delta`, `todo_update` 等）增加以下字段：

```go
// internal/observability/model/event.go 增加字段

type Event struct {
    // --- 现有字段 ---
    Type    string
    Payload map[string]any
    // ...

    // --- 新增字段 ---
    EventID   string `json:"event_id"`   // 全局唯一 (如 "evt_" + ULID)
    Sequence  int64  `json:"sequence"`   // run 内单调递增序号
    ThreadID  string `json:"thread_id"`  // 所属 thread/chat
    TurnID    string `json:"turn_id"`    // 所属 turn
    ItemID    string `json:"item_id"`    // 关联的操作项 ID (可选)
}
```

### 5.2 事件分级

| 级别 | 事件类型 | 持久化 | 重放 |
|------|----------|--------|------|
| **瞬时** | `text_delta`, `think_delta` | 不持久化（合并到最终 turn content） | 不可重放（重连后发送合并结果） |
| **关键** | `plan_created`, `approval_required`, `tool_call`, `draft_modified`, `error`, `run_end` | 持久化到 `builder_turns.metadata` 或独立事件表 | 可重放 |

### 5.3 持久化事件表

```sql
CREATE TABLE run_events (
  id         BIGINT AUTO_INCREMENT PRIMARY KEY,
  event_id   VARCHAR(36)  NOT NULL UNIQUE,
  run_id     VARCHAR(36)  NOT NULL,
  thread_id  VARCHAR(36)  DEFAULT NULL,
  turn_id    BIGINT       DEFAULT NULL,
  sequence   BIGINT       NOT NULL,
  event_type VARCHAR(32)  NOT NULL,
  payload    JSON         NOT NULL,
  created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  INDEX idx_run_seq (run_id, sequence),
  INDEX idx_thread_seq (thread_id, sequence)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 5.4 SSE 重连协议

**前端发送：**
```
GET /builder/threads/{thread_id}/events?last_event_id=evt_123
```
或标准 SSE header：
```
Last-Event-ID: evt_123
```

**后端逻辑：**
1. 查询 `run_events WHERE thread_id = ? AND sequence > (SELECT sequence FROM run_events WHERE event_id = ?)`
2. 回放关键事件
3. 如果 run 仍在执行，接入实时 SSE 流
4. 如果 run 已结束，发送完所有事件后关闭

**SSE 输出格式：**
```
id: evt_456
event: draft_modified
data: {"sequence":43,"thread_id":"...","payload":{...}}

id: evt_457
event: run_end
data: {"sequence":44,"status":"completed"}
```

---

## 6. 结构化计划

### 6.1 计划模型

Builder 生成的修改方案从自由文本升级为结构化 JSON：

```go
// internal/builder/model/plan.go

type BuilderPlan struct {
    PlanID          string          `json:"plan_id"`
    Summary         string          `json:"summary"`
    TargetAgentID   string          `json:"target_agent_id"`
    Operations      []PlanOperation `json:"operations"`
    OntologyChange  bool            `json:"ontology_change"`
    RequiresPublish bool            `json:"requires_publish"`
}

type PlanOperation struct {
    Type        string `json:"type"`         // update_node | add_node | remove_node | add_edge | remove_edge | update_config
    NodeID      string `json:"node_id,omitempty"`
    EdgeID      string `json:"edge_id,omitempty"`
    Description string `json:"description"` // 人类可读描述
    Patch       any    `json:"patch"`       // 具体修改内容 (JSON Patch 或完整值)
}
```

### 6.2 HITL 确认的是计划对象

```
Builder LLM 输出结构化 plan
  → 存入 builder_turns.metadata.plan
  → SSE 发送 plan_created 事件 (含 plan JSON)
  → 前端渲染为可读的操作列表 + diff 预览
  → 用户确认/拒绝/修改
  → resume 携带 decision + 可选修改
  → Builder 按 plan 执行
  → 执行后发送 plan_applied 事件 (含实际 diff)
```

### 6.3 计划 vs 实际 diff 对比

执行完成后，记录实际变更：

```json
{
  "plan_id": "plan_001",
  "applied_at": "2026-08-21T10:30:00Z",
  "actual_diff": {
    "nodes_modified": ["answer"],
    "nodes_added": [],
    "nodes_removed": [],
    "edges_modified": []
  },
  "deviation": false
}
```

如果实际执行与计划有偏差（`deviation: true`），标记供审计。

---

## 7. 对话分支 (Fork)

### 7.1 数据模型

在 `builder_threads` 和 `builder_turns` 基础上增加分支支持：

```sql
ALTER TABLE builder_threads
  ADD COLUMN parent_thread_id VARCHAR(36) DEFAULT NULL COMMENT '分支来源',
  ADD COLUMN fork_turn_id     BIGINT      DEFAULT NULL COMMENT '从哪个 turn 分支',
  ADD INDEX idx_parent (parent_thread_id);
```

### 7.2 分支语义

```
Thread A: [turn1] → [turn2] → [turn3(plan)] → [turn4(applied)]
                                    │
                                    └── Fork → Thread B: [turn3'(alt plan)] → [turn4'(applied)]
```

- **分支时机**：用户对方案不满意时，从确认前的 turn 创建分支
- **分支操作**：复制 `thread` 记录，`fork_turn_id` 指向分支点，后续 turns 独立
- **历史共享**：`fork_turn_id` 之前的 turns 在原 thread 中，通过 parent 链追溯
- **选择应用**：用户选定一个分支的结果作为最终版本

### 7.3 API

```
POST /builder/threads/{thread_id}/fork
```

**Request:**
```json
{
  "fork_after_turn_id": 123,
  "title": "尝试另一种方案"
}
```

**Response:**
```json
{
  "thread_id": "new-thread-uuid",
  "parent_thread_id": "original-thread-uuid",
  "fork_turn_id": 123
}
```

### 7.4 前端展示

```
┌─────────────────────────────────────────┐
│  Thread A (主线)                         │
│  ├── turn 1: 用户需求                   │
│  ├── turn 2: Builder 分析               │
│  ├── turn 3: 方案 A (已应用)            │
│  └── turn 4: 完成                       │
│                                         │
│  ┌── 分支 B (从 turn 2 fork)            │
│  │   ├── turn 3': 方案 B               │
│  │   └── turn 4': 完成                  │
│  └──────────────────────────────────────│
└─────────────────────────────────────────┘
```

用户可以在分支间切换查看，选择最终要保留的结果。Agent 发布版本历史记录"成品"，Builder Thread 分支记录"决策过程"。

---

## 8. 任务预算与看门狗

### 8.1 Turn 级别资源限制

```sql
ALTER TABLE builder_turns
  ADD COLUMN budget JSON DEFAULT NULL COMMENT '资源预算与消耗';
```

Budget JSON 结构：

```json
{
  "deadline_at": "2026-08-21T10:40:00Z",
  "max_tool_rounds": 20,
  "tool_rounds_used": 5,
  "token_budget": 100000,
  "tokens_used": 23456,
  "max_mutations": 10,
  "mutations_used": 2,
  "status": "running"
}
```

### 8.2 预算配置

```go
// internal/builder/model/budget.go

type TurnBudget struct {
    DeadlineAt    time.Time `json:"deadline_at"`
    MaxToolRounds int       `json:"max_tool_rounds"`  // LLM↔tool 往返上限
    TokenBudget   int64     `json:"token_budget"`     // token 消耗上限
    MaxMutations  int       `json:"max_mutations"`    // 写操作次数上限
}

// 默认配置
var DefaultBuilderBudget = TurnBudget{
    // DeadlineAt: 动态计算 = now + 10min
    MaxToolRounds: 30,
    TokenBudget:   200000,
    MaxMutations:  20,
}
```

### 8.3 后端强制执行

在 `executeGraph` 或 Agent 节点的 tool loop 中检查：

```go
func (s *Service) checkBudget(run *graphRun, budget *TurnBudget) error {
    if time.Now().After(budget.DeadlineAt) {
        return ErrBudgetTimeout
    }
    if budget.ToolRoundsUsed >= budget.MaxToolRounds {
        return ErrBudgetToolRounds
    }
    if budget.TokensUsed >= budget.TokenBudget {
        return ErrBudgetTokens
    }
    if budget.MutationsUsed >= budget.MaxMutations {
        return ErrBudgetMutations
    }
    return nil
}
```

**超限处理：**
- 超时/超量 → 设置 run status = `budget_exceeded`
- SSE 发送 `budget_exceeded` 事件
- 已执行的修改保留（不回滚），但停止继续执行
- 用户可选择：延长预算继续、确认当前结果、撤销所有修改

### 8.4 前端看门狗保留为 UI 层

前端 10 分钟看门狗保留用于 UI 提示（"执行较久，是否继续等待？"），但不再作为唯一终止手段。实际终止由后端 `deadline_at` 控制。

---

## 9. 完整数据模型总览

```
┌──────────────────────────────────────────────────────────────┐
│  builder_threads                                              │
│    thread_id, user_id, target_agent_id, status, title         │
│    parent_thread_id, fork_turn_id                            │
├──────────────────────────────────────────────────────────────┤
│  builder_turns                                                │
│    thread_id, role, content, metadata(plan, budget), ...      │
├──────────────────────────────────────────────────────────────┤
│  builder_approvals                                            │
│    thread_id, turn_id, operation_type, plan_json, decision    │
├──────────────────────────────────────────────────────────────┤
│  agent_edit_leases                                            │
│    agent_id, thread_id, owner_id, fencing_token, expires_at   │
├──────────────────────────────────────────────────────────────┤
│  run_events                                                   │
│    event_id, run_id, thread_id, sequence, event_type, payload │
├──────────────────────────────────────────────────────────────┤
│  chats / chat_messages (见前置文档)                            │
├──────────────────────────────────────────────────────────────┤
│  ontofly_agent_definitions (改造: +owner_id, +owner_type)     │
└──────────────────────────────────────────────────────────────┘
```

---

## 10. API 端点汇总

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/runs/{run_id}/interrupt` | 服务端中断运行 |
| POST | `/builder/threads/{id}/fork` | 对话分支 |
| GET | `/builder/threads/{id}/events?last_event_id=` | 事件重放 / SSE 重连 |
| POST | `/agents/{id}/lease` | 获取编辑租约 |
| PUT | `/agents/{id}/lease/renew` | 续租 |
| DELETE | `/agents/{id}/lease` | 释放租约 |
| GET | `/agents/{id}/lease` | 查看租约状态 |

（Builder thread CRUD 和 Chat CRUD 见前置文档）

---

## 11. 实施优先级

| 阶段 | 内容 | 依赖 | 预估 |
|------|------|------|------|
| **P1** | Run Registry + `/interrupt` 端点 | 无 | 2d |
| **P2** | 事件可重放 (run_events 表 + SSE Last-Event-ID) | P1 | 3d |
| **P3** | 编辑租约 (lease 表 + API + draft 接口校验) | 前置文档 P4 | 2d |
| **P4** | 操作审批策略 (policy + approvals 表 + Builder tool 拦截) | P2 | 3d |
| **P5** | 结构化计划 (plan model + Builder prompt 改造 + 前端渲染) | P4 | 3d |
| **P6** | 任务预算与看门狗 (budget model + executor 检查) | P1 | 2d |
| **P7** | 对话分支 (fork API + 前端分支 UI) | 前置文档 P3 | 2d |

**建议执行顺序**：P1 → P2 → P6 → P3 → P4 → P5 → P7

理由：P1/P2/P6 是运行时基础设施，解决的是"不可控"问题；P3 解决多用户冲突；P4/P5 是 Builder 体验提升；P7 是锦上添花。

---

## 12. 开放问题

1. **审批策略可配置性**：默认策略硬编码是否足够？是否需要管理员在 UI 上调整各操作类型的策略？
2. **事件存储量**：run_events 表增长较快，保留策略是什么？建议 30 天后归档到冷存储。
3. **分支深度**：是否允许从分支再 fork？建议首期限制一层。
4. **预算值的合理性**：`max_tool_rounds: 30`, `token_budget: 200000` 需要根据实际运行数据调整。
5. **租约续租失败**：如果 Builder workflow 执行中续租失败（网络问题），是否应该中断执行？建议给 30s 宽限期。
