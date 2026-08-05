# OntoAgent 编排引擎 · 第一期实现文档

> 本文是第一期历史实现计划。模型 Provider 章节已经由 `../model-provider-guide.md` 取代；当前代码支持 Anthropic Messages、OpenAI Responses 和 DeepSeek Chat Completions，新增模型和 Provider 必须遵循新规范。

> 本文档把已确认的产品架构图落地为可执行的开发里程碑。全新项目,从零搭建,不迁移/不依赖任何既有代码。
>
> 依据的架构图(均在本目录):
> - `../architecture/infrastructure.html` —— 网络拓扑 / 技术选型 / K8s 部署方案
> - `../architecture/orchestration-engine.html` —— 引擎内部逻辑分层(L1-L4)+ 横切关注点 + 图C并行节点调度
> - `../architecture/agent-node-dsl.html` —— 图A(Agent 节点内部结构)+ 图B(DSL 草稿发布)
>
> `../architecture/legacy-overview.html` 是早期业务向草图,已被上述三份取代,**不作为实现依据**。

## 技术栈与约束(贯穿全部里程碑)

- 语言:Go 纯原生,不引入编排框架
- 模型 Provider:第一期仅实现 Claude Adapter,其余 provider 是接口预留位,不实现
- 持久化:Postgres 作为引擎主存储(Agent DSL/会话历史/执行记录),任意运行实例直接读写,不做本地状态
- 分布式缓存:Redis(可选,仅用于降低发布态 DSL 的读延迟,不是正确性依赖)
- 引擎需支持执行过程的 SSE 事件流输出,供前端消费实时执行轨迹
- 节点类型:仅 Trigger / Agent / End 三种,不实现 Classifier/IfElse/SkillCall 等独立节点——分流逻辑收进 Agent 内部由模型自主决策
- 不耦合任何具体业务系统(alitasense、SPARQL、KYB 等一律不出现在引擎代码里,业务方基于 M4 的 Skill 接口自行接入)

### Go 目录结构规范

全部 Go 代码遵循项目开发规范:标准 Go Project Layout,按业务域分层,域内强制单向调用 `handler → service → repo`,禁止跨层调用,禁止全局函数(结构体+依赖注入),所有业务方法首参数 `ctx context.Context`,错误必须捕获判断并打日志,命名规范(小写下划线文件名、大驼峰结构体、小驼峰变量),注释完整。

**目录切分方式:域内分层**——引擎按业务域划分顶层目录,每个域下自建 `handler/service/repo/model/dto` 五个子目录,域间不跨目录直接调用,只通过各自 service 的导出接口交互:

```
internal/
├── workflow/         # 工作流执行域(DAG调度、节点执行、图结构)
│   ├── handler/
│   ├── service/
│   ├── repo/
│   ├── model/
│   └── dto/
├── skill/            # Skill 注册与分发域
│   └── {handler,service,repo,model,dto}/
├── agentrun/         # Agent 运行时域(function-calling循环、HITL状态机)
│   └── {handler,service,repo,model,dto}/
├── session/          # 会话记忆域
│   └── {handler,service,repo,model,dto}/
├── agentdsl/         # Agent DSL 草稿发布域
│   └── {handler,service,repo,model,dto}/
└── observability/    # 可观测性域(执行轨迹)
    └── {handler,service,repo,model,dto}/
pkg/
├── logger/           # 日志封装
├── postgres/         # Postgres 连接封装
├── redis/            # Redis 工具(可选缓存用)
└── response/         # 统一返回体封装
```

`cmd/` 只做初始化(配置加载、组件初始化、启动服务),不写业务逻辑。以下各里程碑给出的目录落点均遵循此结构。

---

## M1 · 执行内核跑通

**目标**:一次 HTTP 请求,经 Trigger→Agent→End 顺序执行,Agent 节点单轮调用 Claude,返回结果。全链路打通,可用 curl 演示。同时支持单节点调试运行和 SSE 流式返回。

**范围内**
- `internal/workflow/handler`:HTTP Server,鉴权中间件(JWT 或 API Key 二选一先落一种),请求路由到工作流实例
- `internal/workflow/service`:DAG 执行器,本期只需支持线性链(Trigger→Agent→End),拓扑排序逻辑可以先写全(为 M3 铺路)但只测试线性场景
- `internal/agentrun/service`:Adapter 接口 + ClaudeAdapter 实现,单轮调用(不带 tools 参数)
- `internal/workflow/repo` + `internal/agentdsl/repo`:Postgres 连接与建表(agent_definitions 表结构可以先按 M7 的字段预留,但本期只读一条本地 JSON 文件,不走草稿发布逻辑)
- DSL 加载:从本地 JSON/YAML 文件读一份 Agent 定义(node 列表 + Claude 的 model/prompt 配置),不提供编辑 API
- 单节点调试运行接口:允许单独触发某个节点执行,不用跑全图
- 运行接口支持 SSE 流式返回(节点开始/结束事件),为 M8 的可观测性和前端 F2 铺路

**范围外**
- 并行调度(M3)、Skill/MCP 工具(M4/M5)、HITL(M6)、多轮记忆(M2)、DSL 编辑/发布 API(M7)

**关键设计点(对应架构图区域)**
- `../architecture/orchestration-engine.html` 主图 L1(接入层三个方框:HTTP/gRPC Server含SSE流式响应、鉴权中间件、请求路由)+ L2(DAG 调度器、节点执行器,Trigger/Agent/End 三节点)
- `../architecture/agent-node-dsl.html` 图A"模型适配层"区块:Adapter 接口 + ClaudeAdapter,其他 provider 留空实现(编译期占位,不接线上逻辑)
- AgentConfig 结构:先只包含 provider、model_id、system_prompt、temperature 等 Claude 专属字段,不做"动态 Schema 渲染"(那是前端配置面板的事,后端只要 Adapter 各自定义好自己的 Config struct + JSON tag)

**验收标准**
- `curl -X POST /agents/{id}/run -d '{"input":"你好"}'` 能拿到 Claude 的单轮回复
- `curl -X POST /agents/{id}/nodes/{node_id}/run` 能单独触发一个节点执行
- 用 `curl -N` 观察运行接口的 SSE 输出,能看到 Trigger→Agent→End 三个节点各自的开始/结束事件

---

## M2 · 会话记忆(多轮,不压缩)

**目标**:同一个 session_id 连续发两次请求,第二次请求里模型能看到第一次的对话历史。

**范围内**
- `internal/session/{handler,service,repo,model,dto}`:消息读写接口,存 Postgres(session_messages 表:session_id、role、content、tool_calls、created_at)
- Agent 节点执行时:读该 session 全部历史 → 拼进 messages → 调用模型 → 把本轮 user+assistant 消息写回
- 长期记忆/能力说明作为独立的追加消息轮次插入,不改写 system prompt——这样能保住模型侧的 prompt 缓存前缀命中率,几乎零成本

**范围外**
- 摘要/裁剪/滑动窗口压缩。**已知风险需在代码注释里显式标注**:长会话会顶到模型上下文窗口上限,当前阶段不处理,留后续迭代

**关键设计点**
- `../architecture/agent-node-dsl.html` 图A"上下文记忆(Session Memory)"区块:session 内全量追加,每轮调用时全部历史随 messages 一起发给模型;长期记忆用独立追加轮次而非改写 system prompt

**验收标准**
- 两次 curl 请求带同一个 session_id,第二次请求里问"我刚才说了什么",模型能正确复述第一轮的输入

---

## M3 · 并行节点调度(fan-out / fan-in)

**目标**:一份 DSL 定义里有 3 个互不依赖的 Agent 节点分支,DAG 调度器并发执行这 3 个分支,全部完成后汇聚到 End 节点。

**范围内**
- DAG 调度器:拓扑排序识别无依赖边的节点集合,对该集合内节点各起一个 goroutine 并发执行
- 每个并行分支独立 ExecutionContext(Scratch 变量隔离,互不覆盖写)
- Fan-in 汇聚:等待全部前驱完成(或超时)才继续往下游节点走
- 失败语义:任一分支失败/超时时,按 DSL 声明的策略(fail_fast 整体失败 / best_effort 部分结果降级)处理——策略字段加进 DSL,不是引擎硬编码
- 并发上限:单实例并行度受配置项约束(如 max_parallel_nodes),避免并行分支同时打爆下游依赖(模型 API/外部服务)
- 执行过程通过 channel 持续吐出结构化事件(节点开始/结束/失败等),不是只在结束后落一行 trace——这是给前端 SSE 消费提供的实时数据源(呼应 M1 的 SSE 支持)

**范围外**
- 分支粒度的 HITL 中断恢复——M6 已明确 HITL 中断点不允许出现在并行分支内,因此不需要"按分支粒度记录中断状态"这套复杂机制

**关键设计点**
- `../architecture/orchestration-engine.html` 图C 全部内容:Trigger→Fan-out→[Agent A / Agent B / Agent C 并发]→Fan-in→End 的完整拓扑,以及"并行的是 Agent 节点分支,不是单个 Agent 内部的 function-calling 单轮调用"这条边界(M4/M5 引入 tool loop 后仍要保持这条边界不被破坏)
- 调度器的 fan-out/fan-in 设计方向已用生产级工作流引擎的通用调度范式验证过——每条并行分支起一个 goroutine、用 WaitGroup 汇合、执行事件转发进共享 channel

**验收标准**
- 3 个并行 Agent 节点分别打印各自开始时间,时间戳应重叠(证明确实并发,不是伪并发的顺序执行)
- 人为让其中一个分支报错,验证 fail_fast 和 best_effort 两种策略下 End 节点收到的结果分别符合预期

---

## M4 · Skill 抽象层

**目标**:Agent 节点能声明式绑定一组 Skill,function-calling 循环中模型可以调用这些 Skill,内置 1-2 个纯本地实现的示例 Skill(如"当前时间查询""简单计算器")验证全链路通。

**范围内**
- `internal/skill/{handler,service,repo,model,dto}`:
  - Registry(model 层):Skill 元数据存储,字段 name / description / parameters(JSON Schema) / handler_ref
  - Dispatcher(service 层):按 Skill 名路由到对应 Handler,执行前做通用前置校验(参数是否匹配 JSON Schema、Skill 是否在当前 Agent 的绑定列表内)——**不写任何具体业务规则**
  - 两类 Handler 接口:LocalHandler(纯 Go 函数实现)、ProxyHandler(转发到外部服务,本期只需要接口定义 + 一个占位实现,不接真实外部系统)
- 通用外部服务客户端(供 ProxyHandler 复用的 REST/gRPC 客户端骨架,带重试/超时),不指向任何具体业务系统
- Agent 节点的 function-calling 循环里,把绑定的 Skill 列表转成 tools 参数传给 Claude,模型返回 tool_use 时交给 Dispatcher 执行,结果拼回 messages 继续下一轮

**范围外**
- 任何具体业务 Skill 的真实实现(SPARQL 生成、KYB 校验等)——这些不属于编排引擎范畴,由业务方基于本层的 LocalHandler/ProxyHandler 接口自行接入,引擎代码里不能出现具体业务名词

**关键设计点**
- 主图 L3(Skill Registry / Dispatcher / 两类 Handler)
- Agent图A"AgentConfig · Skill 绑定列表"(skill_id[])+ "工具调用分发目标 · Skill Dispatcher"+ "function-calling 循环"步骤②③(tools 参数拼装、tool_call 分发执行)

**验收标准**
- Agent 配置里绑定"当前时间查询"Skill,用户问"现在几点",模型能正确触发 tool_use → Dispatcher 执行 → 返回准确时间
- 绑定列表里没有的 Skill,即使模型尝试调用也应被 Dispatcher 拒绝(验证前置校验生效)

---

## M5 · MCP 工具集成

**目标**:Agent 节点能绑定一个 MCP Server,启动时拉取其工具列表,和 Skill 一样进入 tools 参数,模型调用后正确分发到 MCP Client 执行。

**范围内**
- MCP Client Pool(归属 `internal/agentrun/service`):按 mcp_server_id 建立/复用连接,调用 list_tools() 拉取该服务器暴露的工具
- Agent 节点配置新增 mcp_server_id[] + 可选工具白名单(限制暴露给模型的工具子集)
- tool_call 分发逻辑扩展:模型返回的 tool_use 先判断来源(Skill 还是 MCP 工具),分别路由到 Skill Dispatcher 或对应 MCP Client

**范围外**
- MCP Server 自身的开发(假设已有现成 MCP Server 可连,验收时用官方示例 MCP Server 即可,不需要自己写一个业务 MCP Server)

**关键设计点**
- Agent图A"AgentConfig · MCP 工具绑定列表"+ "工具调用分发目标 · MCP Client Pool"
- 明确:Skill 和 MCP 工具在模型看到的 tools 参数里必须同构(都是 name+description+parameters),模型不区分来源,只有 Agent 内部分发时才区分目标

**验收标准**
- 连接一个官方示例 MCP Server(如 filesystem 或 fetch),Agent 能正确调用其工具并拿到结果
- 白名单限制生效:配置里排除某个工具后,该工具不出现在传给模型的 tools 参数里

---

## M6 · HITL(人机协同中断/续跑)

**目标**:function-calling 循环执行到某一步时可以中断,等待人工输入后从中断点继续,而不是重新跑一遍。

**范围内**
- `internal/agentrun/{handler,service,repo,model,dto}`:AgentRun 状态机,至少 running / waiting_human / completed / failed 四态
- 中断触发方式:先支持最简单的一种——某个 Skill/MCP 工具的 handler 返回"需要人工确认"的特殊结果时,循环挂起
- 快照持久化:中断时把当前完整 messages 历史 + 待确认的 tool_call 现场存入 Postgres
- 续跑 API:`POST /runs/{run_id}/resume` 携带人工输入,从快照恢复,继续下一轮 function-calling 循环
- **设计态约束**:HITL 中断点不允许出现在并行 Agent 分支内,校验阶段直接拒绝这类配置——采纳这条通用限制后,不再需要"按分支粒度记录中断状态、fan-in 等待某分支 waiting_human 中间态"这套复杂机制,是一次有效简化,不是偷工减料

**范围外**
- 复杂的人工审批流(多级审批、超时自动处理等)——只做最基础的"挂起→人工输入→续跑"闭环
- 并行分支内的 HITL(设计态已禁止,不存在这个场景)

**关键设计点**
- Agent图A"HITL(人机协同中断/续跑)"区块:循环中任一轮可中断为 waiting_human,持久化当前完整上下文快照,续跑时从快照恢复继续下一轮;并明确标注"HITL 中断点不允许出现在并行分支内"这条约束
- 主图"横切·会话与状态管理":工作流实例状态机快照(可恢复/可重放)

**验收标准**
- 触发一次 HITL 中断,重启进程后仍能通过 resume API 正确续跑(验证快照真正落盘,不是内存态)
- 在 DSL 里把 HITL 配置挂到并行分支的某个节点上,验证校验阶段直接拒绝该配置

---

## M7 · Agent DSL 草稿与发布

**目标**:替换 M1 的静态 JSON 文件,支持通过 API 编辑 Agent 的 DSL 草稿,发布后运行态生效,历史发布记录可追溯回滚。不支持多人实时协同编辑同一个 Agent(接受"同一时刻一人编辑"的限制)。

**范围内**
- `internal/agentdsl/{handler,service,repo,model,dto}`:
  - `agent_definitions` 表:agent_id · state(draft/published/archived) · dsl_content · published_at。每个 agent_id 对应一条 draft 记录 + 一条 published 记录 + N 条 archived 历史记录(不删除)
  - 编辑草稿:直接 UPDATE 草稿记录内容,不做并发校验——**接受的限制**:同一时刻只允许一人编辑同一个 Agent 草稿,并发编辑时后写覆盖前写
  - 发布(Publish)动作:① 读当前草稿内容 ② 把当前发布记录转为存档(保留内容与时间戳) ③ 新增一条发布记录,内容=刚读到的草稿 ④ 用刚发布的内容重置草稿记录
  - 回滚(Rollback)动作:选中某条历史存档记录,把其内容复制回草稿记录(不生成新记录,只覆盖草稿)
- 运行态读取路径:M1-M6 的 Agent 执行改为直接查询 Postgres 的发布记录,不再读本地静态文件;可选接一层 Redis 缓存降低读延迟(Publish 时主动刷新,未命中直接查 Postgres,不影响正确性)

**范围外**
- 实时多人协同编辑合并机制——本项目不需要,主动排除
- 草稿并发写冲突检测——按接受的限制处理,不做版本号/锁机制

**关键设计点**
- Agent图B 全部内容:编辑态(前端画布→API网关→DSL草稿发布服务→直接读写Postgres)与运行态(任意运行实例→直接查发布记录,Redis为可选加速)完全分离,运行态不受编辑并发影响

**验收标准**
- 两个并发请求编辑同一个 Agent 草稿,验证后写覆盖前写的行为符合预期(即验证接受的限制被正确实现,而非产生数据损坏或异常)
- Publish 后验证:旧发布记录被正确转为存档(带时间戳)、新发布记录内容正确、草稿记录被重置为刚发布的内容
- Rollback 到任意历史存档记录后,验证草稿记录内容被正确覆盖,历史存档记录数量不减少(只增不删)
- Publish 后立即发起一次 Agent 执行请求,确认读到的是最新发布内容

---

## M8 · 可观测性(执行轨迹)

**目标**:每个节点(Trigger/Agent/End,包括并行分支)的执行状态、耗时、输入输出可查询,数据结构对齐前端调试面板(时间线+可展开JSON)的展示需求,支持 SSE 增量推送。

**范围内**
- `internal/observability/{handler,service,repo,model,dto}`:结构化日志(每个节点执行的开始/结束事件,带 run_id/node_id/parallel_branch_id)
- 执行轨迹持久化:落 Postgres,字段覆盖 run_id / node_id / status / duration_ms / input_json / output_json
- 执行轨迹数据源于运行时事件流(M1/M3 的 channel 事件),不是只在结束后一次性落盘查询
- 只读查询 API:`GET /runs/{run_id}/trace`,返回该次执行全部节点的轨迹列表(体现并行分支的时间重叠);同一数据源支持 SSE 增量推送给前端(呼应 M1 的运行接口 SSE 输出)

**范围外**
- Metrics(Prometheus)、分布式追踪(OpenTelemetry)接入——架构图里提到但属于后续基础设施阶段,第一期只做本地结构化埋点+持久化+查询 API

**关键设计点**
- 主图"横切·可观测性/执行轨迹"区块:节点级执行轨迹(状态+耗时+输入输出JSON),直接对应前端 F2 调试面板/日志回放的数据源

**验收标准**
- 跑一次包含并行分支(M3)+ Skill调用(M4)+ HITL中断(M6)的完整流程,`GET /runs/{run_id}/trace` 返回的轨迹能完整还原这次执行的时间线,给前端可以直接渲染成调试面板
- 同一次执行过程中,通过 SSE 能实时收到节点级事件,不需要等执行完成后再查询

---

## F1 · 前端画布骨架

**目标**:基于节点式画布库搭建工作流编辑器,支持 Trigger/Agent/End 三种节点的拖拽编排,Agent 节点配置面板可编辑,支持保存草稿。

**依赖**:M1(执行内核,提供 DSL 结构参考)

**范围内**
- 画布组件:Trigger/Agent/End 三种节点形状组件 + 业务类型分发注册表(节点类型 → 渲染组件的映射)
- Agent 配置面板骨架,"模型配置"子区域做成 schema 驱动渲染——后端按 provider 暴露参数规则,前端一个通用组件按规则类型渲染 Switch/Select/Slider/InputNumber 等控件,不为每个 provider 单独写表单
- 保存机制:保留显式保存按钮，同时采用 800ms 防抖自动保存、内容 Hash 去重和串行写入；不做多人冲突合并 UI（M7 仍为后写覆盖前写）。运行与发布前必须等待最新草稿同步，完整约束见 `../development/draft-lifecycle.md`

**范围外**
- 调试运行与执行轨迹展示(F2)、Skill/MCP 绑定 UI(F3)、HITL 交互 UI(F4)

**关键设计点**
- 对齐 M7 的草稿/发布模型:保存动作对应"编辑草稿"接口,发布动作单独触发,不在画布内自动发生

**验收标准**
- 能在画布上拖拽创建 Trigger→Agent→End 三节点链路并连线
- 打开 Agent 节点配置面板,切换模型 provider 后表单字段随之变化(验证 schema 驱动渲染)
- 编辑后点击保存,内容不变时二次点击不触发网络请求(验证哈希去重)

---

## F2 · 调试运行与执行轨迹

**目标**:在画布上触发调试运行,实时看到节点执行状态,调试面板展示时间线和可展开的输入输出 JSON。

**依赖**:M1 的 SSE 支持、M8 的执行轨迹数据结构

**范围内**
- 消费运行接口的 SSE 事件流,节点状态实时映射到画布节点头部图标(运行中/成功/失败)
- 调试面板时间线组件,每个节点一行,可展开查看输入输出 JSON(复用已有 OpenPencil Page2 调试面板视觉语言)
- 支持从画布触发单节点调试运行(对齐 M1 的单节点调试接口),不需要跑全图就能验证单个节点配置

**范围外**
- HITL 交互(F4)

**验收标准**
- 触发一次调试运行,画布上三个节点依次高亮为运行中→成功状态,与后端 SSE 事件时序一致
- 并行分支场景下,多个节点同时显示运行中状态(视觉上验证并发执行)
- 点击调试面板某个节点,能展开看到该节点的输入输出 JSON

---

## F3 · Skill/MCP 绑定 UI

**目标**:在 Agent 节点配置面板里,能选择绑定 Skill 和 MCP 工具,两者是视觉上分开的独立组件。

**依赖**:M4(Skill 抽象层)、M5(MCP 集成)

**范围内**
- Skill 选择器:独立弹窗,列出可用 Skill,选中后以字符串引用形式存入 AgentConfig(不是内嵌表单)
- MCP 工具:做成"连接器"列表,每个已配置的 MCP Server 一个独立开关,与 Skill 选择器是两个视觉上分开的组件,不揉成一个通用"能力选择器"

**范围外**
- MCP Server 自身的注册/管理界面(假设已有现成配置入口,本期只做"选择已存在的 MCP Server 绑定到 Agent"这一步)

**验收标准**
- 打开 Skill 选择器,能看到并选中一个 Skill,保存后该 Skill 出现在 Agent 配置的绑定列表里
- 打开连接器列表,能开关某个 MCP Server 的绑定状态

---

## F4 · HITL 交互 UI

**目标**:调试运行中触发 HITL 中断时,前端能展示等待人工输入的状态,并提交输入后继续执行。

**依赖**:M6(HITL)

**范围内**
- 因 M6 已限定 HITL 不会出现在并行分支里,UI 只需处理单一挂起状态,不需要处理"部分分支等待、部分分支运行"的复杂展示
- 调试模式下:调试面板内的挂起卡片(展示需要人工确认的内容 + 输入框 + 提交按钮)
- 对话模式(如果已有聊天界面):消息流内联卡片呈现同样的"等待人工输入"状态

两种呈现复用同一个"等待人工输入"状态和提交逻辑,不需要框架级改动。

**验收标准**
- 触发一次 HITL 中断,调试面板显示挂起卡片,提交输入后执行继续,画布节点状态从"等待中"变回"运行中"

---

## 里程碑依赖关系

```
后端:
M1(执行内核) → M2(记忆) → M3(并行调度) → M4(Skill) → M5(MCP) → M6(HITL)
                                                                    ↓
                                                          M7(DSL草稿发布,可与M4/M5并行开发)
                                                                    ↓
                                                          M8(可观测性,依赖前面全部环节有埋点对象)

前端(与后端并行推进,各自依赖标注如下):
F1(画布骨架) ← 依赖 M1
F2(调试运行)  ← 依赖 M1(SSE)+ M8(轨迹结构)
F3(Skill/MCP绑定UI) ← 依赖 M4 + M5
F4(HITL交互UI) ← 依赖 M6
```

M7 在设计上不依赖 M4/M5/M6 的具体实现,理论上可以拆一个并行 track 提前动工(先用 M1 的静态 DSL 结构定义草稿发布表 schema),但验收时建议等 M6 完成后一起过一遍完整闭环,确保 DSL 里的 Skill/MCP/HITL 相关字段定义没有遗漏。

前端 F1 可以在 M1 完成后立即启动,不需要等后端全部里程碑完成;F2/F3/F4 各自解锁的时间点取决于对应后端里程碑的进度,建议按后端里程碑完成顺序依次跟进,而不是等全部后端完成后再统一开工前端。
