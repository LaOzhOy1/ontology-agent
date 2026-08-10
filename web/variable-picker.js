import { normalizeVariableType } from "./if-else-config.js";
import { formatSelector, parseSelector, variableSuggestions } from "./variable-selectors.js";

export function renderVariablePicker({ node, nodes, edges, selector, onChange, t, chatVariables = null }) {
  const suggestions = variableSuggestions(nodes, node.id, edges, chatVariables);
  const wrapper = document.createElement("div");
  wrapper.className = "variable-picker";
  const trigger = document.createElement("button");
  trigger.className = "variable-picker-trigger";
  trigger.type = "button";
  trigger.setAttribute("aria-haspopup", "listbox");
  trigger.setAttribute("aria-expanded", "false");

  const path = document.createElement("span");
  path.className = "variable-picker-path";
  const type = document.createElement("span");
  type.className = "variable-picker-type";
  const chevron = document.createElement("span");
  chevron.className = "variable-picker-chevron";
  chevron.textContent = "⌄";
  trigger.append(path, type, chevron);

  const panel = document.createElement("div");
  panel.className = "variable-picker-panel";
  panel.hidden = true;
  const search = document.createElement("input");
  search.className = "variable-picker-search";
  search.type = "search";
  search.placeholder = t("variables.searchPlaceholder");
  search.setAttribute("aria-label", t("variables.search"));
  const options = document.createElement("div");
  options.className = "variable-picker-options";
  const custom = document.createElement("input");
  custom.className = "variable-picker-custom";
  custom.placeholder = t("variables.customPath");
  custom.value = formatSelector(selector);
  custom.setAttribute("aria-label", t("variables.customPath"));
  panel.append(search, options, custom);
  wrapper.append(trigger, panel);

  const apply = (next) => {
    const normalized = Array.isArray(next) ? next : parseSelector(next);
    custom.setCustomValidity(normalized.length ? "" : t("variables.invalidSelector"));
    if (!normalized.length) return;
    onChange(structuredClone(normalized));
    update(normalized);
    panel.hidden = true;
    trigger.setAttribute("aria-expanded", "false");
  };
  const update = (next) => {
    const formatted = formatSelector(next);
    const match = suggestions.find((item) => formatSelector(item.selector) === formatted);
    path.textContent = formatted || t("variables.selectVariable");
    type.textContent = normalizeVariableType(match?.type ?? "any");
    custom.value = formatted;
  };
  const renderOptions = (query = "") => {
    options.innerHTML = "";
    const needle = query.trim().toLowerCase();
    const groups = groupSuggestions(nodes, suggestions, needle, t("variables.systemInput"));
    if (groups.length === 0) {
      const empty = document.createElement("div");
      empty.className = "variable-picker-empty";
      empty.textContent = t("variables.noMatching");
      options.append(empty);
      return;
    }
    for (const group of groups) {
      const section = document.createElement("section");
      section.className = "variable-picker-group";
      const label = document.createElement("div");
      label.className = "variable-picker-group-label";
      label.textContent = group.label;
      section.append(label);
      for (const item of group.items) {
        const option = document.createElement("button");
        option.className = "variable-picker-option";
        option.type = "button";
        option.setAttribute("role", "option");
        option.setAttribute("aria-selected", String(formatSelector(item.selector) === formatSelector(selector)));
        const name = document.createElement("span");
        name.textContent = formatSelector(item.selector);
        const badge = document.createElement("span");
        badge.textContent = normalizeVariableType(item.type);
        option.append(name, badge);
        option.addEventListener("click", () => apply(item.selector));
        section.append(option);
      }
      options.append(section);
    }
  };
  trigger.addEventListener("click", () => {
    panel.hidden = !panel.hidden;
    trigger.setAttribute("aria-expanded", String(!panel.hidden));
    if (!panel.hidden) {
      renderOptions(search.value);
      search.focus({ preventScroll: true });
    }
  });
  search.addEventListener("input", () => renderOptions(search.value));
  search.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    panel.hidden = true;
    trigger.setAttribute("aria-expanded", "false");
    trigger.focus({ preventScroll: true });
  });
  custom.addEventListener("change", () => apply(custom.value));
  custom.addEventListener("keydown", (event) => {
    if (event.key === "Enter") apply(custom.value);
  });
  update(selector);
  renderOptions();
  return wrapper;
}

// renderVariableInserter renders a trigger button that opens a searchable
// variable list; picking an item calls onInsert(selector) instead of
// replacing a bound value, so callers can splice a placeholder token into
// free text (e.g. the Agent system prompt) at the current cursor position.
export function renderVariableInserter({ node, nodes, edges, t, onInsert, chatVariables = null }) {
  const suggestions = variableSuggestions(nodes, node.id, edges, chatVariables);
  const wrapper = document.createElement("div");
  wrapper.className = "variable-picker variable-inserter";
  const trigger = document.createElement("button");
  trigger.type = "button";
  trigger.className = "variable-inserter-trigger";
  trigger.setAttribute("aria-haspopup", "listbox");
  trigger.setAttribute("aria-expanded", "false");
  trigger.textContent = t("variables.insertVariable");

  const panel = document.createElement("div");
  panel.className = "variable-picker-panel";
  panel.hidden = true;
  const search = document.createElement("input");
  search.className = "variable-picker-search";
  search.type = "search";
  search.placeholder = t("variables.searchPlaceholder");
  search.setAttribute("aria-label", t("variables.search"));
  const options = document.createElement("div");
  options.className = "variable-picker-options";
  panel.append(search, options);
  wrapper.append(trigger, panel);

  const close = () => {
    panel.hidden = true;
    trigger.setAttribute("aria-expanded", "false");
  };
  const renderOptions = (query = "") => {
    options.innerHTML = "";
    const needle = query.trim().toLowerCase();
    const groups = groupSuggestions(nodes, suggestions, needle, t("variables.systemInput"));
    if (groups.length === 0) {
      const empty = document.createElement("div");
      empty.className = "variable-picker-empty";
      empty.textContent = t("variables.noMatching");
      options.append(empty);
      return;
    }
    for (const group of groups) {
      const section = document.createElement("section");
      section.className = "variable-picker-group";
      const label = document.createElement("div");
      label.className = "variable-picker-group-label";
      label.textContent = group.label;
      section.append(label);
      for (const item of group.items) {
        const option = document.createElement("button");
        option.className = "variable-picker-option";
        option.type = "button";
        option.setAttribute("role", "option");
        const name = document.createElement("span");
        name.textContent = formatSelector(item.selector);
        const badge = document.createElement("span");
        badge.textContent = normalizeVariableType(item.type);
        option.append(name, badge);
        option.addEventListener("click", () => {
          onInsert(item.selector);
          close();
        });
        section.append(option);
      }
      options.append(section);
    }
  };
  trigger.addEventListener("click", () => {
    panel.hidden = !panel.hidden;
    trigger.setAttribute("aria-expanded", String(!panel.hidden));
    if (!panel.hidden) {
      renderOptions(search.value);
      search.focus({ preventScroll: true });
    }
  });
  search.addEventListener("input", () => renderOptions(search.value));
  search.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    close();
    trigger.focus({ preventScroll: true });
  });
  renderOptions();
  return wrapper;
}

export function renderVariablePool({ node, nodes, edges, t, chatVariables = null }) {
  const suggestions = variableSuggestions(nodes, node.id, edges, chatVariables);
  const section = document.createElement("section");
  section.className = "variable-pool";
  const header = document.createElement("div");
  header.className = "variable-pool-header";
  const titleWrap = document.createElement("div");
  titleWrap.className = "variable-pool-title";
  const icon = document.createElement("span");
  icon.className = "variable-pool-title-icon";
  icon.textContent = "◇";
  const title = document.createElement("strong");
  title.textContent = t("variables.pool");
  const context = document.createElement("small");
  context.textContent = node.name;
  const count = document.createElement("span");
  count.textContent = String(suggestions.length);
  titleWrap.append(icon, title, context);
  header.append(titleWrap, count);
  const hint = document.createElement("p");
  hint.className = "variable-pool-hint";
  hint.textContent = t("variables.poolHint");
  const search = document.createElement("input");
  search.className = "variable-pool-search";
  search.type = "search";
  search.placeholder = t("variables.searchPlaceholder");
  search.setAttribute("aria-label", t("variables.search"));
  const content = document.createElement("div");
  content.className = "variable-pool-content";
  const renderGroups = (query = "") => {
    content.innerHTML = "";
    const groups = groupSuggestions(nodes, suggestions, query.trim().toLowerCase(), t("variables.systemInput"));
    if (!groups.length) {
      const empty = document.createElement("div");
      empty.className = "variable-pool-empty";
      empty.textContent = query ? t("variables.noMatching") : t("variables.emptyPool");
      content.append(empty);
      return;
    }
    for (const group of groups) {
      const groupElement = document.createElement("section");
      groupElement.className = "variable-pool-group";
      const groupHeader = document.createElement("div");
      groupHeader.className = "variable-pool-group-header";
      const sourceIcon = document.createElement("span");
      sourceIcon.className = "variable-pool-source-icon";
      sourceIcon.textContent = group.label === t("variables.systemInput") ? "S" : "N";
      const label = document.createElement("span");
      label.className = "variable-pool-source";
      label.textContent = group.label;
      const groupCount = document.createElement("small");
      groupCount.textContent = String(group.items.length);
      groupHeader.append(sourceIcon, label, groupCount);
      groupElement.append(groupHeader);
      for (const item of group.items) {
        const row = document.createElement("div");
        row.className = "variable-pool-item";
        const itemIcon = document.createElement("span");
        itemIcon.className = "variable-pool-item-icon";
        itemIcon.textContent = "·";
        const name = document.createElement("code");
        name.textContent = formatSelector(item.selector);
        const badge = document.createElement("span");
        badge.textContent = normalizeVariableType(item.type);
        row.append(itemIcon, name, badge);
        groupElement.append(row);
      }
      content.append(groupElement);
    }
  };
  search.addEventListener("input", () => renderGroups(search.value));
  section.append(header, hint, search, content);
  renderGroups();
  return section;
}

function groupSuggestions(nodes, suggestions, query = "", systemLabel = "SYS · input") {
  const nodeByID = new Map((nodes ?? []).map((node) => [node.id, node]));
  const groups = new Map();
  for (const item of suggestions) {
    const text = `${formatSelector(item.selector)} ${item.type}`.toLowerCase();
    if (query && !text.includes(query)) continue;
    const root = item.selector[0] === "sys" ? "sys" : item.selector[0];
    if (!groups.has(root)) {
      const source = nodeByID.get(root);
      groups.set(root, { label: root === "sys" ? systemLabel : (source?.name ?? root), items: [] });
    }
    groups.get(root).items.push(item);
  }
  return [...groups.values()];
}
