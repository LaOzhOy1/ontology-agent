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

缩放必须保持锚点下的工作流坐标不跳动：先用旧视口计算锚点对应的工作流坐标，再反推新视口的 `x/y`。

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
- 表单输入、下拉框和可编辑内容获得焦点时，画布不得拦截空格或缩放快捷键。

## 模块职责

`web/canvas-viewport.js` 只包含无 DOM 的几何计算，可由 Node 直接测试：

- 视口归一化和缩放范围；
- 屏幕/工作流坐标互转；
- 锚点缩放；
- 固定缩放档位；
- 适配视图。

`web/app.js` 只负责绑定 Pointer、Wheel 和 Keyboard 事件，将计算结果应用到 DOM 和编辑器状态。

## 验收

变更画布交互时至少验证：

```sh
node --test web/canvas-viewport.test.mjs web/workflow-state.test.mjs
make check
```

人工验收需要覆盖：

- 在 `25%`、`100%`、`200%` 下拖动同一节点，节点不能跳动；
- 平移后从节点面板拖入节点，新节点中心落在释放位置；
- 滚轮缩放时，指针下的节点或网格位置保持稳定；
- 节点在当前视口之外时，适配视图能完整显示全部节点；
- 保存并重新打开草稿后，节点位置与视口一致；
- 中英文切换后，缩放控件和快捷提示完整翻译。
