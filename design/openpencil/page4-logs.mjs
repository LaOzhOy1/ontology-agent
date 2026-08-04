// Page 4 — 调用日志与监控
import { SceneGraph, Frame, IORegistry, BUILTIN_IO_FORMATS, renderTreeNode } from "@open-pencil/core";
import { Badge, KPICard, TableRow, TimelineStep, T } from "./components.mjs";
import { color, font, radius, spacing, CANVAS_WIDTH } from "./theme.mjs";

const LOG_ROWS = [
  { time: "2026-08-02 14:32:08", agent: "企业KYB核验助手", status: "success", duration: "1.86s", trigger: "对话测试", selected: true },
  { time: "2026-08-02 14:20:41", agent: "SME 获客助手", status: "success", duration: "0.94s", trigger: "API 调用" },
  { time: "2026-08-02 13:58:12", agent: "企业风险名单核查", status: "failed", duration: "2.31s", trigger: "API 调用" },
  { time: "2026-08-02 13:40:03", agent: "企业KYB核验助手", status: "running", duration: "—", trigger: "对话测试" },
  { time: "2026-08-02 11:12:55", agent: "SME 获客助手", status: "success", duration: "1.05s", trigger: "API 调用" },
  { time: "2026-08-02 09:47:20", agent: "企业KYB核验助手", status: "success", duration: "1.72s", trigger: "定时任务" },
];

const COL_WIDTHS = [180, 200, 100, 90, 110];

function FilterBar() {
  return Frame(
    { flex: "row", justify: "between", items: "center", w: "fill" },
    T({ size: font.size.pageTitle, weight: "700", color: color.textPrimary }, "调用日志与监控"),
    Frame(
      { flex: "row", gap: 12 },
      Frame(
        { h: 36, px: 14, items: "center", justify: "center", rounded: radius.md, bg: color.surface, stroke: color.border, strokeWidth: 1 },
        T({ size: font.size.body, color: color.textPrimary }, "近 7 天 ▾")
      ),
      Frame(
        { h: 36, px: 14, items: "center", justify: "center", rounded: radius.md, bg: color.surface, stroke: color.border, strokeWidth: 1 },
        T({ size: font.size.body, color: color.textPrimary }, "全部 Agent ▾")
      )
    )
  );
}

function LogTable({ grow } = {}) {
  return Frame(
    { name: "LogTable", w: "fill", grow, flex: "col", rounded: radius.lg, overflow: "hidden", stroke: color.border, strokeWidth: 1, bg: color.surface },
    TableRow({ header: true, cells: ["时间", "Agent", "状态", "耗时", "触发方式"], widths: COL_WIDTHS }),
    ...LOG_ROWS.map((r) =>
      TableRow({
        cells: [r.time, r.agent, Badge({ kind: r.status }), r.duration, r.trigger],
        widths: COL_WIDTHS,
        highlighted: !!r.selected,
      })
    )
  );
}

function TracePanel() {
  return Frame(
    { name: "TracePanel", w: 420, flex: "col", gap: spacing.lg, p: spacing.lg, rounded: radius.lg, bg: color.surface, stroke: color.border, strokeWidth: 1 },
    Frame(
      { flex: "col", gap: 4 },
      T({ size: font.size.body, weight: "700", color: color.textPrimary }, "执行轨迹回放"),
      T({ size: font.size.caption, color: color.textTertiary }, "企业KYB核验助手 · 2026-08-02 14:32:08 · 只读")
    ),
    Frame(
      { flex: "col", gap: 20 },
      TimelineStep({ status: "success", title: "开始 · Webhook 触发", duration: "4ms" }),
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

export async function buildPage4(graph, page) {
  const contentW = CANVAS_WIDTH - 64;
  const tree = Frame(
    { name: "Page 4 - 调用日志与监控", w: CANVAS_WIDTH, h: "hug", flex: "col", gap: spacing.xl, bg: color.pageBg, p: 32 },
    FilterBar(),
    Frame(
      { flex: "row", gap: spacing.lg, w: contentW },
      KPICard({ label: "总调用次数", value: "12,483", hint: "近 7 天", w: 300 }),
      KPICard({ label: "成功率", value: "98.6%", hint: "近 7 天", w: 300 }),
      KPICard({ label: "平均耗时", value: "1.24s", hint: "近 7 天", w: 300 }),
      KPICard({ label: "Token 消耗", value: "2.1M", hint: "近 7 天", w: 300 })
    ),
    Frame(
      { flex: "row", gap: spacing.xl, w: contentW, items: "start" },
      LogTable({ grow: 1 }),
      TracePanel()
    )
  );

  return renderTreeNode(graph, tree, { parentId: page.id });
}

if (import.meta.main) {
  const graph = new SceneGraph();
  const page = graph.getPages()[0];
  graph.updateNode(page.id, { name: "Page 4 - 调用日志与监控" });
  await buildPage4(graph, page);
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const out = await io.writeDocument("fig", graph);
  await Bun.write("page4-logs.fig", out.data);
  console.log("Written page4-logs.fig");
}
