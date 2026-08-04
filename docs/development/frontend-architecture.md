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
  workflow-state.js    DSL 转换、布局、状态兼容和内容哈希
  canvas-viewport.js   画布视口、坐标换算、锚点缩放和适配视图
  workflow-connections.js  端口定义、连线几何和连接合法性校验
  styles.css           设计 Token 和组件样式
```

新增代码遵守以下规则：

- `app.js` 不直接调用 `fetch`；所有网络请求进入 `api.js`；
- `app.js` 不声明厂商模型 ID、能力或参数范围；
- `app.js` 不硬编码节点、Skill、MCP 服务或工具的展示名称和说明；这些内容只来自 `GET /ui-catalog`；
- 固定界面文案必须通过 `i18n.js` 的 key 使用，不在业务逻辑中编写中英文条件分支；
- Provider 表单只消费 `model-providers.js` 输出的通用字段；
- 纯数据转换不得读写 DOM，应放入独立模块并可由 Node 直接测试；
- 画布交互必须遵守 [工作流画布交互规范](canvas-interactions.md)，节点、连线和拖入操作共享工作流坐标；
- SSE 原始字段兼容只放在 `run-events.js`；
- 模块不得通过 `window` 暴露可变全局状态；
- 单个新增模块原则上控制在 500 行以内；`app.js` 的后续功能应优先下沉，不再继续增长。

## 校验

```sh
for file in web/*.js; do node --check "$file"; done
make web
```

涉及 Provider 的改动还必须验证：

- 后端不可用时显示明确错误，不伪造模型目录；
- 切换模型后，参数字段按照该模型 Schema 更新；
- 不支持 `temperature` 的模型不显示该字段，Adapter 也不发送该参数；
- 已保存的旧 DSL 能经过 `workflow-state.js` 正常化后继续打开。

涉及文案和能力目录的改动还必须遵守并验证 [中英文与 UI Catalog 规范](internationalization.md)。
