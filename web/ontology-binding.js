// Ontology binding panel for the agent node inspector: picks an ontology,
// version and data mappings from the standalone ontology service and stores
// the selection as the top-level `ontology_binding` of the Agent definition.
// Selecting a binding also wires the `ontology-service` MCP server into the
// agent node's `mcp_server_ids`.

export const ONTOLOGY_MCP_SERVER_ID = "ontology-service";

// normalizeOntologyBinding keeps only a well-formed binding or returns null.
export function normalizeOntologyBinding(value) {
  if (!value || typeof value !== "object") return null;
  const ontologyID = String(value.ontology_id ?? "").trim();
  if (!ontologyID) return null;
  const binding = { ontology_id: ontologyID };
  const version = String(value.version ?? "").trim();
  if (version) binding.version = version;
  binding.mapping_ids = Array.isArray(value.mapping_ids) ? value.mapping_ids.map(String).filter(Boolean) : [];
  return binding;
}

// syncOntologyMCPServer adds/removes the ontology MCP server id alongside the
// binding so the runtime exposes the ontology tools to this agent.
export function syncOntologyMCPServer(config, binding) {
  const ids = Array.isArray(config.mcp_server_ids) ? config.mcp_server_ids : [];
  const has = ids.includes(ONTOLOGY_MCP_SERVER_ID);
  if (binding && !has) config.mcp_server_ids = [...ids, ONTOLOGY_MCP_SERVER_ID];
  if (!binding && has) config.mcp_server_ids = ids.filter((id) => id !== ONTOLOGY_MCP_SERVER_ID);
}

// ontologyOptionsFromRecords collapses registry records into unique ontologies.
export function ontologyOptionsFromRecords(records) {
  const seen = new Map();
  for (const record of Array.isArray(records) ? records : []) {
    const id = String(record?.ontology_id ?? "").trim();
    if (!id || seen.has(id)) continue;
    seen.set(id, { id, label: String(record?.title ?? "").trim() || id });
  }
  return [...seen.values()];
}

// versionsFromRecords lists the published versions of one ontology.
export function versionsFromRecords(records, ontologyID) {
  const versions = [];
  for (const record of Array.isArray(records) ? records : []) {
    if (String(record?.ontology_id ?? "") !== ontologyID) continue;
    const version = String(record?.version ?? "").trim();
    if (version && !versions.includes(version)) versions.push(version);
  }
  return versions;
}

// mappingOptionsFromCatalog lists selectable mapping ids. The ontology tools
// match mapping_ids against QueryCapability.TriplesMapID, so the multi-select
// offers the unique triples map ids of the compiled capability catalog.
export function mappingOptionsFromCatalog(catalog) {
  const options = [];
  const seen = new Set();
  const push = (value) => {
    const id = String(value ?? "").trim();
    if (id && !seen.has(id)) {
      seen.add(id);
      options.push(id);
    }
  };
  for (const mapping of catalog?.mappings ?? []) push(mapping?.triples_map_id ?? mapping?.id);
  for (const capability of catalog?.capabilities ?? []) push(capability?.triples_map_id);
  return options;
}

// createOntologyBindingPanel renders the config-group section. The binding
// itself lives on the Agent definition (top-level `ontology_binding`), exposed
// through getBinding/setBinding; the agent node only receives the ontology
// MCP server id. Data is fetched lazily through the ontology service API and
// cached; `onRefresh` re-renders the inspector once a request settles,
// `onCommit` persists a binding change.
export function createOntologyBindingPanel({ api, t, getBinding, setBinding, onCommit, onRefresh }) {
  const cache = { records: null, error: "", loading: false, catalogs: new Map() };

  function ensureOntologies() {
    if (cache.records || cache.error || cache.loading) return;
    cache.loading = true;
    api.listOntologies()
      .then((response) => { cache.records = Array.isArray(response?.ontologies) ? response.ontologies : []; })
      .catch((error) => { cache.error = error?.message ?? String(error); })
      .finally(() => { cache.loading = false; onRefresh(); });
  }

  function catalogEntry(ontologyID, version) {
    const key = `${ontologyID}@${version || ""}`;
    if (!cache.catalogs.has(key)) cache.catalogs.set(key, { status: "idle", options: [], error: "" });
    return cache.catalogs.get(key);
  }

  function ensureCatalog(ontologyID, version) {
    const entry = catalogEntry(ontologyID, version);
    if (entry.status !== "idle") return;
    entry.status = "loading";
    api.getOntologyCapabilities(ontologyID, { version: version || undefined })
      .then((response) => {
        entry.options = mappingOptionsFromCatalog(response?.capabilities);
        entry.status = "ready";
      })
      .catch((error) => {
        entry.error = error?.message ?? String(error);
        entry.status = "error";
      })
      .finally(() => onRefresh());
  }

  function hint(text, variant = "") {
    const element = document.createElement("div");
    element.className = `field-hint ${variant}`.trim();
    element.textContent = text;
    return element;
  }

  function commit(node, binding) {
    setBinding(binding);
    syncOntologyMCPServer(node.config, binding);
    onCommit();
  }

  function render(node) {
    ensureOntologies();
    const binding = getBinding();
    const section = document.createElement("section");
    section.className = "config-group ontology-binding-group";

    const header = document.createElement("div");
    header.className = "config-group-header";
    const title = document.createElement("div");
    title.className = "config-group-title";
    const label = document.createElement("div");
    label.className = "config-group-label";
    label.textContent = t("inspector.ontologyBinding");
    const meta = document.createElement("div");
    meta.className = "config-group-meta";
    meta.textContent = binding ? binding.ontology_id : t("inspector.ontologyBindingNone");
    title.append(label, meta);
    header.append(title);
    section.append(header);

    const body = document.createElement("div");
    body.className = "config-group-body";

    if (cache.error) {
      body.append(hint(t("inspector.ontologyBindingLoadFailed", { error: cache.error }), "warning"));
    }

    const ontologyField = document.createElement("div");
    ontologyField.className = "field";
    const ontologyLabel = document.createElement("label");
    ontologyLabel.textContent = t("inspector.ontologyBindingOntology");
    const ontologySelect = document.createElement("select");
    ontologySelect.append(new Option(t("inspector.ontologyBindingNone"), ""));
    for (const option of ontologyOptionsFromRecords(cache.records)) {
      ontologySelect.append(new Option(option.label === option.id ? option.id : `${option.label} (${option.id})`, option.id));
    }
    ontologySelect.value = binding?.ontology_id ?? "";
    if (cache.loading) ontologySelect.disabled = true;
    ontologySelect.addEventListener("change", () => {
      const ontologyID = ontologySelect.value;
      if (!ontologyID) {
        commit(node, null);
        return;
      }
      const next = { ontology_id: ontologyID, mapping_ids: [] };
      commit(node, next);
    });
    ontologyField.append(ontologyLabel, ontologySelect);
    body.append(ontologyField);

    if (binding) {
      const versions = versionsFromRecords(cache.records, binding.ontology_id);
      const versionField = document.createElement("div");
      versionField.className = "field";
      const versionLabel = document.createElement("label");
      versionLabel.textContent = t("inspector.ontologyBindingVersion");
      const versionSelect = document.createElement("select");
      versionSelect.append(new Option(t("inspector.ontologyBindingLatest"), ""));
      for (const version of versions) versionSelect.append(new Option(version, version));
      versionSelect.value = binding.version ?? "";
      versionSelect.addEventListener("change", () => {
        commit(node, { ontology_id: binding.ontology_id, ...(versionSelect.value ? { version: versionSelect.value } : {}), mapping_ids: binding.mapping_ids ?? [] });
      });
      versionField.append(versionLabel, versionSelect);
      body.append(versionField);

      ensureCatalog(binding.ontology_id, binding.version ?? "");
      const entry = catalogEntry(binding.ontology_id, binding.version ?? "");
      const mappingField = document.createElement("div");
      mappingField.className = "field";
      const mappingLabel = document.createElement("label");
      mappingLabel.textContent = t("inspector.ontologyBindingMappings");
      mappingField.append(mappingLabel);
      if (entry.status === "loading" || entry.status === "idle") {
        mappingField.append(hint(t("inspector.ontologyBindingMappingsLoading")));
      } else if (entry.status === "error") {
        mappingField.append(hint(t("inspector.ontologyBindingLoadFailed", { error: entry.error }), "warning"));
      } else if (!entry.options.length) {
        mappingField.append(hint(t("inspector.ontologyBindingNoMappings")));
      } else {
        const list = document.createElement("div");
        list.className = "ontology-binding-mappings";
        const selected = new Set(binding.mapping_ids ?? []);
        for (const id of entry.options) {
          const row = document.createElement("label");
          row.className = "ontology-binding-mapping";
          const checkbox = document.createElement("input");
          checkbox.type = "checkbox";
          checkbox.checked = selected.has(id);
          checkbox.addEventListener("change", () => {
            const next = new Set(selected);
            if (checkbox.checked) next.add(id);
            else next.delete(id);
            commit(node, { ...binding, mapping_ids: entry.options.filter((option) => next.has(option)) });
          });
          const text = document.createElement("span");
          text.textContent = id;
          row.append(checkbox, text);
          list.append(row);
        }
        mappingField.append(list);
      }
      body.append(mappingField);
    }

    body.append(hint(t("inspector.ontologyBindingHint")));
    section.append(body);
    return section;
  }

  return { render };
}
