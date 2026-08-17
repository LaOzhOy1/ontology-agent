import { t } from "./i18n.js";
import { createArchitectureBanner } from "./architecture-banner.js";
import {
  catalogStats,
  catalogToCapabilityGraph,
  catalogToMappingGraph,
  catalogToOntologyGraph,
  classifyPreviewChanges,
  diffCapabilityGraphs,
  localName,
  renderCapabilityGraph,
  renderMappingGraph,
  renderOntologyForceGraph,
  termLabel,
} from "./ontology-graph.js";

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

// pickModeForRuleType maps a rule type to the graph-picker selection mode
// used when filling target_iris from the capability graph.
export function pickModeForRuleType(type) {
  switch (type) {
    case "hide_projection":
    case "forbid_filter":
      return "projection";
    case "hide_path":
      return "path";
    case "add_path":
      return "add_path";
    default:
      return "class";
  }
}

// pickModeForConfigKey maps an IRI-valued config field to a picker mode;
// null means the field has no picker support.
export function pickModeForConfigKey(key) {
  if (key === "predicate_uri" || key === "projection_uri") return "projection";
  if (key === "from_class" || key === "to_class" || key === "capability_class") return "class";
  return null;
}

// ---------------------------------------------------------------------------
// Ontology management view: architecture banner, D3 graph tabs and the
// business rule list / editor / preview workbench.
// ---------------------------------------------------------------------------

const ONTOLOGY_TABS = ["ontology", "mapping", "capability", "rules", "permission"];

const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export function createOntologyView({ api, onBack, onToast }) {
  return new OntologyView(api, onBack, onToast);
}

class OntologyView {
  constructor(api, onBack, onToast) {
    this.api = api;
    this.onBack = onBack;
    this.onToast = onToast ?? (() => {});
    this.tab = "ontology";
    this.rules = [];
    this.search = "";
    this.draft = null;
    this.preview = null;
    this.busy = false;
    this.context = { namespace: "default", ontologyId: "ontobiz-enterprise", version: "1" };
    this.catalog = null;
    this.enhancedCatalog = null;
    this.artifacts = null;
    this.applyRules = false;
    this.ttlVisible = false;
    this.selectedCapabilityURI = null;
    this.renderers = { ontology: null, mapping: null, capability: null, picker: null };
    this.pickerState = null;
    this.elements = this.collectElements();
    this.banner = createArchitectureBanner(this.elements.banner, { onNavigate: (tab) => this.setTab(tab) });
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
      banner: document.querySelector("#archBanner"),
      tabs: document.querySelectorAll("[data-ontology-tab]"),
      panels: document.querySelectorAll("[data-ontology-panel]"),
      ctxNamespace: document.querySelector("#ontCtxNamespace"),
      ctxOntology: document.querySelector("#ontCtxOntology"),
      ctxVersion: document.querySelector("#ontCtxVersion"),
      ctxLoad: document.querySelector("#ontCtxLoad"),
      ontologySearch: document.querySelector("#ontologySearch"),
      ontologyStage: document.querySelector("#ontologyStage"),
      ontologyGraph: document.querySelector("#ontologyGraph"),
      ontologyDetail: document.querySelector("#ontologyDetail"),
      ontologyState: document.querySelector("#ontologyState"),
      ttlToggle: document.querySelector("#ontologyTTLToggle"),
      ttlView: document.querySelector("#ontologyTTLView"),
      mappingGraph: document.querySelector("#mappingGraph"),
      mappingState: document.querySelector("#mappingState"),
      capabilityGraph: document.querySelector("#capabilityGraph"),
      capabilityDetail: document.querySelector("#capabilityDetail"),
      capabilityState: document.querySelector("#capabilityState"),
      applyRulesToggle: document.querySelector("#applyRulesToggle"),
      appliedRulesBadge: document.querySelector("#appliedRulesBadge"),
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
      pickTarget: document.querySelector("#pickRuleTargetIRI"),
      configFields: document.querySelector("#ruleConfigFields"),
      previewButton: document.querySelector("#rulePreviewButton"),
      deleteButton: document.querySelector("#ruleDeleteButton"),
      cancelButton: document.querySelector("#ruleCancelButton"),
      previewPanel: document.querySelector("#rulePreviewPanel"),
      previewCapabilityCount: document.querySelector("#rulePreviewCapabilityCount"),
      previewCapabilities: document.querySelector("#rulePreviewCapabilities"),
      previewPathCount: document.querySelector("#rulePreviewPathCount"),
      previewPaths: document.querySelector("#rulePreviewPaths"),
      pickDialog: document.querySelector("#graphPickDialog"),
      pickHint: document.querySelector("#graphPickHint"),
      pickCanvas: document.querySelector("#graphPickCanvas"),
      pickList: document.querySelector("#graphPickList"),
      pickSelection: document.querySelector("#graphPickSelection"),
      pickConfirm: document.querySelector("#graphPickConfirm"),
      pickCancel: document.querySelector("#graphPickCancel"),
      pickClose: document.querySelector("#graphPickClose"),
    };
  }

  bindEvents() {
    this.elements.back.addEventListener("click", () => this.onBack());
    for (const button of this.elements.tabs) {
      button.addEventListener("click", () => this.setTab(button.dataset.ontologyTab));
    }
    this.elements.ctxLoad.addEventListener("click", () => void this.loadContext());
    this.elements.ontologySearch.addEventListener("input", () => {
      this.renderers.ontology?.setSearch(this.elements.ontologySearch.value);
    });
    this.elements.ttlToggle.addEventListener("click", () => this.toggleTTL());
    this.elements.applyRulesToggle.addEventListener("change", () => void this.setApplyRules(this.elements.applyRulesToggle.checked));
    this.elements.pickTarget.addEventListener("click", () => this.openTargetPicker());
    this.elements.pickConfirm.addEventListener("click", () => this.confirmGraphPicker());
    this.elements.pickCancel.addEventListener("click", () => this.closeGraphPicker());
    this.elements.pickClose.addEventListener("click", () => this.closeGraphPicker());
    this.elements.pickDialog.addEventListener("click", (event) => {
      if (event.target === this.elements.pickDialog) this.closeGraphPicker();
    });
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
    this.setTab(this.tab);
    await Promise.all([this.loadRules(), this.loadContext()]);
  }

  localeChanged() {
    this.banner?.localeChanged();
    this.updateAppliedRulesBadge();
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
    this.renderActivePanel();
  }

  // -------------------------------------------------------------------------
  // Ontology context loading (artifacts + capability catalog).
  // -------------------------------------------------------------------------

  async loadContext() {
    this.context = {
      namespace: this.elements.ctxNamespace.value.trim() || "default",
      ontologyId: this.elements.ctxOntology.value.trim() || "ontobiz-enterprise",
      version: this.elements.ctxVersion.value.trim() || "1",
    };
    this.showPanelStates(t("common.loading"));
    try {
      const [artifactsResponse, capabilitiesResponse] = await Promise.all([
        this.api.getOntologyArtifacts(this.context.ontologyId, {
          namespace: this.context.namespace,
          version: this.context.version,
        }),
        this.api.getOntologyCapabilities(this.context.ontologyId, {
          namespace: this.context.namespace,
          version: this.context.version,
        }),
      ]);
      this.artifacts = artifactsResponse.artifacts ?? null;
      this.catalog = capabilitiesResponse.capabilities ?? this.artifacts?.capabilities ?? null;
    } catch (error) {
      this.artifacts = null;
      this.catalog = null;
      this.onToast(t("ontology.loadFailed", { error: error.message ?? error }), "error");
    }
    this.enhancedCatalog = null;
    this.applyRules = false;
    this.elements.applyRulesToggle.checked = false;
    this.selectedCapabilityURI = null;
    this.ttlVisible = false;
    this.syncTTLView();
    this.updateBannerStats();
    this.updateAppliedRulesBadge();
    this.renderActivePanel();
  }

  showPanelStates(text) {
    for (const element of [this.elements.ontologyState, this.elements.mappingState, this.elements.capabilityState]) {
      element.textContent = text;
      element.hidden = false;
    }
  }

  activeCatalog() {
    return this.applyRules && this.enhancedCatalog ? this.enhancedCatalog : this.catalog;
  }

  updateBannerStats() {
    const activeRules = this.rules.filter(
      (rule) => rule.status !== "inactive" && (!rule.ontology_id || rule.ontology_id === this.context.ontologyId),
    ).length;
    this.banner?.update({ ...catalogStats(this.catalog), rules: activeRules });
  }

  renderActivePanel() {
    if (this.tab === "ontology") this.renderOntologyPanel();
    else if (this.tab === "mapping") this.renderMappingPanel();
    else if (this.tab === "capability") this.renderCapabilityPanel();
  }

  // -------------------------------------------------------------------------
  // Ontology tab: class/property force graph + term detail + raw TTL view.
  // -------------------------------------------------------------------------

  renderOntologyPanel() {
    this.renderers.ontology?.destroy();
    this.renderers.ontology = null;
    const state = this.elements.ontologyState;
    if (!this.catalog) {
      state.textContent = t("ontology.noData");
      state.hidden = false;
      return;
    }
    const graph = catalogToOntologyGraph(this.catalog);
    if (!graph.nodes.length) {
      state.textContent = t("ontology.emptyGraph");
      state.hidden = false;
      return;
    }
    state.hidden = true;
    this.renderers.ontology = renderOntologyForceGraph(this.elements.ontologyGraph, graph, {
      onSelectTerm: (term) => this.showTermDetail(term),
      getLinkTerm: (link) => (this.catalog?.terms ?? []).find((term) => term.uri === link.uri) ?? null,
    });
    this.renderers.ontology.setSearch(this.elements.ontologySearch.value);
  }

  showTermDetail(term) {
    const panel = this.elements.ontologyDetail;
    panel.innerHTML = "";
    if (!term) {
      const empty = document.createElement("div");
      empty.className = "graph-detail-empty";
      empty.textContent = t("ontology.selectNode");
      panel.append(empty);
      return;
    }
    if (term.kind === "class") this.renderers.ontology?.focusNode(term.uri);

    const head = document.createElement("div");
    head.className = "graph-detail-head";
    const title = document.createElement("h3");
    title.textContent = termLabel(term);
    const badges = document.createElement("span");
    badges.className = "graph-detail-badges";
    const kind = document.createElement("i");
    kind.className = `term-badge ${term.kind}`;
    kind.textContent = term.kind === "class" ? t("ontology.kindClass") : t("ontology.kindProperty");
    const mapped = document.createElement("i");
    mapped.className = `term-badge ${term.mapped ? "mapped" : "unmapped"}`;
    mapped.textContent = term.mapped ? t("ontology.mapped") : t("ontology.unmapped");
    badges.append(kind, mapped);
    head.append(title, badges);
    panel.append(head);

    const uri = document.createElement("p");
    uri.className = "graph-detail-uri";
    uri.textContent = term.uri;
    panel.append(uri);

    if (term.comment) {
      const comment = document.createElement("p");
      comment.className = "graph-detail-comment";
      comment.textContent = term.comment;
      panel.append(comment);
    }

    const sections = [
      ["ontology.detail.domains", term.domains],
      ["ontology.detail.ranges", term.ranges],
      ["ontology.detail.superClasses", term.super_classes],
      ["ontology.detail.superProperties", term.super_properties],
      ["ontology.detail.equivalentClasses", term.equivalent_classes],
      ["ontology.detail.equivalentProperties", term.equivalent_properties],
      ["ontology.detail.inverseOf", term.inverse_of ? [term.inverse_of] : null],
    ];
    for (const [key, values] of sections) {
      if (!values?.length) continue;
      panel.append(this.detailListSection(t(key), values));
    }

    if (term.kind === "class") {
      const domainProperties = (this.catalog?.terms ?? []).filter(
        (item) => item.kind !== "class" && (item.domains ?? []).includes(term.uri),
      );
      if (domainProperties.length) {
        const section = this.detailListSection(
          t("ontology.detail.domainProperties"),
          domainProperties.map((item) => item.uri),
          (item, index) => {
            item.classList.add("graph-detail-link");
            item.addEventListener("click", () => this.showTermDetail(domainProperties[index]));
          },
        );
        panel.append(section);
      }
    }

    const addTarget = document.createElement("button");
    addTarget.type = "button";
    addTarget.className = "button secondary graph-detail-action";
    addTarget.textContent = t("ontology.addRuleTarget");
    addTarget.addEventListener("click", () => this.addRuleTarget(term.uri));
    panel.append(addTarget);
  }

  detailListSection(title, values, decorate) {
    const section = document.createElement("div");
    section.className = "graph-detail-section";
    const caption = document.createElement("strong");
    caption.textContent = title;
    const list = document.createElement("ul");
    values.forEach((value, index) => {
      const item = document.createElement("li");
      item.textContent = localName(value);
      item.title = value;
      decorate?.(item, index);
      list.append(item);
    });
    section.append(caption, list);
    return section;
  }

  toggleTTL() {
    this.ttlVisible = !this.ttlVisible;
    this.syncTTLView();
  }

  syncTTLView() {
    const content = this.artifacts?.ontology?.content ?? "";
    this.elements.ttlToggle.textContent = t(this.ttlVisible ? "ontology.hideTTL" : "ontology.viewTTL");
    this.elements.ttlView.hidden = !this.ttlVisible;
    this.elements.ontologyStage.hidden = this.ttlVisible;
    if (this.ttlVisible) this.elements.ttlView.textContent = content || t("ontology.noTTL");
  }

  // -------------------------------------------------------------------------
  // Mapping tab: table/column -> class/predicate bipartite graph.
  // -------------------------------------------------------------------------

  renderMappingPanel() {
    this.renderers.mapping?.destroy();
    this.renderers.mapping = null;
    const state = this.elements.mappingState;
    if (!this.catalog) {
      state.textContent = t("ontology.noData");
      state.hidden = false;
      return;
    }
    const graph = catalogToMappingGraph(this.catalog);
    if (!graph.tables.length && !graph.classes.length) {
      state.textContent = t("mapping.noData");
      state.hidden = false;
      return;
    }
    state.hidden = true;
    this.renderers.mapping = renderMappingGraph(this.elements.mappingGraph, graph, {
      onPickPredicate: (uri) => this.jumpToPredicate(uri),
    });
  }

  jumpToPredicate(uri) {
    const term = (this.catalog?.terms ?? []).find((item) => item.uri === uri);
    this.setTab("ontology");
    if (!term) return;
    this.elements.ontologySearch.value = termLabel(term);
    this.renderers.ontology?.setSearch(this.elements.ontologySearch.value);
    this.renderers.ontology?.focusNode(term.domains?.[0] ?? "");
    this.showTermDetail(term);
  }

  // -------------------------------------------------------------------------
  // Capability tab: capability graph + rule-enhanced view + detail sidebar.
  // -------------------------------------------------------------------------

  renderCapabilityPanel() {
    this.renderers.capability?.destroy();
    this.renderers.capability = null;
    const state = this.elements.capabilityState;
    const catalog = this.activeCatalog();
    if (!catalog) {
      state.textContent = t("ontology.noData");
      state.hidden = false;
      return;
    }
    const graph = catalogToCapabilityGraph(catalog);
    if (!graph.nodes.length) {
      state.textContent = t("capability.noData");
      state.hidden = false;
      return;
    }
    state.hidden = true;
    this.renderers.capability = renderCapabilityGraph(this.elements.capabilityGraph, graph, {
      onSelectNode: (node) => this.showCapabilityDetail(node),
    });
    if (this.selectedCapabilityURI) {
      const node = graph.nodes.find((item) => item.id === this.selectedCapabilityURI);
      if (node) {
        this.renderers.capability.focusNode(node.id);
        this.showCapabilityDetail(node);
      } else {
        // The selected class vanished from the (enhanced) graph — reset the
        // sidebar instead of leaving stale capability details on screen.
        this.showCapabilityDetail(null);
      }
    }
    this.updateAppliedRulesBadge();
  }

  async setApplyRules(on) {
    if (this.busy) return;
    if (on && !this.enhancedCatalog) {
      this.setBusy(true);
      try {
        const response = await this.api.getOntologyCapabilities(this.context.ontologyId, {
          namespace: this.context.namespace,
          version: this.context.version,
          applyRules: true,
        });
        this.enhancedCatalog = response.capabilities ?? null;
      } catch (error) {
        this.elements.applyRulesToggle.checked = false;
        this.onToast(t("capability.enhanceFailed", { error: error.message ?? error }), "error");
        return;
      } finally {
        this.setBusy(false);
      }
    }
    const diff = diffCapabilityGraphs(this.catalog, this.enhancedCatalog ?? this.catalog);
    if (on) {
      // Fade out soon-to-be-hidden elements, then swap in the enhanced graph
      // and flash newly added elements once.
      this.renderers.capability?.fadeOut(diff);
      await delay(650);
      if (!this.elements.applyRulesToggle.checked) return;
      this.applyRules = true;
      this.renderCapabilityPanel();
      this.renderers.capability?.flashAdded(diff);
      this.flashSidebarRows(diff.addedProjections, "added-flash");
    } else {
      this.applyRules = false;
      this.renderCapabilityPanel();
    }
    this.updateAppliedRulesBadge();
  }

  updateAppliedRulesBadge() {
    const badge = this.elements.appliedRulesBadge;
    const entries = this.applyRules ? (this.enhancedCatalog?.applied_rules ?? []) : [];
    badge.hidden = !this.applyRules;
    if (!this.applyRules) return;
    badge.textContent = t("capability.appliedRules", { count: entries.length });
    badge.title = entries.length
      ? entries.map((entry) => entry.rule_name || entry.rule_id).join("\n")
      : t("capability.noRulesApplied");
  }

  showCapabilityDetail(node) {
    const panel = this.elements.capabilityDetail;
    panel.innerHTML = "";
    if (!node) {
      this.selectedCapabilityURI = null;
      const empty = document.createElement("div");
      empty.className = "graph-detail-empty";
      empty.textContent = t("capability.selectNode");
      panel.append(empty);
      return;
    }
    this.selectedCapabilityURI = node.id;
    this.renderers.capability?.focusNode(node.id);
    const capability = node.capability;

    const head = document.createElement("div");
    head.className = "graph-detail-head";
    const title = document.createElement("h3");
    title.textContent = node.label;
    head.append(title);
    panel.append(head);
    const uri = document.createElement("p");
    uri.className = "graph-detail-uri";
    uri.textContent = node.id;
    panel.append(uri);

    if (!capability) {
      const note = document.createElement("p");
      note.className = "graph-detail-comment";
      note.textContent = t("capability.noCapability");
      panel.append(note);
      return;
    }

    const meta = document.createElement("p");
    meta.className = "graph-detail-comment";
    meta.textContent = t("capability.sourceTable", { table: capability.table_name || capability.triples_map_id || "—" });
    panel.append(meta);

    const verification = document.createElement("div");
    verification.className = "graph-detail-section verification-badges";
    const mappingBadge = document.createElement("i");
    mappingBadge.className = `term-badge ${capability.verification?.mapping_valid ? "mapped" : "invalid"}`;
    mappingBadge.textContent = t("capability.mappingValid", { valid: capability.verification?.mapping_valid ? "✓" : "✗" });
    const domainBadge = document.createElement("i");
    domainBadge.className = `term-badge ${capability.verification?.domain_range_valid ? "mapped" : "invalid"}`;
    domainBadge.textContent = t("capability.domainRangeValid", { valid: capability.verification?.domain_range_valid ? "✓" : "✗" });
    verification.append(mappingBadge, domainBadge);
    for (const issue of capability.verification?.issues ?? []) {
      const item = document.createElement("span");
      item.className = "verification-issue";
      item.textContent = issue;
      verification.append(item);
    }
    panel.append(verification);

    if (capability.required_filters?.length) {
      panel.append(this.detailListSection(t("capability.requiredFilters"), capability.required_filters));
    }

    // Projections table with per-row hide shortcut.
    const projectionSection = document.createElement("div");
    projectionSection.className = "graph-detail-section";
    const projectionTitle = document.createElement("strong");
    projectionTitle.textContent = t("capability.projections", { count: (capability.projections ?? []).length });
    projectionSection.append(projectionTitle);
    const table = document.createElement("table");
    table.className = "projection-table";
    const headRow = document.createElement("tr");
    for (const key of ["capability.projName", "capability.projFilterable", "capability.actions"]) {
      const cell = document.createElement("th");
      cell.textContent = t(key);
      headRow.append(cell);
    }
    table.append(headRow);
    for (const projection of capability.projections ?? []) {
      const row = document.createElement("tr");
      row.dataset.projectionKey = `${capability.id}|${projection.predicate_uri}`;
      const name = document.createElement("td");
      const nameText = document.createElement("span");
      nameText.textContent = projection.name || localName(projection.predicate_uri);
      nameText.title = projection.predicate_uri;
      name.append(nameText);
      const filterable = document.createElement("td");
      const badge = document.createElement("i");
      badge.className = `term-badge ${projection.filterable ? "mapped" : "invalid"}`;
      badge.textContent = projection.filterable ? t("capability.filterableYes") : t("capability.filterableNo");
      if (projection.filter_disabled_reason) badge.title = projection.filter_disabled_reason;
      filterable.append(badge);
      const actions = document.createElement("td");
      const hide = document.createElement("button");
      hide.type = "button";
      hide.className = "button secondary compact-button";
      hide.textContent = t("capability.hide");
      hide.addEventListener("click", () => this.draftHideRule("hide_projection", projection.predicate_uri));
      actions.append(hide);
      row.append(name, filterable, actions);
      table.append(row);
    }
    projectionSection.append(table);
    panel.append(projectionSection);

    // Query paths linked to this capability, with per-row hide shortcut.
    const paths = (this.activeCatalog()?.query_paths ?? []).filter((path) => (capability.query_path_ids ?? []).includes(path.id));
    if (paths.length) {
      const pathSection = document.createElement("div");
      pathSection.className = "graph-detail-section";
      const pathTitle = document.createElement("strong");
      pathTitle.textContent = t("capability.queryPaths", { count: paths.length });
      pathSection.append(pathTitle);
      for (const path of paths) {
        const row = document.createElement("div");
        row.className = "path-row";
        const label = document.createElement("span");
        label.className = "path-row-label";
        label.textContent = `${localName(path.from_class_uri)} → ${localName(path.to_class_uri)} · ${localName(path.predicate_uri)}`;
        label.title = path.predicate_uri;
        const badge = document.createElement("i");
        badge.className = `term-badge ${path.verified ? "mapped" : "invalid"}`;
        badge.textContent = path.verified ? t("capability.verified") : t("capability.unverified");
        const hide = document.createElement("button");
        hide.type = "button";
        hide.className = "button secondary compact-button";
        hide.textContent = t("capability.hide");
        hide.addEventListener("click", () => this.draftHideRule("hide_path", path.predicate_uri));
        row.append(label, badge, hide);
        pathSection.append(row);
      }
      panel.append(pathSection);
    }
  }

  flashSidebarRows(keys, klass) {
    if (!keys?.length) return;
    for (const row of this.elements.capabilityDetail.querySelectorAll("[data-projection-key]")) {
      if (keys.includes(row.dataset.projectionKey)) {
        row.classList.add(klass);
        setTimeout(() => row.classList.remove(klass), 1800);
      }
    }
  }

  // -------------------------------------------------------------------------
  // Rule workbench (list / editor / preview) + graph linkage.
  // -------------------------------------------------------------------------

  // addRuleTarget is the "⊕ 加入规则目标" entry from the ontology detail
  // panel: it jumps to the rules tab, opens a draft when needed, and fills
  // target_iris.
  addRuleTarget(iri) {
    if (!this.draft) this.openEditor(null);
    else this.syncDraftFromForm();
    if (!this.draft.target_iris.includes(iri)) this.draft.target_iris.push(iri);
    if (!this.draft.ontology_id) this.draft.ontology_id = this.context.ontologyId;
    this.setTab("rules");
    this.renderEditor();
    this.onToast(t("rules.targetAdded", { iri: localName(iri) }));
  }

  // draftHideRule is the per-row "隐藏" shortcut from the capability sidebar.
  draftHideRule(type, iri) {
    if (!this.draft) this.openEditor(null);
    else this.syncDraftFromForm();
    this.draft.type = type;
    if (!this.draft.ontology_id) this.draft.ontology_id = this.context.ontologyId;
    this.draft.target_iris = [iri];
    this.draft.config = {};
    this.setTab("rules");
    this.renderEditor();
    this.onToast(t("rules.draftFromGraph"));
  }

  // -------------------------------------------------------------------------
  // Graph picker modal (从图中选择).
  // -------------------------------------------------------------------------

  openTargetPicker() {
    if (!this.draft) return;
    this.syncDraftFromForm();
    const mode = pickModeForRuleType(this.draft.type);
    this.openGraphPicker({
      mode,
      onConfirm: (selection) => {
        if (mode === "add_path") {
          this.draft.config.from_class = selection[0].uri;
          this.draft.config.to_class = selection[1].uri;
          this.renderConfigFields();
          return;
        }
        for (const item of selection) {
          if (!this.draft.target_iris.includes(item.uri)) this.draft.target_iris.push(item.uri);
        }
        this.renderTargetIRIs();
      },
    });
  }

  openConfigPicker(field) {
    const mode = pickModeForConfigKey(field.key);
    if (!mode) return;
    this.openGraphPicker({
      mode,
      onConfirm: (selection) => {
        this.draft.config[field.key] = selection[0].uri;
        this.renderConfigFields();
      },
    });
  }

  openGraphPicker({ mode, onConfirm }) {
    if (!this.catalog) {
      this.onToast(t("ontology.noData"), "error");
      return;
    }
    this.pickerState = { mode, onConfirm, selection: [] };
    this.elements.pickDialog.hidden = false;
    const graph = catalogToCapabilityGraph(this.catalog);
    const selectMode = mode === "projection" ? null : mode === "path" ? "path" : "class";
    this.renderers.picker?.destroy();
    this.renderers.picker = renderCapabilityGraph(this.elements.pickCanvas, graph, {
      selectMode,
      onPick: (item) => this.handleGraphPick(item),
    });
    this.pickerGraph = graph;
    this.renderPickerList();
    this.syncPickerUI();
  }

  handleGraphPick(item) {
    const state = this.pickerState;
    if (!state) return;
    if (state.mode === "add_path") {
      if (state.selection.length >= 2) state.selection = [];
      state.selection.push(item);
    } else {
      state.selection = [item];
    }
    this.syncPickerUI();
  }

  pickerItems() {
    const mode = this.pickerState?.mode;
    const catalog = this.catalog;
    if (mode === "projection") {
      const items = [];
      for (const capability of catalog?.capabilities ?? []) {
        for (const projection of capability.projections ?? []) {
          items.push({
            kind: "projection",
            uri: projection.predicate_uri,
            label: `${localName(capability.subject_class_uri)} · ${projection.name || localName(projection.predicate_uri)}`,
          });
        }
      }
      return items;
    }
    if (mode === "path") {
      return (catalog?.query_paths ?? []).map((path) => ({
        kind: "path",
        uri: path.predicate_uri,
        id: path.id,
        label: `${localName(path.from_class_uri)} → ${localName(path.to_class_uri)} · ${localName(path.predicate_uri)}`,
      }));
    }
    const terms = new Map((catalog?.terms ?? []).map((term) => [term.uri, term]));
    return (this.pickerGraph?.nodes ?? []).map((node) => ({
      kind: "class",
      uri: node.id,
      label: terms.get(node.id) ? termLabel(terms.get(node.id)) : node.label,
    }));
  }

  renderPickerList() {
    const list = this.elements.pickList;
    list.innerHTML = "";
    for (const item of this.pickerItems()) {
      const row = document.createElement("button");
      row.type = "button";
      row.className = "graph-pick-item";
      row.dataset.uri = item.uri;
      const label = document.createElement("span");
      label.textContent = item.label;
      const uri = document.createElement("small");
      uri.textContent = item.uri;
      row.append(label, uri);
      row.addEventListener("click", () => this.handleGraphPick(item));
      list.append(row);
    }
  }

  syncPickerUI() {
    const state = this.pickerState;
    if (!state) return;
    const needed = state.mode === "add_path" ? 2 : 1;
    const hintKey =
      state.mode === "add_path"
        ? state.selection.length === 0
          ? "picker.hint.addPathFrom"
          : "picker.hint.addPathTo"
        : `picker.hint.${state.mode}`;
    this.elements.pickHint.textContent = t(hintKey);
    this.elements.pickConfirm.disabled = state.selection.length < needed;
    this.elements.pickSelection.textContent = state.selection.length
      ? state.selection.map((item) => item.label || localName(item.uri)).join("  →  ")
      : t("picker.empty");
    for (const row of this.elements.pickList.querySelectorAll(".graph-pick-item")) {
      row.classList.toggle("selected", state.selection.some((item) => item.uri === row.dataset.uri));
    }
  }

  confirmGraphPicker() {
    const state = this.pickerState;
    if (!state) return;
    const needed = state.mode === "add_path" ? 2 : 1;
    if (state.selection.length < needed) return;
    state.onConfirm(state.selection);
    this.closeGraphPicker();
  }

  closeGraphPicker() {
    this.renderers.picker?.destroy();
    this.renderers.picker = null;
    this.pickerGraph = null;
    this.pickerState = null;
    this.elements.pickDialog.hidden = true;
  }

  // -------------------------------------------------------------------------
  // Rule list / editor / preview (existing behavior).
  // -------------------------------------------------------------------------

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
    this.updateBannerStats();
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
      const wrapper = document.createElement("span");
      wrapper.className = "rule-config-input";
      const input = document.createElement("input");
      input.type = "text";
      input.value = current === undefined || current === null ? "" : typeof current === "string" ? current : JSON.stringify(current);
      input.placeholder = field.key;
      input.addEventListener("input", () => {
        this.draft.config[field.key] = input.value;
      });
      wrapper.append(input);
      if (pickModeForConfigKey(field.key)) {
        const pick = document.createElement("button");
        pick.type = "button";
        pick.className = "button secondary compact-button";
        pick.textContent = t("rules.pickFromGraph");
        pick.addEventListener("click", (event) => {
          event.preventDefault();
          this.openConfigPicker(field);
        });
        wrapper.append(pick);
      }
      label.append(wrapper);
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
      // Show the preview diff on the capability graph: affected elements
      // flash red, additions flash green, then restore after a few seconds.
      const highlight = classifyPreviewChanges(this.preview);
      if (highlight.hasChanges) {
        this.setTab("capability");
        this.renderers.capability?.flashTemporary(highlight, 2800);
      }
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
      this.updateBannerStats();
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
