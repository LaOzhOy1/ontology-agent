import { t } from "./i18n.js";

// ---------------------------------------------------------------------------
// Pure rule metadata and form logic (exported for unit tests).
// Field schemas mirror the config table in
// docs/rule-engine-implementation-spec.md section 5.3.
// ---------------------------------------------------------------------------

export const RULE_TYPES = [
  { id: "hide_capability", category: "narrow" },
  { id: "hide_projection", category: "narrow" },
  { id: "hide_path", category: "narrow" },
  { id: "forbid_filter", category: "narrow" },
  { id: "inject_filter", category: "narrow" },
  { id: "add_projection", category: "extend" },
  { id: "add_path", category: "extend" },
  { id: "override_constraint", category: "extend" },
];

export const RULE_CONFIG_FIELDS = {
  hide_capability: [],
  hide_projection: [],
  hide_path: [],
  forbid_filter: [{ key: "reason", kind: "string", required: true }],
  inject_filter: [
    { key: "projection_uri", kind: "string", required: true },
    { key: "operator", kind: "select", required: true, options: ["eq", "in", "gt", "lt", "contains"] },
    { key: "value", kind: "any", required: true },
  ],
  add_projection: [
    { key: "capability_class", kind: "string", required: true },
    { key: "predicate_uri", kind: "string", required: true },
    { key: "column", kind: "string", required: true },
    { key: "datatype", kind: "string", required: false },
    { key: "filterable", kind: "bool", required: false, default: true },
  ],
  add_path: [
    { key: "from_class", kind: "string", required: true },
    { key: "to_class", kind: "string", required: true },
    { key: "predicate_uri", kind: "string", required: true },
    { key: "child_column", kind: "string", required: true },
    { key: "parent_column", kind: "string", required: true },
  ],
  override_constraint: [
    { key: "target_id", kind: "string", required: true },
    { key: "field", kind: "select", required: true, options: ["mapping_valid", "domain_range_valid", "verified"] },
    { key: "value", kind: "bool", required: true },
  ],
};

export function ruleTypeIDs() {
  return RULE_TYPES.map((ruleType) => ruleType.id);
}

export function configFieldsForType(type) {
  return RULE_CONFIG_FIELDS[type] ?? [];
}

export function emptyRuleDraft() {
  return {
    id: null,
    name: "",
    description: "",
    type: "hide_projection",
    status: "active",
    priority: 0,
    ontology_id: "",
    target_iris: [],
    config: {},
  };
}

export function draftFromRule(rule) {
  return {
    id: rule.id ?? null,
    name: rule.name ?? "",
    description: rule.description ?? "",
    type: RULE_CONFIG_FIELDS[rule.type] ? rule.type : "hide_projection",
    status: rule.status === "inactive" ? "inactive" : "active",
    priority: Number.isFinite(rule.priority) ? rule.priority : 0,
    ontology_id: rule.ontology_id ?? "",
    target_iris: [...(rule.target_iris ?? [])],
    config: { ...(rule.config ?? {}) },
  };
}

// buildRulePayload converts an editor draft into the API Rule body:
// trims strings, drops empty optional fields, coerces bool/any config values.
export function buildRulePayload(draft) {
  const payload = {
    name: String(draft.name ?? "").trim(),
    type: draft.type,
    status: draft.status === "inactive" ? "inactive" : "active",
    priority: Number.parseInt(draft.priority, 10) || 0,
  };
  if (draft.id) payload.id = draft.id;
  const description = String(draft.description ?? "").trim();
  if (description) payload.description = description;
  const ontologyID = String(draft.ontology_id ?? "").trim();
  if (ontologyID) payload.ontology_id = ontologyID;
  const targetIRIs = (draft.target_iris ?? []).map((iri) => String(iri).trim()).filter(Boolean);
  if (targetIRIs.length) payload.target_iris = targetIRIs;
  const config = {};
  for (const field of configFieldsForType(draft.type)) {
    const raw = draft.config?.[field.key];
    if (field.kind === "bool") {
      if (raw === undefined || raw === null || raw === "") {
        if (field.default !== undefined) config[field.key] = field.default;
        continue;
      }
      config[field.key] = raw === true || raw === "true";
    } else if (field.kind === "any") {
      const text = String(raw ?? "").trim();
      if (text) config[field.key] = parseAnyValue(text);
    } else {
      const text = String(raw ?? "").trim();
      if (text) config[field.key] = text;
    }
  }
  if (Object.keys(config).length) payload.config = config;
  return payload;
}

function parseAnyValue(text) {
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

// validateRulePayload returns i18n error keys; empty array means valid.
export function validateRulePayload(payload) {
  const errors = [];
  if (!payload.name) errors.push({ key: "rules.errorNameRequired" });
  for (const field of configFieldsForType(payload.type)) {
    if (field.required && payload.config?.[field.key] === undefined) {
      errors.push({ key: "rules.errorConfigRequired", values: { field: field.key } });
    }
  }
  return errors;
}

export function filterRules(rules, query) {
  const text = String(query ?? "").trim().toLowerCase();
  if (!text) return [...rules];
  return rules.filter(
    (rule) =>
      rule.name?.toLowerCase().includes(text) ||
      rule.id?.toLowerCase().includes(text) ||
      rule.type?.toLowerCase().includes(text),
  );
}

export function sortRules(rules) {
  return [...rules].sort(
    (a, b) => (b.priority ?? 0) - (a.priority ?? 0) || String(a.name ?? "").localeCompare(String(b.name ?? "")),
  );
}

// ---------------------------------------------------------------------------
// Ontology management view: tab bar + business rule list / editor / preview.
// ---------------------------------------------------------------------------

const ONTOLOGY_TABS = ["ontology", "mapping", "capability", "rules", "permission"];

export function createOntologyView({ api, onBack, onToast }) {
  return new OntologyView(api, onBack, onToast);
}

class OntologyView {
  constructor(api, onBack, onToast) {
    this.api = api;
    this.onBack = onBack;
    this.onToast = onToast ?? (() => {});
    this.tab = "rules";
    this.rules = [];
    this.search = "";
    this.draft = null;
    this.preview = null;
    this.busy = false;
    this.elements = this.collectElements();
    this.populateTypeOptions();
    this.bindEvents();
  }

  populateTypeOptions() {
    const groups = { narrow: t("rules.categoryNarrow"), extend: t("rules.categoryExtend") };
    for (const [category, label] of Object.entries(groups)) {
      const group = document.createElement("optgroup");
      group.label = label;
      for (const ruleType of RULE_TYPES.filter((item) => item.category === category)) {
        const option = document.createElement("option");
        option.value = ruleType.id;
        option.textContent = `${t(`rules.type.${ruleType.id}`)} (${ruleType.id})`;
        group.append(option);
      }
      this.elements.type.append(group);
    }
  }

  collectElements() {
    return {
      back: document.querySelector("#ontologyBackButton"),
      tabs: document.querySelectorAll("[data-ontology-tab]"),
      panels: document.querySelectorAll("[data-ontology-panel]"),
      search: document.querySelector("#ruleSearchInput"),
      list: document.querySelector("#ruleList"),
      listState: document.querySelector("#ruleListState"),
      newRule: document.querySelector("#newRuleButton"),
      editorEmpty: document.querySelector("#ruleEditorEmpty"),
      form: document.querySelector("#ruleEditorForm"),
      editorTitle: document.querySelector("#ruleEditorTitle"),
      name: document.querySelector("#ruleNameInput"),
      description: document.querySelector("#ruleDescriptionInput"),
      type: document.querySelector("#ruleTypeSelect"),
      ontologyID: document.querySelector("#ruleOntologyIdInput"),
      priority: document.querySelector("#rulePriorityInput"),
      targetList: document.querySelector("#ruleTargetIRIList"),
      addTarget: document.querySelector("#addRuleTargetIRI"),
      configFields: document.querySelector("#ruleConfigFields"),
      previewButton: document.querySelector("#rulePreviewButton"),
      deleteButton: document.querySelector("#ruleDeleteButton"),
      cancelButton: document.querySelector("#ruleCancelButton"),
      previewPanel: document.querySelector("#rulePreviewPanel"),
      previewCapabilityCount: document.querySelector("#rulePreviewCapabilityCount"),
      previewCapabilities: document.querySelector("#rulePreviewCapabilities"),
      previewPathCount: document.querySelector("#rulePreviewPathCount"),
      previewPaths: document.querySelector("#rulePreviewPaths"),
    };
  }

  bindEvents() {
    this.elements.back.addEventListener("click", () => this.onBack());
    for (const button of this.elements.tabs) {
      button.addEventListener("click", () => this.setTab(button.dataset.ontologyTab));
    }
    this.elements.search.addEventListener("input", () => {
      this.search = this.elements.search.value;
      this.renderList();
    });
    this.elements.newRule.addEventListener("click", () => this.openEditor(null));
    this.elements.form.addEventListener("submit", (event) => {
      event.preventDefault();
      void this.save();
    });
    this.elements.cancelButton.addEventListener("click", () => this.closeEditor());
    this.elements.previewButton.addEventListener("click", () => void this.previewRule());
    this.elements.deleteButton.addEventListener("click", () => void this.removeRule());
    this.elements.type.addEventListener("change", () => {
      this.syncDraftFromForm();
      this.renderConfigFields();
      this.preview = null;
      this.renderPreview();
    });
    this.elements.addTarget.addEventListener("click", () => {
      this.syncDraftFromForm();
      this.draft.target_iris.push("");
      this.renderTargetIRIs();
      this.elements.targetList.querySelector("input:last-of-type")?.focus();
    });
  }

  async activate() {
    this.setTab("rules");
    await this.loadRules();
  }

  setTab(tab) {
    if (!ONTOLOGY_TABS.includes(tab)) return;
    this.tab = tab;
    for (const button of this.elements.tabs) {
      const active = button.dataset.ontologyTab === tab;
      button.classList.toggle("active", active);
      button.setAttribute("aria-selected", String(active));
    }
    for (const panel of this.elements.panels) {
      panel.classList.toggle("active", panel.dataset.ontologyPanel === tab);
    }
  }

  async loadRules() {
    this.elements.listState.textContent = t("common.loading");
    this.elements.listState.hidden = false;
    this.elements.list.innerHTML = "";
    try {
      const data = await this.api.listRules();
      this.rules = Array.isArray(data) ? data : (data.rules ?? []);
    } catch (error) {
      this.rules = [];
      this.onToast(t("rules.loadFailed", { error: error.message ?? error }), "error");
    }
    this.renderList();
  }

  renderList() {
    const visible = sortRules(filterRules(this.rules, this.search));
    this.elements.list.innerHTML = "";
    if (!visible.length) {
      this.elements.listState.textContent = this.search ? t("rules.emptySearch") : t("rules.empty");
      this.elements.listState.hidden = false;
      return;
    }
    this.elements.listState.hidden = true;
    for (const rule of visible) {
      this.elements.list.append(this.renderRuleCard(rule));
    }
  }

  renderRuleCard(rule) {
    const card = document.createElement("button");
    card.type = "button";
    card.className = "rule-card";
    if (this.draft?.id && this.draft.id === rule.id) card.classList.add("active");

    const main = document.createElement("span");
    main.className = "rule-card-main";
    const name = document.createElement("strong");
    name.textContent = rule.name || rule.id;
    const meta = document.createElement("span");
    meta.className = "rule-card-meta";
    const scope = rule.ontology_id ? rule.ontology_id : t("rules.scopeGlobal");
    const status = rule.status === "inactive" ? t("rules.statusInactive") : t("rules.statusActive");
    meta.textContent = `${this.typeLabel(rule.type)} · ${scope} · ${status}`;
    main.append(name, meta);

    const toggle = document.createElement("span");
    toggle.className = `rule-card-toggle ${rule.status === "inactive" ? "inactive" : "active"}`;
    toggle.setAttribute("role", "button");
    toggle.title = rule.status === "inactive" ? t("rules.activate") : t("rules.deactivate");
    toggle.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M13 2 4 14h6l-1 8 9-12h-6z"/></svg>';
    toggle.addEventListener("click", (event) => {
      event.stopPropagation();
      void this.toggleRule(rule.id);
    });

    card.append(main, toggle);
    card.addEventListener("click", () => this.openEditor(rule.id));
    return card;
  }

  typeLabel(type) {
    return t(`rules.type.${type}`);
  }

  openEditor(ruleID) {
    const rule = ruleID ? this.rules.find((item) => item.id === ruleID) : null;
    this.draft = rule ? draftFromRule(rule) : emptyRuleDraft();
    this.preview = null;
    this.renderEditor();
    this.renderList();
  }

  closeEditor() {
    this.draft = null;
    this.preview = null;
    this.renderEditor();
    this.renderList();
  }

  renderEditor() {
    const editing = Boolean(this.draft);
    this.elements.editorEmpty.hidden = editing;
    this.elements.form.hidden = !editing;
    if (!editing) {
      this.elements.previewPanel.hidden = true;
      return;
    }
    this.elements.editorTitle.textContent = this.draft.id ? t("rules.editorTitleEdit") : t("rules.editorTitleNew");
    this.elements.deleteButton.hidden = !this.draft.id;
    this.elements.name.value = this.draft.name;
    this.elements.description.value = this.draft.description;
    this.elements.type.value = this.draft.type;
    this.elements.ontologyID.value = this.draft.ontology_id;
    this.elements.priority.value = String(this.draft.priority);
    this.renderTargetIRIs();
    this.renderConfigFields();
    this.renderPreview();
  }

  renderTargetIRIs() {
    this.elements.targetList.innerHTML = "";
    this.draft.target_iris.forEach((iri, index) => {
      const row = document.createElement("div");
      row.className = "rule-iri-row";
      const input = document.createElement("input");
      input.type = "text";
      input.value = iri;
      input.placeholder = t("rules.targetIRIPlaceholder");
      input.addEventListener("input", () => {
        this.draft.target_iris[index] = input.value;
      });
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "icon-button compact";
      remove.title = t("rules.removeTargetIRI");
      remove.setAttribute("aria-label", t("rules.removeTargetIRI"));
      remove.innerHTML = '<svg viewBox="0 0 24 24"><path d="m7 7 10 10M17 7 7 17"/></svg>';
      remove.addEventListener("click", () => {
        this.draft.target_iris.splice(index, 1);
        this.renderTargetIRIs();
      });
      row.append(input, remove);
      this.elements.targetList.append(row);
    });
  }

  renderConfigFields() {
    const fields = configFieldsForType(this.draft.type);
    this.elements.configFields.innerHTML = "";
    if (!fields.length) {
      const hint = document.createElement("p");
      hint.className = "rule-config-empty";
      hint.textContent = t("rules.configEmpty");
      this.elements.configFields.append(hint);
      return;
    }
    for (const field of fields) {
      this.elements.configFields.append(this.renderConfigField(field));
    }
  }

  renderConfigField(field) {
    const label = document.createElement("label");
    label.className = "rule-config-field";
    const caption = document.createElement("span");
    caption.textContent = t(`rules.configKey.${field.key}`) + (field.required ? " *" : "");
    label.append(caption);
    const current = this.draft.config[field.key];
    if (field.kind === "select") {
      const select = document.createElement("select");
      for (const option of field.options) {
        const item = document.createElement("option");
        item.value = option;
        item.textContent = option;
        select.append(item);
      }
      select.value = current ?? field.options[0];
      this.draft.config[field.key] = select.value;
      select.addEventListener("change", () => {
        this.draft.config[field.key] = select.value;
      });
      label.append(select);
    } else if (field.kind === "bool") {
      const select = document.createElement("select");
      for (const option of ["true", "false"]) {
        const item = document.createElement("option");
        item.value = option;
        item.textContent = option;
        select.append(item);
      }
      select.value = String(current ?? field.default ?? "true");
      this.draft.config[field.key] = select.value === "true";
      select.addEventListener("change", () => {
        this.draft.config[field.key] = select.value === "true";
      });
      label.append(select);
    } else {
      const input = document.createElement("input");
      input.type = "text";
      input.value = current === undefined || current === null ? "" : typeof current === "string" ? current : JSON.stringify(current);
      input.placeholder = field.key;
      input.addEventListener("input", () => {
        this.draft.config[field.key] = input.value;
      });
      label.append(input);
    }
    return label;
  }

  syncDraftFromForm() {
    if (!this.draft) return;
    this.draft.name = this.elements.name.value;
    this.draft.description = this.elements.description.value;
    this.draft.type = this.elements.type.value;
    this.draft.ontology_id = this.elements.ontologyID.value;
    this.draft.priority = Number.parseInt(this.elements.priority.value, 10) || 0;
  }

  async save() {
    if (!this.draft || this.busy) return;
    this.syncDraftFromForm();
    const payload = buildRulePayload(this.draft);
    const [error] = validateRulePayload(payload);
    if (error) {
      this.onToast(t(error.key, error.values ?? {}), "error");
      return;
    }
    this.setBusy(true);
    try {
      const response = this.draft.id ? await this.api.updateRule(this.draft.id, payload) : await this.api.createRule(payload);
      const saved = response?.rule ?? response;
      this.onToast(t("rules.saved"));
      await this.loadRules();
      this.draft = draftFromRule(saved);
      this.renderEditor();
      this.renderList();
    } catch (error) {
      this.onToast(t("rules.saveFailed", { error: error.message ?? error }), "error");
    } finally {
      this.setBusy(false);
    }
  }

  async previewRule() {
    if (!this.draft || this.busy) return;
    this.syncDraftFromForm();
    const payload = buildRulePayload(this.draft);
    const [error] = validateRulePayload(payload);
    if (error) {
      this.onToast(t(error.key, error.values ?? {}), "error");
      return;
    }
    this.setBusy(true);
    try {
      this.preview = await this.api.previewRule(payload, payload.ontology_id ?? "");
      this.renderPreview();
    } catch (error) {
      this.onToast(t("rules.previewFailed", { error: error.message ?? error }), "error");
    } finally {
      this.setBusy(false);
    }
  }

  renderPreview() {
    if (!this.preview) {
      this.elements.previewPanel.hidden = true;
      return;
    }
    this.elements.previewPanel.hidden = false;
    const capabilities = this.preview.affected_capabilities ?? [];
    const paths = this.preview.affected_paths ?? [];
    this.elements.previewCapabilityCount.textContent = t("rules.previewCapabilities", { count: capabilities.length });
    this.elements.previewPathCount.textContent = t("rules.previewPaths", { count: paths.length });
    this.fillPreviewList(this.elements.previewCapabilities, capabilities);
    this.fillPreviewList(this.elements.previewPaths, paths);
  }

  fillPreviewList(container, items) {
    container.innerHTML = "";
    if (!items.length) {
      const empty = document.createElement("li");
      empty.className = "rule-preview-empty";
      empty.textContent = t("rules.previewEmpty");
      container.append(empty);
      return;
    }
    for (const item of items) {
      const entry = document.createElement("li");
      entry.textContent = previewItemText(item);
      container.append(entry);
    }
  }

  async toggleRule(ruleID) {
    if (this.busy) return;
    this.setBusy(true);
    try {
      const response = await this.api.toggleRule(ruleID);
      const updated = response?.rule ?? response;
      const index = this.rules.findIndex((rule) => rule.id === ruleID);
      if (index >= 0) this.rules[index] = updated;
      if (this.draft?.id === ruleID) this.draft.status = updated.status;
      this.onToast(t(updated.status === "inactive" ? "rules.toggleInactive" : "rules.toggleActive"));
      this.renderList();
    } catch (error) {
      this.onToast(t("rules.toggleFailed", { error: error.message ?? error }), "error");
    } finally {
      this.setBusy(false);
    }
  }

  async removeRule() {
    if (!this.draft?.id || this.busy) return;
    if (!globalThis.confirm?.(t("rules.deleteConfirm", { name: this.draft.name || this.draft.id }))) return;
    this.setBusy(true);
    try {
      await this.api.deleteRule(this.draft.id);
      this.onToast(t("rules.deleted"));
      this.closeEditor();
      await this.loadRules();
    } catch (error) {
      this.onToast(t("rules.deleteFailed", { error: error.message ?? error }), "error");
    } finally {
      this.setBusy(false);
    }
  }

  setBusy(busy) {
    this.busy = busy;
    this.elements.form.classList.toggle("is-busy", busy);
  }
}

function previewItemText(item) {
  if (typeof item === "string") return item;
  if (item && typeof item === "object") {
    const label = item.uri ?? item.name ?? item.id ?? item.iri ?? JSON.stringify(item);
    const changes = Array.isArray(item.changes) && item.changes.length ? ` — ${item.changes.join(", ")}` : "";
    return `${label}${changes}`;
  }
  return String(item);
}
