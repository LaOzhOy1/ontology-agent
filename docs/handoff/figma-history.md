# OntoAgent 架构合并方案 — Figma 出图交接文档

## 背景

目标：把 OntoBiz（LangGraph + 知识图谱驱动的企业核验/获客 Agent）合并进一个
借用 PortAI 产品架构、但对外统一命名为 **OntoAgent** 的可视化工作流引擎。

关键决策（已与用户确认，无需再讨论）：
- 对外不出现 "PortAI" 字样，统一叫 **OntoAgent**。
- 后端编排层以 **Golang** 为主，**废弃 LangGraph** 这层编排壳。
- 采用**混合架构**：
  - OntoAgent 图执行引擎（Go 原生）负责编排：Classifier/If-Else 节点做安全与场景分流，
    Agent 节点做原生 function-calling 多轮循环。
  - OntoBiz 现有的核心业务能力（SPARQL 生成+校验护栏、SME 获客确定性状态机、
    KYB 核验授权硬门与业务逻辑）**暂留 Python**，包装成内部服务（gRPC）供 Go 侧
    Agent 节点当作工具调用。本体资产（`合并new4.ttl` TBox schema + `kk_fixed.ttl`
    R2RML 映射）原样保留，不改动。
- 彻底废弃：LangGraph StateGraph 编排本身、FastAPI 路由层、自建 SessionStore(SQLite)、
  自建 clarify-and-end 的 HITL 机制（改用 OntoAgent 原生 HITL/replay 机制）。

## 任务

新会话已连上 Figma MCP（`claude mcp list` 确认 `figma` server 已配置，
类型 http，url `https://mcp.figma.com/mcp`，配置写在本项目的项目级 local config 里）。

请使用 `figma-generate-diagram` skill，把下面两段已经写好并按 skill 规则自查过的
Mermaid 源码依次调用 `generate_diagram` 工具生成真正的 FigJam 效果图：

1. 先生成图 A（架构图），不传 `fileKey`（会新建一个 FigJam 文件）。
2. 拿到返回的 `fileKey` 后，生成图 B（时序图）时传入同一个 `fileKey`，
   让两张图落在同一块画布上方便对比。图 B **不要**传 `useArchitectureLayoutCode`。

调用参数：
- 图 A：`name: "OntoAgent目标架构-Go原生编排"`，`useArchitectureLayoutCode: "FIGMA_DIAGRAM_2026"`
- 图 B：`name: "KYB核验时序-Go原生编排"`

若首次调用工具触发 Figma OAuth 登录，引导用户完成登录后重试。

---

## 图 A：OntoAgent 目标架构图（Go 原生编排 + Python 能力服务）

```mermaid
flowchart LR
    subgraph client ["用户入口"]
        webUI[OntoAgent前端画布]
    end
    subgraph gateway ["API层"]
        apiGateway[OntoAgent主API网关]
    end
    subgraph service ["核心服务"]
        graphEngine[OntoAgent图执行引擎]
        classifierNode[Classifier/IfElse节点]
        agentNode[Agent节点]
        capabilityService[OntoBiz能力服务]
        ontoRetriever[本体检索器]
    end
    subgraph datastore ["数据存储"]
        dorisDB[(Doris工商库)]
        openSearchDB[(OpenSearch)]
    end
    subgraph external ["外部系统"]
        fiveDimApi[五维公共数据API]
    end

    webUI -->|"HTTPS"| apiGateway
    apiGateway -->|"路由至工作流"| graphEngine
    graphEngine -->|"安全场景分流"| classifierNode
    classifierNode -->|"进入执行分支"| agentNode
    agentNode -->|"知识检索"| ontoRetriever
    ontoRetriever -->|"向量检索"| openSearchDB
    agentNode -->|"gRPC工具调用"| capabilityService
    capabilityService -->|"SPARQL查询"| dorisDB
    capabilityService -.->|"五维API: 核验取数"| fiveDimApi
```

## 图 B：KYB 核验场景时序图（目标态）

```mermaid
sequenceDiagram
    title KYB企业核验请求处理时序
    participant User
    participant OntoAgentEngine
    participant ClassifierNode
    participant AgentNode
    participant CapabilityService
    participant ValidationGuard
    participant DorisDB

    User->>OntoAgentEngine: 发起企业核验请求
    OntoAgentEngine->>ClassifierNode: 场景与安全分流
    ClassifierNode-->>OntoAgentEngine: 路由到KYB分支
    OntoAgentEngine->>AgentNode: 触发核验Agent
    AgentNode->>CapabilityService: gRPC调用kyb_verify
    CapabilityService->>CapabilityService: 授权硬门校验+生成SPARQL
    CapabilityService->>ValidationGuard: 校验查询安全性
    ValidationGuard-->>CapabilityService: 校验通过
    CapabilityService->>DorisDB: 执行SPARQL查询
    DorisDB-->>CapabilityService: 返回工商数据
    CapabilityService-->>AgentNode: gRPC返回核验结果
    AgentNode-->>OntoAgentEngine: 核验结论
    OntoAgentEngine-->>User: 返回核验结果
```

---

## 组件映射表（旧 OntoBiz → 新 OntoAgent），供上下文参考

| OntoBiz(旧) | OntoAgent(新) | 说明 |
|---|---|---|
| LangGraph StateGraph | OntoAgent 图执行引擎(Go原生workflow) | 编排层整体替换 |
| safety_node/semantic_node | Go侧 question-classifier / if-else 节点 | 迁移成Go原生节点 |
| scenario_node(IntentRouter) | Go侧 question-classifier 节点(调LLM分类) | 同上 |
| agent_exec_node驱动的AgentCore循环 | Go侧原生Agent节点(function-calling循环) | Python不再需要自己的循环调度 |
| Capability原子实现(query_data/kyb_verify等) | Python gRPC服务方法，被Go Agent节点当作builtin tool调用 | 核心业务逻辑原样保留，只改调用协议 |
| clarify-and-end自定义HITL机制 | OntoAgent原生的HITL+replay机制 | 直接替换，不迁移 |
| SessionStore(SQLite) | OntoAgent引擎自身的会话管理 | 弃用自建轮子 |
| FastAPI HTTP路由 | OntoAgent的API网关 | 弃用 |

保留不动的核心资产：`合并new4.ttl`（TBox本体schema）、`kk_fixed.ttl`（R2RML映射）、
`tools/ontology.py`（SPARQL生成+校验护栏）、`contexts/prospecting/engine.py`
（SME获客状态机）、KYB核验授权硬门与业务逻辑、业务prompt库（如
`kyb-verification_scenario.md`）。

## 开放待确认项（供后续讨论，非本次出图任务范围）

1. 内部调用协议：当前默认用 gRPC，是否要统一改成 MCP 以与外部工具生态一致。
2. 迁移顺序：先只换编排层（Python Capability 原样套 gRPC 接口），还是需要更细的
   节点级迁移映射（9个原 LangGraph 节点分别对应哪个Go节点）。
3. OntoAgent 原生会话机制是否支持跨轮存业务自定义变量，需要验证 SME 获客多轮
   filter 交互能否无功能倒退地迁移。
