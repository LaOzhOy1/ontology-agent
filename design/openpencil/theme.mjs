// Design tokens for the OntoAgent frontend UX mockups.
// Visual language: light background, neutral grays + one brand blue accent.
// Status colors follow common semantics: gray=draft, green=success/published,
// red=failed, blue=running/info.

export const color = {
  // Backgrounds
  pageBg: "#F7F8FA",
  surface: "#FFFFFF",
  surfaceAlt: "#F3F4F6",
  surfaceHover: "#F9FAFB",

  // Borders
  border: "#E5E7EB",
  borderStrong: "#D1D5DB",

  // Text
  textPrimary: "#111827",
  textSecondary: "#6B7280",
  textTertiary: "#9CA3AF",
  textOnBrand: "#FFFFFF",

  // Brand
  brand: "#3B82F6",
  brandHover: "#2563EB",
  brandSubtle: "#EFF6FF",

  // Semantic status
  draftBg: "#F3F4F6",
  draftText: "#6B7280",
  draftDot: "#9CA3AF",

  successBg: "#DCFCE7",
  successText: "#16A34A",
  successDot: "#22C55E",

  errorBg: "#FEE2E2",
  errorText: "#DC2626",
  errorDot: "#EF4444",

  infoBg: "#DBEAFE",
  infoText: "#2563EB",
  infoDot: "#3B82F6",

  // Workflow node type colors (left color bar / icon tint)
  nodeTrigger: "#8B5CF6",
  nodeMapping: "#06B6D4",
  nodeClassifier: "#F59E0B",
  nodeAgent: "#3B82F6",
  nodeTool: "#10B981",
  nodeEnd: "#6B7280",
};

export const font = {
  family: "Inter",
  size: {
    pageTitle: 24,
    sectionTitle: 18,
    cardTitle: 16,
    body: 14,
    caption: 12,
    micro: 11,
  },
};

// PingFang SC is required for any string containing CJK characters —
// headless rendering with Inter crashes on CJK glyph substitution
// (opentype.js: "substFormat: 2 is not yet supported"). PingFang SC
// renders Latin + CJK cleanly and is Inter's actual fallback on macOS,
// so visual output is equivalent to the Inter-first spec.
const CJK_RE = /[　-〿぀-ヿ㐀-䶿一-鿿豈-﫿＀-￯]/;

export function fontFor(text) {
  return CJK_RE.test(String(text)) ? "PingFang SC" : font.family;
}

export const CANVAS_WIDTH = 1440;

export const spacing = {
  xs: 4,
  sm: 8,
  md: 12,
  lg: 16,
  xl: 24,
  xxl: 32,
};

export const radius = {
  sm: 6,
  md: 8,
  lg: 12,
  xl: 16,
  pill: 999,
};
