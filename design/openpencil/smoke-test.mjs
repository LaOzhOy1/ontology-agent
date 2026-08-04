import { SceneGraph, Frame, IORegistry, BUILTIN_IO_FORMATS, renderTreeNode } from "@open-pencil/core";
import { Button, Badge, Input, Tabs, Avatar, IconButton, TopNavBar, Card, KPICard, TableRow, ChatBubble, ToolCallHint, WorkflowNodeCard, TimelineStep, CodeBlock, T } from "./components.mjs";
import { color, CANVAS_WIDTH } from "./theme.mjs";

const graph = new SceneGraph();
const page = graph.getPages()[0];

const tree = Frame(
  { name: "Smoke Test", w: CANVAS_WIDTH, h: "hug", flex: "col", gap: 16, bg: color.pageBg, p: 24 },
  TopNavBar({}),
  Frame({ flex: "row", gap: 12 },
    Button({ label: "+ 新建 Agent", variant: "primary" }),
    Button({ label: "次要按钮", variant: "secondary" }),
    Button({ label: "ghost", variant: "ghost" }),
    Button({ label: "disabled", variant: "primary", disabled: true })
  ),
  Frame({ flex: "row", gap: 12 },
    Badge({ kind: "draft" }), Badge({ kind: "published" }), Badge({ kind: "success" }), Badge({ kind: "failed" }), Badge({ kind: "running" })
  ),
  Frame({ flex: "row", gap: 12, items: "center" },
    Input({ placeholder: "搜索 Agent..." }), Tabs({ items: ["全部", "已发布", "草稿"], active: 1 }), Avatar({ initial: "Z" }), IconButton({ glyph: "···" })
  ),
  Card({ w: 320, children: [T({ size: 16, weight: "bold", color: color.textPrimary }, "企业KYB核验助手"), T({ size: 13, color: color.textSecondary }, "自动核验企业工商信息与风险名单")] }),
  Frame({ flex: "row", gap: 12 },
    KPICard({ label: "总调用次数", value: "12,483", hint: "近7天" }),
    KPICard({ label: "成功率", value: "98.6%" })
  ),
  TableRow({ header: true, cells: ["时间", "Agent", "状态", "耗时"], widths: [160, 200, 100, 100] }),
  TableRow({ cells: ["2026-08-02 14:20", "企业KYB核验助手", Badge({ kind: "success" }), "1.2s"], widths: [160, 200, 100, 100] }),
  ChatBubble({ role: "user", text: "帮我核验一下这家企业" }),
  ChatBubble({ role: "agent", text: "好的,正在为您核验..." }),
  ToolCallHint({ text: "正在调用 kyb_verify 工具…" }),
  WorkflowNodeCard({ kind: "agent", title: "核验 Agent", subtitle: "gRPC → OntoBiz" }),
  TimelineStep({ status: "success", title: "Classifier 分流", duration: "120ms", expanded: true, jsonPreview: '{"input": "..."}' }),
  CodeBlock({ lines: ["curl -X POST https://api.ontoagent.dev/v1/run \\", "  -H 'Authorization: Bearer sk-...'"] })
);

await renderTreeNode(graph, tree, { parentId: page.id });
const io = new IORegistry(BUILTIN_IO_FORMATS);
const out = await io.writeDocument("fig", graph);
await Bun.write("smoke-test.fig", out.data);
console.log("OK, bytes:", out.data.length);
