// Base path detection for running behind the AlitaSense Manager gateway.
// Local development serves the studio at "/" and talks to the API services
// directly; deployed behind Manager the app lives under "/apps/ontofly/" and
// every request stays same-origin so the gateway can inject the user JWT.

const APP_PATH_PATTERN = /^(\/apps\/[^/]+)/;

export function detectBasePath({ metaContent = "", pathname = "/" } = {}) {
  const fromMeta = normalizeBasePath(metaContent);
  if (fromMeta) return fromMeta;
  const match = APP_PATH_PATTERN.exec(pathname);
  if (match) return `${match[1]}/`;
  return "/";
}

export function isDeployedMode(basePath) {
  const normalized = normalizeBasePath(basePath);
  return Boolean(normalized) && normalized !== "/";
}

// Browser entry point: prefers the <meta name="base-path"> override and falls
// back to inferring the app prefix from the current URL.
export function detectRuntimeBasePath() {
  const meta = typeof document === "undefined" ? null : document.querySelector('meta[name="base-path"]');
  const pathname = typeof window === "undefined" ? "/" : window.location.pathname;
  return detectBasePath({ metaContent: meta?.content ?? "", pathname });
}

function normalizeBasePath(value) {
  const trimmed = String(value ?? "").trim();
  if (!trimmed) return "";
  if (trimmed === "/") return "/";
  const withLeading = trimmed.startsWith("/") ? trimmed : `/${trimmed}`;
  return withLeading.endsWith("/") ? withLeading : `${withLeading}/`;
}
