# 工作流变量与控制节点规范

本文是 OntoFly 工作流变量、代码节点和条件分支的实现规范。设计参考 PortAI 的 Variable Pool 与 If/Else source handle，并针对当前 Go 执行器补充结构化变量、确定性并发与 HITL 恢复规则。

> 现行实现已移除 `For Each` 节点。循环通过 `If / Else` 的“循环退出条件”表达：指定一个继续分支回连上游节点，并设置最大循环次数；其余分支退出循环。下文遗留的 For 示例仅是历史设计记录，不属于当前 DSL。

## 1. 通用变量模型

工作流变量统一使用 JSON Value：

- `null`
- `boolean`
- `number`
- `string`
- `list<Value>`
- `map<string, Value>`

函数、`undefined`、循环引用、非有限数字、二进制和文件对象不属于工作流内存变量。文件应在后续 Artifact 子系统中通过引用传递。

每次 Workflow Run 创建独立变量上下文。节点只能写自己的 Node ID 命名空间；后续节点读取已经完成的上游输出。工作流完成后释放上下文，不跨 Run 或 Session 永久共享。

```json
{
  "code_1": {
    "profile": { "name": "Alice" },
    "tags": ["vip", "active"]
  }
}
```

### 变量选择器

DSL 必须存储结构化数组，界面可以显示为点路径：

```json
["code_1", "profile", "name"]
```

```text
code_1.profile.name
```

系统初始输入使用保留命名空间：

```json
["sys", "input", "items"]
```

数组索引也使用字符串路径段，例如 `["code_1", "tags", "0"]`。运行时解析由 `internal/workflow/variables` 统一负责，Code、If/Else、For 以及未来的 HTTP、Condition、End 输出映射都必须复用同一实现。

编辑器中的变量选择器遵循运行时可见性：始终提供 `sys.input`，并只列出通过输入边传递闭包可到达当前节点的上游节点输出。下游节点、当前节点自身及其他未建立依赖关系的节点不能出现在建议列表中；用户仍可在已知结构时继续输入更深的 Map/List 路径。

画布右上角以紧凑图标提供当前节点的变量池入口。点击后打开独立浮层，按系统输入与上游节点分组，列出点路径和 Value 类型并支持搜索；图检查面板展开时入口暂时让位。选择器本身使用可搜索的自定义弹层；它不是浏览器原生自动完成控件，因此字段类型、变量来源和可选范围在不同浏览器中保持一致。

### 并发规则

同一调度波次中的并行节点读取波次开始时的只读快照。节点结束后，调度器按 Node ID 命名空间合并输出；不允许节点直接修改共享平面 Map，也不采用 last-write-wins。

HITL 暂停快照必须保存完整 `map[string]any` 输出、已跳过节点和 If/Else route handle，恢复时重建相同变量上下文和路由状态。

## 2. Code 节点

Code 节点配置使用 `code_config`，与 Agent 的 `agent_config` 分离：

```json
{
  "id": "normalize",
  "type": "code",
  "code_config": {
    "language": "javascript",
    "code": "function main(inputs) { return { profile: { name: inputs.name.trim() }, tags: inputs.tags }; }",
    "inputs": [
      { "name": "name", "selector": ["sys", "input", "name"] },
      { "name": "tags", "selector": ["sys", "input", "tags"] }
    ],
    "outputs": {
      "profile": { "type": "map" },
      "tags": { "type": "list", "items": { "type": "string" } }
    },
    "timeout_ms": 5000
  }
}
```

执行契约：

```javascript
function main(inputs) {
  return { result: inputs.value }
}
```

- 返回 Map：顶层 key 成为节点变量，如 `normalize.profile`。
- 返回 List/String/Number/Boolean/Null：包装到 `result_variable`，默认 `result`。
- 没有显式 input binding 时，直接前驱输入通过 `inputs.input` 传入。
- Output Schema 支持 `any/null/boolean/number/string/list/map` 及嵌套 `items/properties`。

内置 Goja Runner 不注册文件、网络、进程、`require` 或环境变量 API，支持超时中断、1 MiB 输出限制、32 层深度、集合长度限制和 stdout 截断。它是本地开发运行器，不是生产容器安全边界。生产环境必须通过 `workflow/code.Runner` 接口替换为独立 Sandbox 服务或 OCI 容器。

## 3. If/Else 节点

条件组按配置顺序求值，第一组命中后停止；全部未命中时选择 `else_case_id`。

前端使用 Dify 风格的可视化条件行，不以 JSON 文本作为主要入口。每行由“变量选择器 / 类型化运算符 / 比较值”组成：

- 变量类型决定可用运算符，例如 Number 支持大小比较，String 支持包含与前后缀，List/Map 支持包含与空值判断；
- 旧 DSL 的 `greater_than`、`equals`、`starts_with` 等后端别名在打开草稿时统一归一化为界面 canonical 运算符，避免历史工作流被误拦截；
- 比较值可以是类型化固定值，也可以通过 `value_selector` 引用另一个上游变量；
- `empty`、`not empty`、`exists`、`not exists` 为一元运算符，不保存比较值；
- 同一分支内支持 `and` / `or`，分支保持从上到下的短路匹配顺序；
- 修改 case id 或 `else_case_id` 时，前端必须同步当前节点已有出边的 `source_handle`；删除分支时必须清空对应 handle，由图校验阻止带断路由的运行或发布。

```json
{
  "id": "route",
  "type": "if_else",
  "if_else_config": {
    "cases": [
      {
        "id": "qualified",
        "logical_operator": "and",
        "conditions": [
          { "selector": ["score", "value"], "operator": ">=", "value": 80 },
          { "selector": ["score", "tags"], "operator": "contains", "value": "vip" },
          { "selector": ["score", "value"], "operator": ">=", "value_selector": ["threshold", "value"] }
        ]
      }
    ],
    "else_case_id": "else"
  }
}
```

出边通过 `source_handle` 绑定分支：

```json
[
  { "from": "route", "to": "qualified_node", "source_handle": "qualified" },
  { "from": "route", "to": "fallback_node", "source_handle": "else" }
]
```

未选分支会被调度器标记为 skipped，并向下传播不可达状态；汇聚节点只等待仍然可达的前驱。节点 Trace 保存每组、每个条件的实际值、期望值和判断结果。

## 4. For 节点

For 是 PortAI Iteration 风格的子工作流容器，不在主 DAG 中制造回边，因此主图和 Body 都保持无环。

```json
{
  "id": "each",
  "type": "for",
  "for_config": {
    "iterator_selector": ["prepare", "items"],
    "output_selector": ["transform", "result"],
    "item_variable": "item",
    "index_variable": "index",
    "parallelism": 4,
    "error_mode": "terminated",
    "max_iterations": 1000,
    "body": {
      "nodes": [
        { "id": "body_start", "type": "trigger" },
        { "id": "transform", "type": "code", "code_config": {} },
        { "id": "body_end", "type": "end" }
      ],
      "edges": [
        { "from": "body_start", "to": "transform" },
        { "from": "transform", "to": "body_end" }
      ]
    }
  }
}
```

每轮获得隔离命名空间：

```json
{
  "each": {
    "item": {},
    "index": 0
  }
}
```

Body 输出通过 `output_selector` 选取并按原输入顺序聚合，即使并行执行也不会改变顺序。For 输出固定为：

```json
{
  "items": [],
  "count": 0,
  "successful_count": 0,
  "errors": {}
}
```

错误策略：

- `terminated`：任一轮失败立即取消其他轮次并使 For 失败。
- `continue-on-error`：继续执行，失败位置在 `items` 中保留 `null`。
- `remove-abnormal-output`：继续执行，失败结果不进入 `items`。

Body 禁止 HITL。原因是并行迭代中暂停任意一轮需要单独的子运行状态机和恢复协议，当前版本不做隐式降级。

## 5. 可观测性与调试

所有新节点复用节点级 SSE 生命周期：`started`、`completed`、`failed`。Code Trace 记录解析后的输入、stdout 和结构化输出；If/Else 记录条件过程和 selected case；For 记录每轮索引、Body 节点输入输出、错误和耗时。

单节点运行只注入调试请求为 `sys.input`，不会自动执行上游节点。完整工作流运行使用真实变量上下文、分支跳过和迭代隔离语义。

# 节点输入输出映射与模型结构化输出

Agent 节点使用 `input_mappings` 将工作流变量或常量组装为 JSON 对象后传给模型。变量来源用结构化 `selector` 表示，常量保存在 `value` 中；未配置映射时继续使用前驱节点输出，保证旧 DSL 兼容。

Agent 节点默认始终输出 `text`（模型原始文本）、`finish_reason`（存在时）和 `think`（模型返回推理内容时），与 PortAI 对齐。这些默认字段不会因为其他配置而被替换。

需要结构化数据时，通过 `structured_output.enabled` 开启并声明 `structured_output.schema`（复用 Code 节点的 `ValueSchema`：`map`/`list`/`any`/`null`/`boolean`/`number`/`string`）。开启后运行时会额外把 `text` 解析为 JSON 并按 schema 校验，写入 `structured_output` 字段——这是叠加关系，不会替换 `text`/`finish_reason`/`think`。解析失败或类型不匹配时节点必须失败，禁止退化成字符串继续传递。

模型参数由 `configs/model_providers/*.yaml` 的模型级 `parameters` 统一声明。前端通过 `/model-providers` 生成控件，DSL 存入 `agent_config.parameters`；适配器只发送 manifest 明确支持的字段，后端在运行前校验参数范围。
