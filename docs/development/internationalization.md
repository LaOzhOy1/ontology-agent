# 中英文与 UI Catalog 规范

OntoAgent Web 支持 `zh-CN` 与 `en-US`。国际化分成两类来源，避免把可运营的能力说明重新写死在前端：

```text
固定界面文案                  后端业务元数据
web/i18n.js                  configs/ui_catalog.json
按钮、状态、提示、错误         Chatflow、节点、Skill、MCP 服务与工具
          │                            │
          └────────── web/app.js ──────┘
```

## 数据边界

- `web/i18n.js` 只维护通用界面文案，例如保存、发布、运行状态、弹窗标题和错误提示；
- `configs/ui_catalog.json` 是业务展示元数据的唯一前端来源，包括应用类型、节点类型、Skill、MCP 服务及 MCP 工具的中英文名称与说明；
- `GET /ui-catalog` 返回完整的小型目录，前端首次加载一次，切换语言时不需要再次请求；
- `id`、DSL 字段、Provider ID、模型 ID、Skill ID、MCP Server ID 和 Tool ID 永远不翻译；
- 用户输入的应用名、节点名、System Prompt 和调试内容属于业务数据，不自动翻译；系统生成的默认节点名可随界面语言切换；
- Skill 提供给模型的 Function Calling 描述与参数 Schema 仍属于运行时协议，位于 `internal/skill`。`ui_catalog.json` 维护的是面向人的产品文案，两者用途不同。

## 后端配置

默认路径由 `configs/app.json` 的 `ui_catalog_path` 指定，也可通过环境变量覆盖：

```sh
ONTOAGENT_UI_CATALOG_PATH=configs/ui_catalog.json
```

Catalog 启动时会校验：

- `default_locale` 必须存在于 `locales`；
- 每个分组内的稳定 ID 不得重复；
- 名称和说明必须覆盖所有已声明语言；
- Skill 与 MCP Server 条目必须和运行时注册的 ID 完全一致；
- 配置无效时 API 拒绝启动，避免前端静默出现缺失文案。

接口不返回命令、环境变量或密钥等运行配置，只返回非敏感展示元数据。

## 前端行为

- 当前语言保存在 `localStorage` 的 `ontoagent.locale`；
- 首次访问优先使用浏览器语言，非英文环境默认使用简体中文；
- 工作室和编辑器顶栏各有一个同步的语言选择器；
- `data-i18n` 用于纯文本节点，`data-i18n-placeholder`、`data-i18n-title` 和 `data-i18n-aria-label` 用于属性；
- 动态文本统一调用 `t(key, values)`，禁止在 `app.js` 新增中英文条件分支；
- 后端 Catalog 不可用时保留基本编辑能力，但 Skill/MCP 业务目录不伪造，并显示明确提示。

## 新增文案或语言

新增固定文案：

1. 在 `web/i18n.js` 的所有语言中增加同一个 key；
2. 静态 DOM 使用 `data-i18n*`，动态 DOM 使用 `t()`；
3. 检查中英文下的按钮宽度、表单标签、空状态和弹窗布局。

新增业务能力：

1. 先完成后端运行时注册，保持稳定 ID；
2. 在 `configs/ui_catalog.json` 对应分组增加每种语言的 `name` 和 `description`；
3. MCP Server 如需展示工具说明，在 `tools` 中维护工具 ID、名称与说明；
4. 不在 `web/app.js` 建立第二份 Skill 或 MCP 列表。

新增语言时必须同时补齐 `web/i18n.js` 与 `configs/ui_catalog.json`。Catalog 的后端校验会阻止业务说明缺失，但固定界面文案仍需通过页面回归检查。

## 校验

```sh
make check

curl -s http://127.0.0.1:8080/ui-catalog \
  -H 'X-API-Key: dev-api-key'
```

页面至少回归：工作室列表、创建应用弹窗、画布节点、Agent 配置、Skill/MCP 说明、整个工作流调试弹窗、单节点运行和上次运行详情。
