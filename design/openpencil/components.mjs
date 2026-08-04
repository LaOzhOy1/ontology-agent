// Shared component builders for the OntoAgent UX mockups.
// Each function returns a TreeNode (via Frame/Text/Rectangle from @open-pencil/core)
// so pages compose them the same way React components would compose JSX.

import { Frame, Text, Rectangle, Ellipse } from "@open-pencil/core";
import { color, font, fontFor, radius, spacing } from "./theme.mjs";

// Text that auto-picks PingFang SC for CJK content, Inter otherwise.
export function T(props, content) {
  return Text({ font: fontFor(content), ...props }, content);
}

// ---------------------------------------------------------------------------
// Button
// ---------------------------------------------------------------------------
const BUTTON_VARIANTS = {
  primary: { bg: color.brand, text: color.textOnBrand, stroke: undefined },
  secondary: { bg: color.surface, text: color.textPrimary, stroke: color.border },
  ghost: { bg: "transparent", text: color.textSecondary, stroke: undefined },
};

export function Button({ label, variant = "primary", disabled = false, size = "md", w } = {}) {
  const v = BUTTON_VARIANTS[variant] ?? BUTTON_VARIANTS.primary;
  const py = size === "sm" ? 6 : 10;
  const px = size === "sm" ? 12 : 16;
  const fontSize = size === "sm" ? font.size.caption : font.size.body;
  return Frame(
    {
      name: `Button/${variant}`,
      flex: "row",
      items: "center",
      justify: "center",
      gap: 6,
      py,
      px,
      w,
      rounded: radius.md,
      bg: disabled ? color.surfaceAlt : v.bg,
      stroke: v.stroke,
      strokeWidth: v.stroke ? 1 : undefined,
      opacity: disabled ? 0.6 : 1,
    },
    T({ size: fontSize, weight: "600", color: disabled ? color.textTertiary : v.text }, label)
  );
}

// ---------------------------------------------------------------------------
// Badge
// ---------------------------------------------------------------------------
const BADGE_KINDS = {
  draft: { bg: color.draftBg, text: color.draftText, dot: color.draftDot, label: "草稿" },
  published: { bg: color.successBg, text: color.successText, dot: color.successDot, label: "已发布" },
  success: { bg: color.successBg, text: color.successText, dot: color.successDot, label: "成功" },
  failed: { bg: color.errorBg, text: color.errorText, dot: color.errorDot, label: "失败" },
  running: { bg: color.infoBg, text: color.infoText, dot: color.infoDot, label: "运行中" },
};

export function Badge({ kind = "draft", label } = {}) {
  const k = BADGE_KINDS[kind] ?? BADGE_KINDS.draft;
  const text = label ?? k.label;
  return Frame(
    { name: `Badge/${kind}`, flex: "row", items: "center", gap: 6, px: 10, py: 4, rounded: radius.pill, bg: k.bg },
    Ellipse({ w: 6, h: 6, bg: k.dot }),
    T({ size: font.size.micro, weight: "600", color: k.text }, text)
  );
}

// ---------------------------------------------------------------------------
// Input
// ---------------------------------------------------------------------------
export function Input({ placeholder = "", w = 240, icon = null } = {}) {
  return Frame(
    { name: "Input", flex: "row", items: "center", gap: 8, w, h: 36, px: 12, rounded: radius.md, bg: color.surface, stroke: color.border, strokeWidth: 1 },
    icon,
    T({ size: font.size.body, color: color.textTertiary }, placeholder)
  );
}

// ---------------------------------------------------------------------------
// Tabs
// ---------------------------------------------------------------------------
export function Tabs({ items = [], active = 0 } = {}) {
  return Frame(
    { name: "Tabs", flex: "row", gap: 4, p: 4, rounded: radius.md, bg: color.surfaceAlt },
    ...items.map((label, i) =>
      Frame(
        { name: "Tab", px: 14, py: 6, rounded: radius.sm, bg: i === active ? color.surface : "transparent" },
        T({ size: font.size.body, weight: i === active ? "600" : "500", color: i === active ? color.textPrimary : color.textSecondary }, label)
      )
    )
  );
}

// ---------------------------------------------------------------------------
// Avatar
// ---------------------------------------------------------------------------
export function Avatar({ initial = "U", size = 32 } = {}) {
  return Frame(
    { name: "Avatar", w: size, h: size, rounded: radius.pill, bg: color.brandSubtle, items: "center", justify: "center" },
    T({ size: size * 0.4, weight: "600", color: color.brand }, initial)
  );
}

// ---------------------------------------------------------------------------
// IconButton (glyph-as-text icon inside a square hit area)
// ---------------------------------------------------------------------------
export function IconButton({ glyph = "?", size = 32, bg = "transparent", color: fg = color.textSecondary } = {}) {
  return Frame(
    { name: "IconButton", w: size, h: size, rounded: radius.md, bg, items: "center", justify: "center" },
    T({ size: 16, color: fg }, glyph)
  );
}

// ---------------------------------------------------------------------------
// TopNavBar
// ---------------------------------------------------------------------------
export function TopNavBar({ activeNav = "我的 Agent", userInitial = "U", showBack = false, title = null } = {}) {
  const navItems = ["我的 Agent", "模板", "文档"];
  return Frame(
    { name: "TopNavBar", w: "fill", h: 64, flex: "row", items: "center", justify: "between", px: 32, bg: color.surface, stroke: color.border, strokeWidth: 1 },
    Frame(
      { flex: "row", items: "center", gap: 32 },
      showBack
        ? Frame(
            { flex: "row", items: "center", gap: 12 },
            IconButton({ glyph: "←", size: 32 }),
            title
          )
        : Frame(
            { flex: "row", items: "center", gap: 8 },
            Frame({ w: 28, h: 28, rounded: radius.sm, bg: color.brand, items: "center", justify: "center" }, T({ size: 14, weight: "700", color: color.textOnBrand }, "OA")),
            T({ size: font.size.cardTitle, weight: "700", color: color.textPrimary }, "OntoAgent")
          ),
      !showBack &&
        Frame(
          { flex: "row", gap: 24 },
          ...navItems.map((label) =>
            T({ size: font.size.body, weight: label === activeNav ? "600" : "500", color: label === activeNav ? color.brand : color.textSecondary }, label)
          )
        )
    ),
    Avatar({ initial: userInitial })
  );
}

// ---------------------------------------------------------------------------
// Card (generic container)
// ---------------------------------------------------------------------------
export function Card({ w, h = "hug", flex = "col", gap = spacing.md, p = spacing.lg, children = [] } = {}) {
  return Frame(
    { name: "Card", w, h, flex, gap, p, rounded: radius.lg, bg: color.surface, stroke: color.border, strokeWidth: 1 },
    ...children
  );
}

// ---------------------------------------------------------------------------
// KPI stat card
// ---------------------------------------------------------------------------
export function KPICard({ label = "", value = "", hint = null, w = 300 } = {}) {
  return Card({
    w,
    gap: spacing.xs,
    children: [
      T({ size: font.size.caption, weight: "500", color: color.textSecondary }, label),
      T({ size: 28, weight: "700", color: color.textPrimary }, value),
      hint ? T({ size: font.size.micro, color: color.textTertiary }, hint) : null,
    ].filter(Boolean),
  });
}

// ---------------------------------------------------------------------------
// Table row (generic 5-column log row)
// ---------------------------------------------------------------------------
export function TableRow({ cells = [], widths = [], highlighted = false, header = false } = {}) {
  return Frame(
    {
      name: header ? "TableHeader" : "TableRow",
      w: "fill",
      flex: "row",
      items: "center",
      gap: 12,
      px: 16,
      py: header ? 10 : 14,
      bg: highlighted ? color.brandSubtle : header ? color.surfaceAlt : "transparent",
      stroke: header ? undefined : color.border,
      strokeWidth: header ? undefined : 1,
      strokeAlign: "inside",
    },
    ...cells.map((cellContent, i) =>
      Frame(
        { w: widths[i] ?? "fill", items: "start" },
        typeof cellContent === "string"
          ? T({ size: font.size.body, weight: header ? "600" : "400", color: header ? color.textSecondary : color.textPrimary }, cellContent)
          : cellContent
      )
    )
  );
}

// ---------------------------------------------------------------------------
// Chat bubble
// ---------------------------------------------------------------------------
export function ChatBubble({ role = "agent", text = "", w = 420 } = {}) {
  const isUser = role === "user";
  return Frame(
    { name: `ChatBubble/${role}`, w: "fill", flex: "row", justify: isUser ? "end" : "start" },
    Frame(
      {
        maxW: w,
        p: 14,
        rounded: radius.lg,
        bg: isUser ? color.brand : color.surfaceAlt,
      },
      T({ size: font.size.body, color: isUser ? color.textOnBrand : color.textPrimary }, text)
    )
  );
}

export function ToolCallHint({ text = "" } = {}) {
  return Frame(
    { name: "ToolCallHint", flex: "row", items: "center", gap: 8, px: 12, py: 8, rounded: radius.md, bg: color.infoBg, w: "hug" },
    T({ size: 12, color: color.infoText }, "⋯"),
    T({ size: font.size.caption, color: color.infoText }, text)
  );
}

// ---------------------------------------------------------------------------
// Workflow node card (Page 2 canvas)
// ---------------------------------------------------------------------------
const NODE_TYPE_META = {
  trigger: { bar: color.nodeTrigger, label: "触发器" },
  mapping: { bar: color.nodeMapping, label: "关系映射" },
  classifier: { bar: color.nodeClassifier, label: "分流" },
  agent: { bar: color.nodeAgent, label: "Agent" },
  tool: { bar: color.nodeTool, label: "能力工具" },
  end: { bar: color.nodeEnd, label: "结束" },
};

export function WorkflowNodeCard({ kind = "agent", title = "", subtitle = "", w = 200 } = {}) {
  const meta = NODE_TYPE_META[kind] ?? NODE_TYPE_META.agent;
  return Frame(
    { name: `Node/${kind}`, w, flex: "row", bg: color.surface, rounded: radius.md, stroke: color.borderStrong, strokeWidth: 1, shadow: "0 1 3 #0000001A" },
    Rectangle({ w: 4, h: "fill", bg: meta.bar }),
    Frame(
      { flex: "col", gap: 2, p: 12, grow: 1 },
      T({ size: font.size.micro, weight: "600", color: color.textTertiary }, meta.label),
      T({ size: font.size.body, weight: "600", color: color.textPrimary }, title),
      subtitle ? T({ size: font.size.caption, color: color.textSecondary }, subtitle) : null
    )
  );
}

// ---------------------------------------------------------------------------
// Timeline step (debug trace / log replay)
// ---------------------------------------------------------------------------
const TIMELINE_STATUS = {
  success: { glyph: "✓", color: color.successText, bg: color.successBg },
  failed: { glyph: "✕", color: color.errorText, bg: color.errorBg },
  running: { glyph: "●", color: color.infoText, bg: color.infoBg },
  pending: { glyph: "○", color: color.textTertiary, bg: color.surfaceAlt },
};

export function TimelineStep({ status = "success", title = "", duration = "", expanded = false, jsonPreview = null } = {}) {
  const s = TIMELINE_STATUS[status] ?? TIMELINE_STATUS.success;
  return Frame(
    { name: "TimelineStep", w: "fill", flex: "col", gap: 8 },
    Frame(
      { flex: "row", items: "center", gap: 10 },
      Frame({ w: 20, h: 20, rounded: radius.pill, bg: s.bg, items: "center", justify: "center" }, T({ size: 11, weight: "700", color: s.color }, s.glyph)),
      T({ size: font.size.body, weight: "500", color: color.textPrimary, grow: 1 }, title),
      T({ size: font.size.caption, color: color.textTertiary }, duration)
    ),
    expanded && jsonPreview
      ? Frame(
          { flex: "row", gap: 0 },
          Frame({ w: 30, h: 1 }),
          Frame(
            { flex: "col", grow: 1, p: 10, rounded: radius.sm, bg: color.surfaceAlt, stroke: color.border, strokeWidth: 1 },
            T({ size: 11, color: color.textSecondary, font: "Menlo" }, jsonPreview)
          )
        )
      : null
  );
}

// ---------------------------------------------------------------------------
// Code block (for API tab curl / response examples)
// ---------------------------------------------------------------------------
export function CodeBlock({ lines = [], w = "fill" } = {}) {
  return Frame(
    { name: "CodeBlock", w, flex: "col", gap: 4, p: 16, rounded: radius.md, bg: "#1E293B" },
    ...lines.map((line) => T({ size: 13, color: "#E2E8F0", font: fontFor(line) === "PingFang SC" ? "PingFang SC" : "Menlo" }, line))
  );
}
