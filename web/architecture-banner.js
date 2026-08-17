// Architecture overview banner: a horizontal pipeline of the ontology
// toolchain (TTL + R2RML -> compiler -> capability catalog -> rule engine ->
// Agent runtime) with live counters and flowing-dot connectors.

import { t } from "./i18n.js";

const STAGES = [
  { id: "source", tab: "ontology", icon: "M7 4h7l4 4v12H7zM14 4v5h5" },
  { id: "compiler", tab: "mapping", icon: "m8 8-4 4 4 4M16 8l4 4-4 4M14 5l-4 14" },
  { id: "catalog", tab: "capability", icon: "M5 5h6v6H5zM13 5h6v6h-6zM5 13h6v6H5zM13 13h6v6h-6z" },
  { id: "rules", tab: "rules", icon: "M13 2 4 14h6l-1 8 9-12h-6z" },
  { id: "runtime", tab: null, icon: "m9 7 8 5-8 5z" },
];

export function createArchitectureBanner(container, { onNavigate } = {}) {
  let collapsed = false;
  let stats = { classes: 0, properties: 0, mappings: 0, capabilities: 0, rules: 0 };

  container.classList.add("arch-banner");
  container.innerHTML = "";

  const header = document.createElement("div");
  header.className = "arch-banner-header";
  const title = document.createElement("button");
  title.type = "button";
  title.className = "arch-banner-toggle";
  title.setAttribute("aria-expanded", "true");
  const chevron = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 10 4 4 4-4"/></svg>';
  const updateToggleLabel = () => {
    title.innerHTML = `${chevron}<strong>${t("banner.title")}</strong><span class="arch-banner-sub">${t("banner.subtitle")}</span>`;
    title.setAttribute("aria-expanded", String(!collapsed));
  };
  updateToggleLabel();
  header.append(title);
  container.append(header);

  const body = document.createElement("div");
  body.className = "arch-banner-body";
  container.append(body);

  title.addEventListener("click", () => {
    collapsed = !collapsed;
    body.classList.toggle("collapsed", collapsed);
    updateToggleLabel();
  });

  const stageEls = new Map();
  for (const [index, stage] of STAGES.entries()) {
    const node = document.createElement("button");
    node.type = "button";
    node.className = `arch-stage arch-stage-${stage.id}`;
    node.disabled = !stage.tab;
    node.innerHTML = `
      <span class="arch-stage-icon"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="${stage.icon}"/></svg></span>
      <span class="arch-stage-copy">
        <strong class="arch-stage-name"></strong>
        <span class="arch-stage-count"></span>
      </span>`;
    if (stage.tab) {
      node.addEventListener("click", () => onNavigate?.(stage.tab));
      node.title = t(`banner.goto.${stage.id}`);
    }
    stageEls.set(stage.id, { node, name: node.querySelector(".arch-stage-name"), count: node.querySelector(".arch-stage-count") });
    body.append(node);
    if (index < STAGES.length - 1) {
      const connector = document.createElement("span");
      connector.className = "arch-connector";
      connector.innerHTML = `<svg viewBox="0 0 120 24" preserveAspectRatio="none" aria-hidden="true">
        <path class="arch-connector-line" d="M0 12 H120" />
        <circle class="arch-flow-dot" r="3"><animateMotion dur="2.2s" repeatCount="indefinite" path="M0 12 H120" /></circle>
        <circle class="arch-flow-dot slow" r="3"><animateMotion dur="2.2s" begin="1.1s" repeatCount="indefinite" path="M0 12 H120" /></circle>
      </svg>`;
      body.append(connector);
    }
  }

  const countText = (stageID) => {
    switch (stageID) {
      case "source":
        return t("banner.count.source", { classes: stats.classes, properties: stats.properties });
      case "compiler":
        return t("banner.count.compiler", { mappings: stats.mappings });
      case "catalog":
        return t("banner.count.catalog", { capabilities: stats.capabilities });
      case "rules":
        return t("banner.count.rules", { rules: stats.rules });
      default:
        return t("banner.count.runtime");
    }
  };

  const render = () => {
    for (const stage of STAGES) {
      const els = stageEls.get(stage.id);
      els.name.textContent = t(`banner.stage.${stage.id}`);
      els.count.textContent = countText(stage.id);
    }
    updateToggleLabel();
  };
  render();

  return {
    update(nextStats) {
      stats = { ...stats, ...nextStats };
      render();
    },
    localeChanged() {
      render();
    },
  };
}
