// Page 3 — 已发布 Agent 详情(对话 / API)
// Two side-by-side frames representing the two tab states of the same detail page.
import { SceneGraph, Frame, Rectangle, IORegistry, BUILTIN_IO_FORMATS, renderTreeNode } from "@open-pencil/core";
import { Badge, IconButton, Tabs, Avatar, ChatBubble, ToolCallHint, CodeBlock, T } from "./components.mjs";
import { color, font, radius, spacing } from "./theme.mjs";

const FRAME_W = 900;
const BODY_H = 720;

function DetailHeader({ activeTab }) {
  return Frame(
    { w: "fill", h: 64, flex: "row", items: "center", justify: "between", px: 24, bg: color.surface, stroke: color.border, strokeWidth: 1 },
    Frame(
      { flex: "row", items: "center", gap: 14 },
      IconButton({ glyph: "←", size: 32 }),
      T({ size: font.size.cardTitle, weight: "700", color: color.textPrimary }, "企业KYB核验助手"),
      Badge({ kind: "published" })
    ),
    Tabs({ items: ["对话测试", "API 调用方式"], active: activeTab })
  );
}

const HISTORY_SESSIONS = [
  { title: "核验「示例科技有限公司」", time: "14:32", active: true },
  { title: "核验「星辰物流有限公司」", time: "昨天", active: false },
  { title: "核验「华南贸易集团」", time: "3 天前", active: false },
];

function HistoryList() {
  return Frame(
    { name: "HistoryList", w: 220, h: "fill", flex: "col", bg: color.surfaceAlt, stroke: color.border, strokeWidth: 1 },
    Frame({ p: spacing.lg }, T({ size: font.size.caption, weight: "700", color: color.textTertiary }, "历史会话")),
    Frame(
      { flex: "col", gap: 2, px: spacing.sm },
      ...HISTORY_SESSIONS.map((s) =>
        Frame(
          { flex: "col", gap: 2, p: 10, rounded: radius.md, bg: s.active ? color.surface : "transparent", stroke: s.active ? color.border : undefined, strokeWidth: s.active ? 1 : undefined, w: "fill" },
          T({ size: font.size.body, weight: s.active ? "600" : "400", color: color.textPrimary }, s.title),
          T({ size: font.size.micro, color: color.textTertiary }, s.time)
        )
      )
    )
  );
}

function ChatWindow() {
  return Frame(
    { name: "ChatWindow", flex: "col", grow: 1, h: "fill", bg: color.surface },
    Frame(
      { flex: "col", gap: 16, p: 24, grow: 1 },
      ChatBubble({ role: "user", text: "帮我核验一下「示例科技有限公司」的工商信息和风险状况" }),
      ChatBubble({ role: "agent", text: "好的,正在为您启动核验流程。" }),
      ToolCallHint({ text: "正在调用 kyb_verify 工具…" }),
      ChatBubble({
        role: "agent",
        text: "核验完成:「示例科技有限公司」工商登记正常,未命中制裁/黑名单,综合风险等级为低风险。是否需要生成详细核验报告?",
      }),
      ChatBubble({ role: "user", text: "好的,生成报告" }),
      ToolCallHint({ text: "正在调用 generate_report 工具…" }),
      ChatBubble({ role: "agent", text: "报告已生成,可在右上角下载 PDF 版本。" })
    ),
    Frame(
      { flex: "row", items: "center", gap: 12, p: 16, stroke: color.border, strokeWidth: 1 },
      Frame(
        { grow: 1, h: 40, px: 14, items: "center", rounded: radius.md, bg: color.surfaceAlt, stroke: color.border, strokeWidth: 1 },
        T({ size: font.size.body, color: color.textTertiary }, "输入消息...")
      ),
      Frame({ w: 40, h: 40, rounded: radius.md, bg: color.brand, items: "center", justify: "center" }, T({ size: 16, color: color.textOnBrand }, "→"))
    )
  );
}

function ChatModeFrame() {
  return Frame(
    { name: "对话模式", w: FRAME_W, h: "hug", flex: "col", rounded: radius.lg, overflow: "hidden", stroke: color.border, strokeWidth: 1 },
    DetailHeader({ activeTab: 0 }),
    Frame({ flex: "row", w: "fill", h: BODY_H }, HistoryList(), ChatWindow())
  );
}

function InfoRow({ label, value }) {
  return Frame(
    { flex: "row", items: "start", gap: 16, w: "fill" },
    T({ size: font.size.body, weight: "500", color: color.textSecondary, w: 120 }, label),
    typeof value === "string" ? T({ size: font.size.body, color: color.textPrimary, grow: 1 }, value) : value
  );
}

function CopyChip() {
  return Frame(
    { flex: "row", items: "center", gap: 4, px: 8, py: 4, rounded: radius.sm, bg: color.surfaceAlt },
    T({ size: font.size.micro, color: color.textSecondary }, "复制")
  );
}

function ApiModeFrame() {
  const curlLines = [
    "curl -X POST https://api.ontoagent.dev/v1/agents/kyb-verify/run \\",
    "  -H \"Authorization: Bearer sk-ontoagent-xxxxxxxxxxxx\" \\",
    "  -H \"Content-Type: application/json\" \\",
    "  -d '{\"input\": \"核验示例科技有限公司\"}'",
  ];
  const responseLines = [
    "{",
    '  "run_id": "run_8f2a1c",',
    '  "status": "success",',
    '  "output": {',
    '    "company": "示例科技有限公司",',
    '    "risk_level": "low"',
    "  }",
    "}",
  ];
  return Frame(
    { name: "API模式", w: FRAME_W, h: "hug", flex: "col", rounded: radius.lg, overflow: "hidden", stroke: color.border, strokeWidth: 1 },
    DetailHeader({ activeTab: 1 }),
    Frame(
      { flex: "col", gap: 24, p: 32, w: "fill", h: BODY_H, bg: color.surface },
      InfoRow({
        label: "Endpoint",
        value: Frame(
          { flex: "row", items: "center", gap: 8, grow: 1 },
          T({ size: font.size.body, color: color.textPrimary, font: "Menlo" }, "POST /v1/agents/kyb-verify/run"),
          CopyChip()
        ),
      }),
      InfoRow({ label: "鉴权方式", value: "API Key(Header: Authorization: Bearer <API_KEY>)" }),
      Frame(
        { flex: "col", gap: 8, w: "fill" },
        Frame(
          { flex: "row", justify: "between", items: "center" },
          T({ size: font.size.body, weight: "500", color: color.textSecondary }, "请求示例"),
          CopyChip()
        ),
        CodeBlock({ lines: curlLines })
      ),
      Frame(
        { flex: "col", gap: 8, w: "fill" },
        Frame(
          { flex: "row", justify: "between", items: "center" },
          T({ size: font.size.body, weight: "500", color: color.textSecondary }, "响应示例"),
          CopyChip()
        ),
        CodeBlock({ lines: responseLines })
      )
    )
  );
}

export async function buildPage3(graph, page) {
  const tree = Frame(
    { name: "Page 3 - 已发布 Agent 详情", w: "hug", h: "hug", flex: "row", gap: 40, bg: color.pageBg, p: 32 },
    ChatModeFrame(),
    ApiModeFrame()
  );

  return renderTreeNode(graph, tree, { parentId: page.id });
}

if (import.meta.main) {
  const graph = new SceneGraph();
  const page = graph.getPages()[0];
  graph.updateNode(page.id, { name: "Page 3 - 已发布 Agent 详情" });
  await buildPage3(graph, page);
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const out = await io.writeDocument("fig", graph);
  await Bun.write("page3-detail.fig", out.data);
  console.log("Written page3-detail.fig");
}
