# 工作流画布交互规范

OntoFly 画布采用与 PortAI / React Flow 同类的“工作流坐标 + 独立视口”模型。当前实现仍使用原生 DOM、Pointer Events 和 SVG，不引入 React Flow 运行时依赖。

## 状态模型

节点位置始终使用工作流坐标，视口只负责把工作流坐标映射到屏幕：

```json
{
  "viewport": { "x": 0, "y": 0, "zoom": 1 },
  "nodes": [
    { "id": "agent", "position": { "x": 365, "y": 138 } }
  ]
}
```

- `position` 不受缩放和平移影响；节点拖动、连线路径和拖入节点都读写这一坐标；
- `viewport.x/y` 是相对画布左上角的屏幕像素偏移；
- `viewport.zoom` 范围为 `0.25` 到 `2`；
- 视口和节点位置属于编辑器元数据，不参与工作流运行语义，但随草稿、发布版本和回滚版本一起保存；
- 缺少旧版 `position` 时使用分层布局，缺少 `viewport` 时使用 `{ x: 0, y: 0, zoom: 1 }`。

屏幕坐标转工作流坐标的唯一公式为：

```text
flowX = (clientX - canvasLeft - viewport.x) / viewport.zoom
flowY = (clientY - canvasTop  - viewport.y) / viewport.zoom
```

所有涉及鼠标位置的后续能力（创建节点、连线、框选、上下文菜单、粘贴）必须复用 `canvas-viewport.js`，不得在组件内重新计算一套坐标。

## 交互约定

| 输入 | 结果 |
| --- | --- |
| 拖动节点 | 移动节点，不限制在当前可见区域 |
| 拖动画布空白处 | 平移视口 |
| `Space` + 左键拖动 | 无论起点是否在节点上都平移视口 |
| 中键拖动 | 无论起点是否在节点上都平移视口 |
| 鼠标滚轮或触控板 Pinch | 以指针所在位置为锚点连续缩放 |
| 工具栏 `−` / `+` | 以画布中心为锚点按固定档位缩放 |
| 比例下拉框 | 切换 `25% / 50% / 75% / 100% / 125% / 150% / 175% / 200%` |
| 适配视图 | 计算全部节点边界，留出安全边距并居中 |
| `Ctrl/Cmd + +`、`Ctrl/Cmd + -` | 放大、缩小 |
| `Ctrl/Cmd + 0` | 适配视图 |
| 从输出端口拖到输入端口 | 新建连接；拖动方向也可从输入端口反向开始 |
| 点击连接线 | 选中连接并显示中点删除按钮与右侧连接检查器 |
| `Delete` / `Backspace` | 删除当前选中的连接；未选中连接时删除当前选中的节点及其所有连接 |
| `Escape` | 取消正在创建的连接 |

缩放必须保持锚点下的工作流坐标不跳动：先用旧视口计算锚点对应的工作流坐标，再反推新视口的 `x/y`。

## 连接规则

- `Trigger` 只有输出端口，`End` 只有输入端口，其他节点同时具有输入和输出端口；
- `If / Else` 按条件 case id 和 `else_case_id` 生成独立输出端口，连接保存为 DSL 的 `source_handle`；
- 连接拖动过程使用临时虚线，合法目标显示绿色反馈，非法目标显示红色反馈；
- 连线额外绘制透明宽点击区，不能依赖用户精确点击 1–2px 的可见路径；
- 画布 Pointer 事件必须保留基于工作流坐标的 Bezier 几何命中兜底，避免浏览器 SVG 图层命中差异导致连线无法选中；命中容差按当前缩放比例换算；
- 禁止连接自身、重复连接、错误方向和会产生环的连接；
- 点击画布空白区域取消连接选中，但不删除连接；
- 删除连接必须同步刷新节点端口状态、If/Else 出边配置和草稿哈希。
- 删除节点必须同时删除其所有入边和出边、清理节点 Last Run、切换到相邻节点并标记草稿为待保存；删除后图不完整时由图检查拦截运行和发布。
- 节点右上角必须提供紧凑的“···”操作菜单；删除节点位于该菜单内，不能占用检查器配置区域。节点 DSL 仅作为 API/导出数据，不在日常配置界面显示预览。

## DOM 与渲染边界

`edgeLayer` 和 `nodeLayer` 必须位于同一个 `canvasViewport` 中，并只对该容器应用一次 `translate + scale`：

```text
canvas
├── canvasViewport  ← viewport transform
│   ├── edgeLayer   ← workflow coordinates
│   └── nodeLayer   ← workflow coordinates
├── zoom controls   ← screen coordinates, never transformed
└── shortcut hint   ← screen coordinates, never transformed
```

- 节点拖动过程中只更新被拖节点的 transform 和 SVG 连线；
- 节点拖动结束后再标记草稿为已修改，不在每个 Pointer Move 上触发保存逻辑；
- 画布平移只更新视口容器和网格背景，不重建节点 DOM；
- SVG 连线允许溢出当前可见区域，线宽使用 `vector-effect: non-scaling-stroke`；
- `nodeLayer` 本身必须使用 `pointer-events: none`，仅 `.workflow-node` 恢复 `pointer-events: auto`，避免覆盖全画布的透明层挡住下方 SVG 连线；
- `edgeLayer` 默认不接收事件，只有连线的透明宽点击区和选中后的删除控件显式接收 Pointer Events；修改图层结构时必须保留这一命中顺序；
- 表单输入、下拉框和可编辑内容获得焦点时，画布不得拦截空格或缩放快捷键。

## 模块职责

`web/canvas-viewport.js` 只包含无 DOM 的几何计算，可由 Node 直接测试：

- 视口归一化和缩放范围；
- 屏幕/工作流坐标互转；
- 锚点缩放；
- 固定缩放档位；
- 适配视图。

`web/workflow-connections.js` 维护连接领域规则：

- 普通节点与 If/Else 分支端口定义；
- 端口在工作流坐标中的位置；
- Bezier 路径；
- 重复、自连接、方向和 DAG 成环校验。

`web/app.js` 只负责绑定 Pointer、Wheel 和 Keyboard 事件，将计算结果应用到 DOM 和编辑器状态。

## 验收

变更画布交互时至少验证：

```sh
node --test web/canvas-viewport.test.mjs web/workflow-connections.test.mjs web/workflow-state.test.mjs
make check
```

人工验收需要覆盖：

- 在 `25%`、`100%`、`200%` 下拖动同一节点，节点不能跳动；
- 平移后从节点面板拖入节点，新节点中心落在释放位置；
- 滚轮缩放时，指针下的节点或网格位置保持稳定；
- 节点在当前视口之外时，适配视图能完整显示全部节点；
- 保存并重新打开草稿后，节点位置与视口一致；
- 中英文切换后，缩放控件和快捷提示完整翻译。
- 在输出端口和输入端口两个方向都能拖出连接；
- If/Else 的 case/else 连接保存后 `source_handle` 正确；
- 点击线条附近的透明热区能稳定选中，在线中点、右侧检查器和键盘均可断开；
- 重复、自连接和成环操作被拒绝，并显示本地化错误提示。
