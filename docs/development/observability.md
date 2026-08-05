# 运行日志与调用链规范

运行日志、节点调试记录和调用链必须来自同一份后端运行事件。前端不得根据画布状态伪造成功日志，也不得维护一套与工作流事件重复的日志模型。

## 数据源与持久化

工作流执行器对每个节点发出 `started`、`completed`、`failed` 或 `waiting_human` 生命周期事件。Agent 模型输出期间还可以发出瞬态 `text_delta` 事件。生命周期事件同时用于：

- 调试接口的 SSE 实时展示；
- `internal/observability` 持久化；
- 节点“上次运行”详情；
- 首页运行日志和调用链查询。

`text_delta` 使用 `type=text_delta`、`status=streaming` 和 `delta` 文本片段，经调试接口 SSE 立即 flush。工具调用进入下一轮模型生成时，`text_reset` 通知前端丢弃上一轮临时文本。两类事件只服务当前连接的实时 UI，不写入 observability 仓储，也不进入运行摘要或历史调用链；对应 Agent 的 `completed` 事件仍保存完整 `output` 和 `process`，作为最终结果与审计数据源。反向代理必须禁用该响应的缓冲，客户端断开时事件发送必须响应请求 Context 取消，不能阻塞执行协程。

事件的稳定关联字段为：

```text
run_id      一次工作流或单节点执行的唯一标识
agent_id    发起运行的应用；新事件必须写入
node_id     节点标识
node_type   节点类型
status      节点生命周期状态
timestamp   UTC 事件时间
duration_ms 节点完成、失败或等待人工前的耗时
```

`input`、`output`、`process` 和 `error` 保存调试信息，其中 `process` 是 LLM、Skill、MCP 或控制节点的结构化调用过程。旧 JSONL 事件可能没有 `agent_id`；它们仍可通过 `run_id` 查询，但不能命中应用筛选。

本地开发默认使用 `trace_store_path` 指定的 JSONL 文件。文件仓储允许全量扫描，仅适用于本地和小规模部署。生产仓储必须为 `run_id`、`agent_id`、`node_id`、`status`、`timestamp` 建索引，并保留相同的 Service 契约。

## 运行级聚合

运行列表不是额外写入的摘要表，而是由节点事件投影得到：

- `started_at`：该 Run 最早事件时间；
- `updated_at`：该 Run 最晚事件时间；
- `duration_ms`：两者时间差；
- `node_count`：不同 `node_id` 数量；
- `input`：按时间排序后第一个非空输入；
- `output`：按时间排序后最后一个非空输出；
- 节点状态以同一节点的最后一条事件为准。

运行状态优先级为：失败 > 等待人工 > 运行中 > 成功。存在最终状态为 `failed` 的节点时 Run 为失败；否则存在 `waiting_human` 时为等待人工；否则存在 `started` 时为运行中；其余为成功。

## 查询 API

### 运行列表

```http
GET /logs/runs
```

查询参数：

| 参数 | 语义 |
| --- | --- |
| `agent_id` | 精确匹配应用 ID |
| `run_id` | 不区分大小写的包含匹配 |
| `node_id` | Run 中必须出现该节点 |
| `status` | `completed`、`failed`、`running`、`waiting_human` |
| `start` / `end` | RFC3339，按 Run 的 `started_at` 筛选 |
| `page` | 从 1 开始，默认 1 |
| `page_size` | 默认 20，最大 100 |

结果按 `started_at` 从新到旧排序，返回 `runs`、`total`、`page` 和 `page_size`。

### 运行详情

```http
GET /logs/runs/{run_id}
```

返回运行摘要和按 `timestamp` 升序排列的全部 `events`。详情页必须用这些事件配对节点开始和终态事件；同一节点恢复执行时允许形成多个步骤。

原有接口继续兼容：

```http
GET /runs/{run_id}/trace
```

所有接口遵守项目 `X-API-Key` 鉴权规则。

## 前端交互规范

首页只提供“日志查询”入口，进入统一的可观测性工作台；“调用链路”作为工作台内部的查询模式，不在首页重复提供入口：

- 筛选项包括应用、状态、时间范围、Run ID 和节点 ID；
- 左侧列表展示 Run ID、应用、开始时间、状态、耗时和节点数；
- 右侧详情采用“结果 / 详情 / 调用链”三个页签；
- 调用链节点展示状态、时间、耗时、输入、输出、错误和 `process`；
- 切换到调用链模式时应聚焦 Run ID 搜索，并在精确匹配后自动打开详情；
- 页面固定文案必须同时提供 `zh-CN` 与 `en-US`；
- 请求失败、空结果和旧日志缺少应用字段必须有明确状态，不得生成演示数据。

数据转换放在 `web/observability.js`，DOM 生命周期放在 `web/run-logs-view.js`，网络请求只放在 `web/api.js`。不得把聚合、时间范围或事件配对逻辑继续写入 `app.js`。

## 安全与运维

运行事件可能包含用户输入、模型输出和工具参数。正式部署前必须根据业务敏感级别增加字段脱敏、访问审计和保留期限；不得记录 API Key、Authorization Header 或 Provider 凭据。删除与归档策略属于仓储实现，不应改变查询 DTO。

## 验证要求

改动运行事件或查询接口时至少验证：

- 新事件包含 `agent_id`，旧事件仍可读取；
- 聚合状态、排序、筛选和分页；
- 详情事件按时间排序，未知 Run 返回 404；
- 前端时间范围、事件配对、耗时格式和 API 路径；
- 中英文静态与动态文案完整；
- `make check` 全量通过。
