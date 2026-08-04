// Page 2 — 工作流画布(编排 + 调试)
import { SceneGraph, Frame, Rectangle, IORegistry, BUILTIN_IO_FORMATS, renderTreeNode } from "@open-pencil/core";
import { Button, IconButton, WorkflowNodeCard, TimelineStep, Tabs, T } from "./components.mjs";
import { color, font, radius, spacing, CANVAS_WIDTH } from "./theme.mjs";

const TOOLBAR_H = 64;
const LEFT_PANEL_W = 240;
const RIGHT_PANEL_W = 380;
const CANVAS_H = 760;

function Connector({ w = 32 } = {}) {
  return Frame(
    { flex: "row", items: "center", w, h: 1 },
    Rectangle({ w: "fill", h: 2, bg: color.borderStrong }),
    T({ size: 14, color: color.borderStrong }, "→")
  );
}

function PaletteSection({ title, items }) {
  return Frame(
    { flex: "col", gap: spacing.sm, w: "fill" },
    T({ size: font.size.micro, weight: "700", color: color.textTertiary }, title.toUpperCase()),
    ...items.map(({ label, dot }) =>
      Frame(
        { flex: "row", items: "center", gap: 8, w: "fill", p: 10, rounded: radius.md, bg: color.surface, stroke: color.border, strokeWidth: 1 },
        Frame({ w: 8, h: 8, rounded: radius.pill, bg: dot }),
        T({ size: font.size.body, color: color.textPrimary }, label)
      )
    )
  );
}

function LeftPanel() {
  return Frame(
    { name: "LeftPanel", w: LEFT_PANEL_W, h: "fill", flex: "col", gap: spacing.xl, p: spacing.lg, bg: color.surfaceAlt, stroke: color.border, strokeWidth: 1 },
    T({ size: font.size.body, weight: "700", color: color.textPrimary }, "节点面板"),
    PaletteSection({
      title: "触发器",
      items: [
        { label: "Webhook 触发", dot: color.nodeTrigger },
        { label: "定时触发", dot: color.nodeTrigger },
      ],
    }),
    PaletteSection({
      title: "关系映射",
      items: [{ label: "本体 + R2RML 映射", dot: color.nodeMapping }],
    }),
    PaletteSection({
      title: "分流",
      items: [
        { label: "Classifier 分类器", dot: color.nodeClassifier },
        { label: "If-Else 条件分流", dot: color.nodeClassifier },
      ],
    }),
    PaletteSection({
      title: "Agent 节点",
      items: [{ label: "通用 Agent 节点", dot: color.nodeAgent }],
    }),
    PaletteSection({
      title: "OntoBiz 能力工具",
      items: [
        { label: "SPARQL 生成校验", dot: color.nodeTool },
        { label: "kyb_verify", dot: color.nodeTool },
        { label: "SME 获客状态机", dot: color.nodeTool },
      ],
    })
  );
}

function Toolbar() {
  return Frame(
    { name: "Toolbar", w: "fill", h: TOOLBAR_H, flex: "row", items: "center", justify: "between", px: 24, bg: color.surface, stroke: color.border, strokeWidth: 1 },
    Frame(
      { flex: "row", items: "center", gap: 16 },
      IconButton({ glyph: "←", size: 32 }),
      T({ size: font.size.cardTitle, weight: "700", color: color.textPrimary }, "企业KYB核验助手"),
      Frame(
        { flex: "row", items: "center", gap: 6, px: 10, py: 4, rounded: radius.pill, bg: color.surfaceAlt },
        T({ size: font.size.micro, color: color.textTertiary }, "已自动保存 · 14:32")
      )
    ),
    Frame(
      { flex: "row", items: "center", gap: 12 },
      Button({ label: "▶ 运行调试", variant: "secondary" }),
      Button({ label: "发布 Agent", variant: "primary" })
    )
  );
}

function SuccessBanner() {
  return Frame(
    { name: "SuccessBanner", w: "fill", flex: "row", items: "center", gap: 8, px: 24, py: 10, bg: color.successBg },
    T({ size: 14, weight: "700", color: color.successText }, "✓"),
    T({ size: font.size.caption, weight: "600", color: color.successText }, "调试通过,可以发布 —— 6 个节点全部执行成功,共耗时 1.91s")
  );
}

function MainCanvas() {
  return Frame(
    { name: "Canvas", w: "fill", h: CANVAS_H, flex: "col", p: 40, gap: 24, bg: "#EEF0F3", overflow: "hidden" },
    Frame(
      { flex: "row", items: "center", gap: 0 },
      WorkflowNodeCard({ kind: "trigger", title: "开始", subtitle: "Webhook 触发", w: 176 }),
      Connector(),
      WorkflowNodeCard({ kind: "mapping", title: "关系映射", subtitle: "Redis 全局缓存 · 本体+映射绑定", w: 220 }),
      Connector(),
      WorkflowNodeCard({ kind: "classifier", title: "Classifier 分流", subtitle: "是否命中核验条件", w: 200 }),
      Connector(),
      WorkflowNodeCard({ kind: "agent", title: "核验 Agent", subtitle: "生成核验计划", w: 200 }),
      Connector(),
      WorkflowNodeCard({ kind: "tool", title: "kyb_verify", subtitle: "gRPC → OntoBiz 能力服务", w: 220 }),
      Connector(),
      WorkflowNodeCard({ kind: "end", title: "结束", subtitle: "返回核验结果", w: 176 })
    ),
    Frame(
      { flex: "row", items: "center", gap: 0 },
      Frame({ w: 176 + 32 + 220 + 32 + 200 / 2 - 76, h: 1 }),
      T({ size: font.size.micro, color: color.textTertiary }, "否 →"),
      Frame({ w: 12, h: 1 }),
      WorkflowNodeCard({ kind: "end", title: "结束(未通过条件)", subtitle: "跳过核验,直接返回", w: 220 })
    )
  );
}

function DebugPanel() {
  return Frame(
    { name: "DebugPanel", w: RIGHT_PANEL_W, h: "fill", flex: "col", bg: color.surface, stroke: color.border, strokeWidth: 1 },
    Frame(
      { flex: "row", items: "center", justify: "between", p: spacing.lg },
      T({ size: font.size.body, weight: "700", color: color.textPrimary }, "调试面板"),
      IconButton({ glyph: "▸", size: 24 })
    ),
    Frame({ px: spacing.lg, pb: spacing.md }, Tabs({ items: ["输入", "执行轨迹", "输出"], active: 1 })),
    Frame(
      { flex: "col", gap: 20, p: spacing.lg },
      TimelineStep({ status: "success", title: "开始 · Webhook 触发", duration: "4ms" }),
      TimelineStep({
        status: "success",
        title: "关系映射 · 读取本体 + R2RML",
        duration: "46ms",
        expanded: true,
        jsonPreview: '{ "classes": 128, "predicates": 640, "cache": "hit" }',
      }),
      TimelineStep({ status: "success", title: "Classifier 分流", duration: "82ms", expanded: true, jsonPreview: '{ "matched": true, "branch": "核验" }' }),
      TimelineStep({ status: "success", title: "核验 Agent", duration: "612ms" }),
      TimelineStep({
        status: "success",
        title: "kyb_verify (gRPC)",
        duration: "1.14s",
        expanded: true,
        jsonPreview: '{ "company": "示例科技有限公司",\n  "risk_level": "low" }',
      }),
      TimelineStep({ status: "success", title: "结束 · 返回结果", duration: "3ms" })
    )
  );
}

export async function buildPage2(graph, page) {
  const tree = Frame(
    { name: "Page 2 - 工作流画布", w: CANVAS_WIDTH, h: "hug", flex: "col", bg: color.pageBg },
    Toolbar(),
    SuccessBanner(),
    Frame(
      { flex: "row", w: "fill", h: CANVAS_H },
      LeftPanel(),
      MainCanvas(),
      DebugPanel()
    )
  );

  return renderTreeNode(graph, tree, { parentId: page.id });
}

if (import.meta.main) {
  const graph = new SceneGraph();
  const page = graph.getPages()[0];
  graph.updateNode(page.id, { name: "Page 2 - 工作流画布" });
  await buildPage2(graph, page);
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const out = await io.writeDocument("fig", graph);
  await Bun.write("page2-canvas.fig", out.data);
  console.log("Written page2-canvas.fig");
}
