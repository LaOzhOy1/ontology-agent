# 交接文档：本体服务独立化 + AlitaSense 接入

> 交接人：竹子（AI 辅助实施）
> 日期：2026-08-18
> 项目状态：**两条工作线主体功能已开发完成、通过测试并按功能提交到本地 `master`**。剩余少量收尾项，见"七、待办清单"。

---

## 一、这次做了什么（两条并行工作线）

### 工作线 A：本体服务独立化

把本体能力（OWL 解析、R2RML 映射、能力编译、规则引擎）从 Agent 主服务（8080）拆为独立进程（8081），以 **MCP Server**（JSON-RPC 2.0 over HTTP）形式对外提供 3 个工具，Agent 侧通过扩展的 MCP HTTP transport 动态接入。

- 方案文档：`.claude/plans/refactor-ontology-service.md`
- 规则引擎规格（64 条验收标准）：`docs/rule-engine-implementation-spec.md`

### 工作线 B：AlitaSense 平台基础接入

OntoFly 作为 AlitaSense 子应用：Manager 网关注入 EdDSA 短期 JWT，OntoFly 验证取身份；不建登录页。**LLM 代理接入已按 2026-08-18 决策延期**，当前继续使用 OntoFly 本地配置的 DeepSeek/OpenAI/Anthropic provider。**Teiid 数据源接入已确认不做**（业务不涉及）。

- 方案文档：`.claude/plans/alitasense-integration.md`（v2，对照 Ontowing 实际实现）
- 参考仓库（**只读，别改**）：
  - `/Users/zhuzi/GolandProjects/alita-manager` — proto 源 `api/proto/alitasense/appdata/v1/appdata.proto`，Go stub `pkg/appdata/v1/*.pb.go`
  - `/Users/zhuzi/GolandProjects/ontowing/backend/django_api/api/` — Python 参考实现（`manager_appdata.py`、`manager_llm.py`、`manager_application_auth.py`、`alitasense_registration.py`）

---

## 二、架构总览（改造后）

```
浏览器 ──► Manager 网关(部署模式) ──JWT──► Agent 服务 :8080 ─┬─ MCP/HTTP ──► 本体服务 :8081
           (本地模式直连 5173→8080)                          │   POST /mcp (tools/list|call)
                                                             └─ 直连本地配置的 DeepSeek/OpenAI/Anthropic Provider

本体服务 :8081
├── POST /mcp                     MCP 工具端点（X-API-Key 鉴权）
│     ├── get_query_context       语义上下文检索（规则增强后 catalog）
│     ├── validate_sparql         SPARQL 白名单+黑名单校验
│     └── execute_sparql          二次校验后经 Ontop 执行
├── GET/POST /ontologies...       管理 REST（摄取/artifacts/capabilities?apply_rules=true）
├── GET/POST/PUT/DELETE /rules    业务规则 CRUD + preview
└── GET /health
```

---

## 三、工作线 A 交付清单（已完成，含测试）

| 模块 | 位置 | 要点 |
|------|------|------|
| 规则引擎 | `internal/rule/{model,engine,repo,handler}` | 两阶段执行（扩展先、收窄后，收窄不可被覆盖）；JSON 深拷贝保证 catalog 不可变；`EnhanceCatalog` 是唯一公共入口 |
| 共享查询逻辑 | `internal/ontology/query/` | 从 `skill/service/ontology.go` 抽取（删了约 550 行），**SPARQL 安全校验全仓只此一份**，skill handler 改为委托 |
| MCP 协议层 | `internal/mcpserver/` | JSON-RPC 2.0：initialize/tools/list/tools/call；工具错误走 `isError:true`（HTTP 仍 200），协议错误才用 error 字段 |
| 3 个工具 | `internal/ontology/tool/` | `get_query_context`/`validate_sparql`/`execute_sparql`；规则经 `EnhanceCatalog` 应用；`execute_sparql` 缺 capability_id 时降级为只读检查+黑名单（纵深防御不失效） |
| 本体服务入口 | `cmd/ontology/main.go` + `configs/ontology-service.json` | 端口 8081，配置支持 `${VAR}` 环境展开 |
| HTTP transport | `internal/agentrun/service/mcp_http.go` | `MCPServerConfig` 加 `transport/url/api_key/timeout_ms`，空 transport=stdio 向后兼容 |
| 参数自动注入 | `internal/agentrun/service/service.go` | `CallTool` 唯一调用点注入 ontology_id/version/mapping_ids；按工具 inputSchema 参数名匹配（不硬编码 serverID）；已有值不覆盖 |
| OntologyBinding | `internal/agentdsl/{model,dto}` | `AgentDefinition.ontology_binding`（顶层）；StoreRepository 会为 default namespace 的旧 `OntologyRef` 补写 binding，同时保留旧字段供过渡 |
| 前端 | `web/ontology-graph.js`、`architecture-banner.js`、`ontology-binding.js`、`rule-config.js` | 本体管理页 5 tab（本体 force 图/映射二分图/能力图/规则/权限预留）；D3 已 vendor 到 `web/vendor/`；绑定面板写入 dsl 顶层 `ontology_binding`；本体管理请求固定走 Agent 同源 `/api/ontologies`、`/api/rules` |
| 本体管理代理 | `internal/ontology/proxy/` + `cmd/api/main.go` | Agent 服务验证 Manager JWT 后代理到内部 8081；admin 可写，user 只读；剥离用户 JWT/Cookie 并注入内部 `X-API-Key` |

**关键约束（后续开发不要破坏）**：
- 运行时规则应用唯一入口在 `internal/workflow/service/executor.go`（grep `EnhanceCatalog` 可验证，除测试和 rule 包外只有这一处）
- `capabilities?apply_rules=true` 仅供管理端预览，不是运行时路径
- mapping_ids 当前语义 = TriplesMapID 过滤（数据模型没有文件级映射 ID）

## 四、工作线 B 交付清单（已完成，含测试）

| 模块 | 位置 | 要点 |
|------|------|------|
| JWT 中间件 | `internal/auth/` | 纯标准库 EdDSA 验证（无第三方 JWT 库）；iss/aud/application_code/token_type 精确匹配；寿命 ≤60s；roles 唯一；`typ=JWT` 强制；nbf/iat 容忍 30s 时钟偏差（exp 严格）；未知 kid 单次刷新；JWKS 挂了失败关闭 |
| 应用注册 | `internal/registration/` | 健康端点 `/_alitasense/v1/health` 精确 204；注册 POST 幂等键 `ontofly-reg-<spec_revision>`；201/400/409/422/503 分支处理；422 固定 30s 重试，503/网络错误全抖动退避（1s→30s） |
| 前端 base path | `web/base-path.js` | `/apps/ontofly/` 子路径推导；部署模式 `credentials:'include'`、不带 X-API-Key、401 跳 `/`；本地模式行为不变；SSE `Accept: text/event-stream` 精确声明 |

**明确延期：AlitaSense LLM 代理**。本轮不包含 `OpenLLMExecution`/`CompleteLLM`、`llm_credential_id`、`GET /llm-credentials`、AppData gRPC 客户端或 `alitasense` model provider。部署模式和本地模式都继续使用 `/model-providers` 暴露的本地 provider 清单及凭据配置。

延期原因是当前平台 `CompleteLLMResponse` 只有文本和 token 统计，没有 `tool_calls`。OntoFly 的 Agent 节点依赖原生工具轮驱动 Skill/MCP；在协议扩展前接入会造成带工具节点静默退化为纯文本生成。重新启动此项前，必须先与平台方确认 tool calling 协议和完整的多轮调用语义。

**总开关**：`ALITASENSE_ENABLED`。本体管理代理始终要求 JWT 用户上下文，即使服务运行在本机也必须通过 dev-109 Manager 认证入口访问；8081 仅供内部服务调用和后端开发联调，不作为浏览器入口。

## 五、本地运行

```bash
# 后端进程（顺序无关）
go run ./cmd/api                              # Agent 服务 :8080，需配置 dev-109 AlitaSense 认证
go run ./cmd/ontology                         # 内部本体服务 :8081（不直接暴露给浏览器）

# 浏览器从 dev-109 Manager 的 /apps/ontofly/ 入口访问；不要直连 8081。

# demo 本体数据（若 registry 为空需重新摄取；文件在项目文档约定位置）
# ~/GolandProjects/OntoBiz/合并new4.ttl + kk_fixed.ttl → POST :8081/ontologies/ingest
```

## 六、验证命令

```bash
go build ./... && go vet ./... && go test ./...      # Go 全量
node --test web/*.test.mjs                            # 前端（当前 116 个用例）

# MCP 联调（需先起 8081）
ONTOLOGY_MCP_LIVE_URL=http://localhost:8081/mcp \
ONTOLOGY_MCP_LIVE_API_KEY=ontology-dev-key \
go test ./internal/agentrun/service/ -run TestMCPHTTPTransportAgainstLiveOntologyService -v

# 规则引擎单一入口自查
grep -rn "ApplyRules\|EnhanceCatalog" internal/ --include=*.go | grep -v _test | grep -v "internal/rule/"

# 冒烟截图参考：output/playwright/*.png（onto-* / p4-* / p5-* 系列）
```

## 七、待办清单（接手后按序做）

1. **推送当前提交**：本地 `master` 已按功能拆分提交，推送前先确认远端没有新增提交；若有则 `git pull --rebase` 后再推送。延期的 LLM 代理代码未进入提交。
2. **部署模式本体 API 联调**：确认 Manager 将 `/apps/ontofly/api/ontologies`、`/apps/ontofly/api/rules` 保留 `/api/...` 路径转发到 Agent 8080；Agent 再转发内部 8081。
3. **部署清单**：补齐 Manager 网关所需的应用部署配置和 `ONTOLOGY_SERVICE_BASE_URL`/`ONTOLOGY_SERVICE_API_KEY` Secret。LLM AppData sidecar 不在本轮部署范围内。
4. **本体服务 P5 清理**（方案 Phase 3 遗留）：只有同时满足以下条件才能删除旧 skill 本体 handler、`ontologyToolRuntime` 和 Agent 服务对 `internal/ontology`/`internal/rule` 的 import：持久化记录均已有 `ontology_binding`；所有依赖本体的 Agent 节点均绑定 `ontology-service` MCP；default namespace demo 的查询上下文、校验、执行工具完成端到端验证；至少一个发布周期内没有 legacy 路径调用；迁移前存储已备份并验证可回滚。
5. **Capability→QuerySurface 重命名**（未开始）：`docs/refactor-capability-to-query-surface.md` 有完整映射表和 sed 命令，预估 5 小时。注意覆盖本轮新增文件（`internal/ontology/tool`、`web/ontology-graph.js` 等）。重命名后已存储 artifact 需重新摄取。
6. **AlitaSense 真实环境联调**：本地没有 Manager，JWT/注册均按契约 + mock 测试；上真实环境需重点验证 JWKS ETag 语义和 registration 响应码。LLM gRPC 联调延期。

## 八、已知坑

- `cmd/api` 启动时 `ValidateBindings` 要求 `configs/app.json` 的 `mcp_servers` 与 `configs/ui_catalog.json` **严格一一对应**，只改一边会启动失败。
- 本体管理 REST API 只从 Agent 的 `/api/ontologies`、`/api/rules` 暴露；代理要求 AlitaSense JWT，admin 可写、user 只读，8081 只校验内部 API Key。
- 本体 MCP Handler 只接受 `application/json`，body 上限 8 MiB，并要求配置的 `X-API-Key`；不要绕过该内部边界直接暴露 8081。
- MCP 运行时能力目录按 ontology/version/排序后的 mapping_ids 缓存；ontology ingest 精确失效，规则增删改或启停会清空缓存。
- `web/workflow-state.js` 序列化 dsl 是**显式挑字段**的，Agent 定义加新字段必须同步这里（ontology_binding 已加）。
- `cmd/api` 的 loadConfig **不做** `${VAR}` 环境展开（`cmd/ontology` 做），所以 `configs/app.json` 里 ontology-service 的 api_key 是明文 dev key。
- 种子 agent（`examples/default_data_query_agent.json`）的 `query_plan` 节点已加 `mcp_server_ids: ["ontology-service"]`——**本体服务不在线时该节点会报错**，属预期。
- deepseek provider 已改为分阶段超时 + 120s 空闲看门狗（流式不再被 60s 总超时掐断）；openai/anthropic 两个 provider 仍是旧的 60s 整体超时模式，如启用它们需照 deepseek 修。
- 平台 LLM 代理当前缺少 `tool_calls` 返回能力，不能满足 OntoFly 的 Skill/MCP 工具轮；在平台协议补齐前不要恢复该 provider。
- 本机代理环境（http_proxy/TUN）会让连已关闭 localhost 端口的 TCP 挂起而非拒绝，写网络失败类测试时用注入 RoundTripper 错误的方式模拟（`internal/registration` 有先例）。

## 九、Git 状态

- 分支 `master` 基于远端 `e8eab41`，本地新增以下功能提交：
  - `dbc1423 feat(ontology): expose standalone MCP service`
  - `8731778 feat(web): integrate ontology binding and deployed paths`
  - `2c9952f feat(alitasense): add JWT auth and app registration`
  - `b6f80a0 fix(mcp): propagate request identity safely`
  - `41f0a6c fix(mcp): enforce JSON request boundaries`
  - `0d08439 perf(ontology): cache runtime capability catalogs`
  - `37a9bf9 fix(agentdsl): migrate legacy ontology bindings`
  - `6fad1d9 feat(ontology): proxy management API through agent`
  - `98624f0 fix(web): route ontology management through agent`
- 本交接文档单独作为 docs 提交；上述提交尚未推送。
- `output/playwright/*.png` 冒烟截图为验证产物，未跟踪，不入库。
- 推送前执行 `git fetch` 并确认远端是否新增提交；有变化时先 rebase。
