// Page 1 — 首页(Agent 列表)
import { SceneGraph, Frame, Rectangle, IORegistry, BUILTIN_IO_FORMATS, renderTreeNode } from "@open-pencil/core";
import { Button, Badge, Input, Tabs, TopNavBar, T } from "./components.mjs";
import { color, font, radius, spacing, CANVAS_WIDTH } from "./theme.mjs";

const AGENTS = [
  { name: "企业KYB核验助手", desc: "自动核验企业工商信息、股权穿透与制裁名单风险", status: "published", updated: "2 小时前更新" },
  { name: "SME 获客助手", desc: "识别中小企业获客线索并自动分层跟进策略", status: "published", updated: "昨天更新", hover: true },
  { name: "发票智能录入助手", desc: "OCR 识别发票要素并自动生成记账凭证草稿", status: "draft", updated: "3 天前更新" },
  { name: "企业风险名单核查", desc: "批量比对企业名称与制裁/黑名单库,输出核查报告", status: "published", updated: "5 天前更新" },
  { name: "合同要素抽取助手", desc: "从合同 PDF 中抽取关键条款与到期日期", status: "draft", updated: "1 周前更新" },
  { name: "客户画像评分模型", desc: "基于多维数据构建 SME 客户信用评分卡", status: "draft", updated: "2 周前更新" },
];

function AgentCard({ name, desc, status, updated, hover = false }) {
  return Frame(
    {
      name: "AgentCard",
      w: 424,
      h: "hug",
      flex: "col",
      gap: spacing.md,
      p: spacing.lg,
      rounded: radius.lg,
      bg: color.surface,
      stroke: hover ? color.brand : color.border,
      strokeWidth: hover ? 1.5 : 1,
      shadow: hover ? "0 4 12 #0000001A" : undefined,
    },
    Frame(
      { flex: "row", justify: "between", items: "start" },
      T({ size: font.size.cardTitle, weight: "700", color: color.textPrimary }, name),
      Badge({ kind: status })
    ),
    T({ size: font.size.body, color: color.textSecondary, w: "fill" }, desc),
    Frame(
      { flex: "row", justify: "between", items: "center" },
      T({ size: font.size.caption, color: color.textTertiary }, updated),
      hover
        ? Frame(
            { flex: "row", gap: 8 },
            Button({ label: "编辑", variant: "secondary", size: "sm" }),
            Button({ label: "打开", variant: "primary", size: "sm" })
          )
        : Frame({ w: 1, h: 1 })
    )
  );
}

export async function buildPage1(graph, page) {
  const contentW = CANVAS_WIDTH - 64;
  const tree = Frame(
    { name: "Page 1 - 首页", w: CANVAS_WIDTH, h: "hug", flex: "col", bg: color.pageBg },
    TopNavBar({ activeNav: "我的 Agent", userInitial: "Z" }),
    Frame(
      { flex: "col", gap: spacing.xl, p: 32, w: "fill" },
      Frame(
        { flex: "row", justify: "between", items: "center", w: contentW },
        T({ size: font.size.pageTitle, weight: "700", color: color.textPrimary }, "我的 Agent"),
        Button({ label: "+ 新建 Agent", variant: "primary" })
      ),
      Frame(
        { flex: "row", justify: "between", items: "center", w: contentW },
        Tabs({ items: ["全部", "已发布", "草稿"], active: 0 }),
        Input({ placeholder: "搜索 Agent 名称...", w: 280 })
      ),
      Frame(
        { name: "AgentGrid", flex: "row", wrap: true, gap: spacing.xl, w: contentW },
        ...AGENTS.map((a) => AgentCard(a))
      )
    )
  );

  return renderTreeNode(graph, tree, { parentId: page.id });
}

if (import.meta.main) {
  const graph = new SceneGraph();
  const page = graph.getPages()[0];
  graph.updateNode(page.id, { name: "Page 1 - 首页" });
  await buildPage1(graph, page);
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const out = await io.writeDocument("fig", graph);
  await Bun.write("page1-home.fig", out.data);
  console.log("Written page1-home.fig");
}
