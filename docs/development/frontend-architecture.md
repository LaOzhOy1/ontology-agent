# Web 前端模块规范

当前 Web 使用原生 ES Modules，不引入打包器。必须通过 HTTP 静态服务运行，不能依赖 `file://`。

## 模块边界

```text
web/
  app.js               页面组合、DOM 事件和视图生命周期
  api.js               HTTP、鉴权头、JSON 错误和 SSE 读取
  i18n.js              固定界面文案、语言偏好和 DOM 翻译
  ui-catalog.js        后端业务元数据的本地化与查询
  model-providers.js   后端 Provider Schema 到通用表单字段的转换
  run-events.js        后端运行事件标准化
  run-policy.js        Demo 模式开关与真实调试成功判定
  workflow-debug-chat.js  Workflow Chat 的 End 输出选择与节点计数
  observability.js     运行查询参数、摘要兼容和节点事件配对
  run-logs-view.js     日志列表与结果 / 详情 / 调用链视图生命周期
  auto-save.js         草稿防抖、revision 跟踪和串行保存控制器
  workflow-state.js    DSL 转换、布局、状态兼容和内容哈希
  canvas-viewport.js   画布视口、坐标换算、锚点缩放和适配视图
  workflow-connections.js  端口定义、连线几何和连接合法性校验
  workflow-validation.js   工作流配置、拓扑和运行前约束校验
  variable-selectors.js    通用变量路径、上游可见性和类型提示
  variable-picker.js       变量选择弹层与变量池的可视化 DOM
  if-else-config.js        条件运算符、类型转换和默认值纯逻辑
  if-else-editor.js        If/Else 可视化条件与分支路由编辑器
  styles.css           设计 Token 和组件样式
```

新增代码遵守以下规则：

- `app.js` 不直接调用 `fetch`；所有网络请求进入 `api.js`；
- `app.js` 不声明厂商模型 ID、能力或参数范围；
- `app.js` 不硬编码节点、Skill、MCP 服务或工具的展示名称和说明；这些内容只来自 `GET /ui-catalog`；
- 固定界面文案必须通过 `i18n.js` 的 key 使用，不在业务逻辑中编写中英文条件分支；
- Provider 表单只消费 `model-providers.js` 输出的通用字段；
- 纯数据转换不得读写 DOM，应放入独立模块并可由 Node 直接测试；
- Code、If/Else、For 等节点必须复用 `variable-selectors.js`；选择器只展示当前节点的传递上游变量与 `sys.input`，不得暴露尚未执行的下游节点；完整图校验也必须拒绝下游或无关根路径；
- 变量选择不得依赖浏览器原生 datalist；统一由 `variable-picker.js` 呈现可搜索的来源分组、类型标签与变量池，Code、If/Else、For 复用同一组件；
- If/Else 的主要配置入口是 `if-else-editor.js` 提供的可视化编辑器，`app.js` 只注入状态和生命周期回调，不得重新实现条件 DOM 或使用 JSON 作为主要编辑方式；
- 工作流运行前约束统一由 `workflow-validation.js` 返回结构化 issue，视图层只负责本地化、定位节点和展示问题，不得复制校验规则；
- 画布交互必须遵守 [工作流画布交互规范](canvas-interactions.md)，节点、连线和拖入操作共享工作流坐标；
- SSE 原始字段兼容只放在 `run-events.js`；
- 跨 Run 的日志查询和调用链事件配对只放在 `observability.js`，视图 DOM 只放在 `run-logs-view.js`；
- 模块不得通过 `window` 暴露可变全局状态；
- 单个新增模块原则上控制在 500 行以内；`app.js` 的后续功能应优先下沉，不再继续增长。

## 草稿自动保存

草稿编辑采用 800ms 防抖自动保存、稳定 Hash 去重和串行请求。运行与发布前必须 flush 并等待后端确认；配置不完整的内容可以保存，但不能运行或发布。状态、失败恢复、页面生命周期和前后端校验边界统一遵守 [草稿自动保存与运行生命周期规范](draft-lifecycle.md)。

## 工作流前置校验

草稿允许在配置不完整时保存，便于用户逐步搭建；整图调试和发布必须在浏览器发起请求前通过完整校验，单节点调试必须通过该节点的配置校验。后端仍需保留同等或更严格的校验，前端拦截只负责即时反馈，不能作为安全边界。

前端完整校验至少覆盖：

- Trigger、End 的数量和入出边方向，以及边引用、重复边和断链；
- 从 Trigger 不可达、无法到达 End 的节点和有向环；
- If/Else 分支、Code 输入输出 Schema、For 子图和循环参数；
- Agent Provider、凭据、模型目录及模型参数范围；
- HITL 与潜在并行执行路径的冲突。

issue 必须包含稳定的 `code`，并在可以归因时带上 `nodeId` 或 `edgeId`。固定文案由 `i18n.js` 提供中英文翻译。问题面板点击节点问题后应选中并居中目标节点；存在错误时，运行和发布入口必须保持拦截状态。拓扑或执行配置变化会清除“已成功调试”状态，单纯平移、缩放和移动节点不会清除。

## 调试运行与模拟策略

- 顶部“调试运行”只负责打开或收起右侧 Workflow Chat 调试预览，不在打开面板时触发校验或请求；用户发送消息后才执行完整前置校验、flush 草稿并调用后端；
- Workflow Chat 保留当前面板内的多轮消息，显示运行中、成功、失败和等待人工状态；回复以本轮 End 节点的完成事件为准，不能用最后到达的并行节点输出代替；
- `text_delta` 只在标准 `Trigger → Agent → End` 三节点线性 Chatflow 中增量追加到回复并显示打字光标；收到 `text_reset` 时清空工具选择轮的临时文本。Code 转换、For 子图、多 Agent 和多路 fan-in 无法保证局部文本等于 End 输出，必须保持思考态并等待 End 完成事件；
- “新对话”必须清空面板消息并生成新的 Session ID，避免继续携带上一轮模型会话；关闭和最大化只改变面板展示，不中断已经发出的后端运行；
- 单节点运行继续使用独立节点弹窗和 `/draft/nodes/{node_id}/run`，其输出写入节点 Last Run，不混入 Workflow Chat；
- 点击对话回复下方的调用过程入口，应进入本轮画布 Debug 时间线；节点 Last Run 仍负责展示单节点输入、输出和 LLM / Skill / MCP 调用细节；
- 调试前必须把当前草稿同步到后端；仅保存在浏览器的草稿不能运行；
- 整图和单节点调试必须调用 `/agents/{id}/draft/.../run`，生产 `/agents/{id}/run` 始终执行已发布版本；
- 后端、鉴权、网络和 SSE 错误必须展示真实错误，不得默认生成模拟成功结果；
- 本地模拟只能由 `ontoagent.demo.mode=true` 显式开启，所有模拟事件必须标记 `local-simulation`；
- 只有完整结束、无失败且全部来源为 `backend-sse` 的整图运行可以解锁发布；本地模拟、客户端错误、等待人工和单节点运行均不能解锁发布；
- HITL 草稿调试的快照必须保存定义来源，恢复时继续读取草稿，不得切换到已发布版本。

## 运行日志与调用链

首页日志工作台只消费 `GET /logs/runs` 与 `GET /logs/runs/{run_id}`，不得从本地调试状态拼装历史记录。运行摘要、状态优先级、筛选语义、旧事件兼容和敏感数据要求见 [运行日志与调用链规范](observability.md)。

## 校验

```sh
for file in web/*.js; do node --check "$file"; done
make web
```

涉及 Provider 的改动还必须验证：

- 后端不可用时显示明确错误，不伪造模型目录；
- Provider 目录尚未加载时必须保留草稿已有的 `provider/model_id`，不得用空目录覆盖用户配置；目录加载后，缺失选择优先采用第一个已配置的 Provider；
- 切换模型后，参数字段按照该模型 Schema 更新；
- 不支持 `temperature` 的模型不显示该字段，Adapter 也不发送该参数；
- 已保存的旧 DSL 能经过 `workflow-state.js` 正常化后继续打开。

涉及文案和能力目录的改动还必须遵守并验证 [中英文与 UI Catalog 规范](internationalization.md)。

涉及工作流校验的改动还必须运行：

```sh
node --test web/workflow-validation.test.mjs web/i18n.test.mjs
```
