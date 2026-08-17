// Ontology graph data transforms (pure, unit-tested) and D3 renderers.
// Renderers resolve d3 lazily from globalThis so this module stays importable
// in Node unit tests where no d3 global exists.

// ---------------------------------------------------------------------------
// Pure helpers and catalog -> graph transforms.
// ---------------------------------------------------------------------------

export function localName(uri) {
  const text = String(uri ?? "");
  const hash = text.lastIndexOf("#");
  const slash = text.lastIndexOf("/");
  const cut = Math.max(hash, slash);
  const name = cut >= 0 ? text.slice(cut + 1) : text;
  return name || text;
}

export function termLabel(term) {
  return term?.label || localName(term?.uri);
}

// isPropertyTerm covers both object_property and datatype_property kinds.
function isPropertyTerm(term) {
  return term?.kind !== undefined && term.kind !== "class";
}

// catalogStats feeds the architecture banner counters.
export function catalogStats(catalog) {
  const terms = catalog?.terms ?? [];
  return {
    classes: terms.filter((term) => term.kind === "class").length,
    properties: terms.filter(isPropertyTerm).length,
    mappings: (catalog?.mappings ?? []).length,
    capabilities: (catalog?.capabilities ?? []).length,
    paths: (catalog?.query_paths ?? []).length,
  };
}

// catalogToOntologyGraph builds the force-graph model for the ontology tab:
// class nodes, property edges (inverse pairs merged into one bidirectional
// edge) and gray dashed subClassOf edges.
export function catalogToOntologyGraph(catalog) {
  const terms = catalog?.terms ?? [];
  const classes = terms.filter((term) => term.kind === "class");
  const properties = terms.filter(isPropertyTerm);
  const classURIs = new Set(classes.map((term) => term.uri));

  const domainCounts = new Map();
  for (const property of properties) {
    for (const domain of property.domains ?? []) {
      domainCounts.set(domain, (domainCounts.get(domain) ?? 0) + 1);
    }
  }

  const nodes = classes.map((term) => ({
    id: term.uri,
    label: termLabel(term),
    mapped: Boolean(term.mapped),
    degree: domainCounts.get(term.uri) ?? 0,
    term,
  }));

  const links = [];
  const byURI = new Map(properties.map((term) => [term.uri, term]));
  const merged = new Set();
  for (const property of properties) {
    if (merged.has(property.uri)) continue;
    const inverse = property.inverse_of ? byURI.get(property.inverse_of) : null;
    if (inverse) merged.add(inverse.uri);
    const label = inverse ? `${termLabel(property)} ⇄ ${termLabel(inverse)}` : termLabel(property);
    const domains = (property.domains ?? []).filter((uri) => classURIs.has(uri));
    const ranges = (property.ranges ?? []).filter((uri) => classURIs.has(uri));
    for (const domain of domains) {
      for (const range of ranges) {
        links.push({
          id: `prop:${property.uri}:${domain}:${range}`,
          source: domain,
          target: range,
          kind: "property",
          label,
          bidirectional: Boolean(inverse),
          uri: property.uri,
          inverseURI: inverse?.uri ?? null,
        });
      }
    }
  }
  for (const term of classes) {
    for (const superClass of term.super_classes ?? []) {
      if (!classURIs.has(superClass)) continue;
      links.push({
        id: `sub:${term.uri}:${superClass}`,
        source: term.uri,
        target: superClass,
        kind: "subclass",
        label: "subClassOf",
        uri: term.uri,
      });
    }
  }
  return { nodes, links };
}

// catalogToMappingGraph builds the bipartite model for the mapping tab:
// tables with columns on the left, classes with predicates on the right,
// column -> predicate links plus JOIN lines between parent/child tables.
export function catalogToMappingGraph(catalog) {
  const mappings = catalog?.mappings ?? [];
  const tables = new Map();
  const classes = new Map();
  const links = [];
  const joins = [];
  const joinSeen = new Set();

  // Triples map ID -> table name, used to normalize JOIN parents whether they
  // come from raw mapping bindings or compiled query paths.
  const tableByTriplesMap = new Map();
  for (const mapping of mappings) {
    if (mapping.table_name && !tableByTriplesMap.has(mapping.triples_map_id)) {
      tableByTriplesMap.set(mapping.triples_map_id, mapping.table_name);
    }
  }
  for (const capability of catalog?.capabilities ?? []) {
    if (capability.table_name && !tableByTriplesMap.has(capability.triples_map_id)) {
      tableByTriplesMap.set(capability.triples_map_id, capability.table_name);
    }
  }

  for (const mapping of mappings) {
    const tableName = mapping.table_name || mapping.triples_map_id;
    if (!tables.has(tableName)) tables.set(tableName, { name: tableName, columns: [] });
    const table = tables.get(tableName);
    if (!classes.has(mapping.class_uri)) {
      classes.set(mapping.class_uri, { uri: mapping.class_uri, label: localName(mapping.class_uri), predicates: [] });
    }
    const klass = classes.get(mapping.class_uri);
    if (!klass.predicates.some((predicate) => predicate.uri === mapping.predicate_uri)) {
      klass.predicates.push({ uri: mapping.predicate_uri, label: localName(mapping.predicate_uri) });
    }
    if (mapping.column) {
      if (!table.columns.includes(mapping.column)) table.columns.push(mapping.column);
      links.push({
        id: mapping.id,
        table: tableName,
        column: mapping.column,
        classURI: mapping.class_uri,
        classLabel: klass.label,
        predicateURI: mapping.predicate_uri,
        predicateLabel: localName(mapping.predicate_uri),
      });
    }
    if (mapping.parent_triples_map && mapping.join_conditions?.length) {
      const parentTable = tableByTriplesMap.get(mapping.parent_triples_map) ?? mapping.parent_triples_map;
      for (const condition of mapping.join_conditions) {
        const key = `${tableName}.${condition.child_column}->${parentTable}.${condition.parent_column}`;
        if (joinSeen.has(key)) continue;
        joinSeen.add(key);
        joins.push({
          id: `join:${key}`,
          childTable: tableName,
          childColumn: condition.child_column,
          parentTable,
          parentColumn: condition.parent_column,
        });
      }
    }
  }
  // JOIN conditions also live on compiled query paths (keyed by triples map
  // IDs); surface them as table-to-table join lines as well.
  for (const path of catalog?.query_paths ?? []) {
    if (!path.parent_triples_map || !path.join_conditions?.length) continue;
    const childTable = tableByTriplesMap.get(path.triples_map_id) ?? path.triples_map_id;
    const parentTable = tableByTriplesMap.get(path.parent_triples_map) ?? path.parent_triples_map;
    for (const condition of path.join_conditions) {
      const key = `${childTable}.${condition.child_column}->${parentTable}.${condition.parent_column}`;
      if (joinSeen.has(key)) continue;
      joinSeen.add(key);
      joins.push({
        id: `join:${key}`,
        childTable,
        childColumn: condition.child_column,
        parentTable,
        parentColumn: condition.parent_column,
      });
    }
  }
  return {
    tables: [...tables.values()].sort((a, b) => a.name.localeCompare(b.name)),
    classes: [...classes.values()].sort((a, b) => a.label.localeCompare(b.label)),
    links,
    joins,
  };
}

// catalogToCapabilityGraph builds the capability tab model: capability class
// nodes plus query-path edges. Nodes referenced only by paths still appear
// (without a capability payload).
export function catalogToCapabilityGraph(catalog) {
  const capabilities = catalog?.capabilities ?? [];
  const paths = catalog?.query_paths ?? [];
  const nodeMap = new Map();
  const ensureNode = (uri) => {
    if (!nodeMap.has(uri)) nodeMap.set(uri, { id: uri, label: localName(uri), capability: null });
    return nodeMap.get(uri);
  };
  for (const capability of capabilities) {
    const node = ensureNode(capability.subject_class_uri);
    node.capability = capability;
  }
  const links = paths.map((path) => {
    ensureNode(path.from_class_uri);
    ensureNode(path.to_class_uri);
    return {
      id: path.id,
      source: path.from_class_uri,
      target: path.to_class_uri,
      kind: "path",
      predicate: path.predicate_uri,
      label: localName(path.predicate_uri) + (path.direction === "inverse" ? " ⇄" : ""),
      verified: path.verified !== false,
      direction: path.direction ?? "forward",
      inverseOf: path.inverse_of ?? "",
      path,
    };
  });
  return { nodes: [...nodeMap.values()], links };
}

// diffCapabilityGraphs compares the raw catalog with its rule-enhanced copy.
// Keys are stable identifiers usable as DOM keys: capability class URIs, path
// IDs and `capabilityID|predicateURI` projection keys.
export function diffCapabilityGraphs(base, enhanced) {
  const diff = {
    hiddenCapabilities: [],
    addedCapabilities: [],
    hiddenPaths: [],
    addedPaths: [],
    hiddenProjections: [],
    addedProjections: [],
    disabledFilters: [],
  };
  const baseCaps = new Map((base?.capabilities ?? []).map((cap) => [cap.id, cap]));
  const nextCaps = new Map((enhanced?.capabilities ?? []).map((cap) => [cap.id, cap]));
  for (const [id, cap] of baseCaps) {
    const next = nextCaps.get(id);
    if (!next) {
      diff.hiddenCapabilities.push(cap.subject_class_uri);
      continue;
    }
    const basePredicates = new Map((cap.projections ?? []).map((p) => [p.predicate_uri, p]));
    const nextPredicates = new Map((next.projections ?? []).map((p) => [p.predicate_uri, p]));
    for (const [uri, projection] of basePredicates) {
      const updated = nextPredicates.get(uri);
      if (!updated) diff.hiddenProjections.push(`${id}|${uri}`);
      else if (projection.filterable && !updated.filterable) diff.disabledFilters.push(`${id}|${uri}`);
    }
    for (const uri of nextPredicates.keys()) {
      if (!basePredicates.has(uri)) diff.addedProjections.push(`${id}|${uri}`);
    }
  }
  for (const [id, cap] of nextCaps) {
    if (!baseCaps.has(id)) diff.addedCapabilities.push(cap.subject_class_uri);
  }
  const basePaths = new Set((base?.query_paths ?? []).map((path) => path.id));
  const nextPaths = new Set((enhanced?.query_paths ?? []).map((path) => path.id));
  for (const id of basePaths) if (!nextPaths.has(id)) diff.hiddenPaths.push(id);
  for (const id of nextPaths) if (!basePaths.has(id)) diff.addedPaths.push(id);
  return diff;
}

// classifyPreviewChanges turns a POST /rules/preview response into graph
// highlight sets: red for removals/restrictions, green for additions.
export function classifyPreviewChanges(preview) {
  const red = { nodes: [], links: [] };
  const green = { nodes: [], links: [] };
  const classify = (changes) => {
    const text = (changes ?? []).join(" ");
    if (/hidden|disabled|unlinked|overridden/.test(text)) return "red";
    if (/added|injected|linked/.test(text)) return "green";
    return "red";
  };
  for (const item of preview?.affected_capabilities ?? []) {
    (classify(item.changes) === "red" ? red : green).nodes.push(item.uri ?? item.id);
  }
  for (const item of preview?.affected_paths ?? []) {
    (classify(item.changes) === "red" ? red : green).links.push(item.id);
  }
  return { red, green, hasChanges: Boolean(red.nodes.length || red.links.length || green.nodes.length || green.links.length) };
}

// ---------------------------------------------------------------------------
// D3 renderers (browser only).
// ---------------------------------------------------------------------------

function ensureD3() {
  const d3 = globalThis.d3;
  if (!d3) throw new Error("d3 is not loaded; include vendor/d3.min.js before app.js");
  return d3;
}

function createTooltip(container) {
  const tip = document.createElement("div");
  tip.className = "graph-tooltip";
  tip.hidden = true;
  container.append(tip);
  return {
    show(event, html) {
      tip.innerHTML = html;
      tip.hidden = false;
      const bounds = container.getBoundingClientRect();
      const x = Math.min(event.clientX - bounds.left + 14, bounds.width - tip.offsetWidth - 8);
      const y = Math.min(event.clientY - bounds.top + 14, bounds.height - tip.offsetHeight - 8);
      tip.style.left = `${Math.max(4, x)}px`;
      tip.style.top = `${Math.max(4, y)}px`;
    },
    hide() {
      tip.hidden = true;
    },
  };
}

function escapeHTML(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

function nodeRadius(node) {
  return 15 + Math.min(16, Math.sqrt(Math.max(0, node.degree)) * 5);
}

// fitViewBox reframes the SVG around the settled node layout so no node sits
// outside the viewport when the simulation comes to rest.
function fitViewBox(svg, nodes, fallbackWidth, fallbackHeight) {
  if (!nodes.length) return;
  const pad = 60;
  const xs = nodes.map((node) => node.x);
  const ys = nodes.map((node) => node.y);
  const minX = Math.min(...xs) - pad;
  const maxX = Math.max(...xs) + pad;
  const minY = Math.min(...ys) - pad;
  const maxY = Math.max(...ys) + pad;
  const w = Math.max(maxX - minX, 200);
  const h = Math.max(maxY - minY, 200);
  // Preserve the stage aspect ratio so the fitted view is not distorted.
  const aspect = fallbackWidth / fallbackHeight;
  const adjustedW = Math.max(w, h * aspect);
  const adjustedH = Math.max(h, w / aspect);
  const cx = (minX + maxX) / 2;
  const cy = (minY + maxY) / 2;
  svg.attr("viewBox", [cx - adjustedW / 2, cy - adjustedH / 2, adjustedW, adjustedH]);
}

// renderOntologyForceGraph draws the class/property force graph. options:
// { onSelectTerm(term), getLinkTerm(link) -> term|null }.
export function renderOntologyForceGraph(container, graph, options = {}) {
  const d3 = ensureD3();
  container.innerHTML = "";
  container.classList.add("graph-dark");
  const width = container.clientWidth || 960;
  const height = container.clientHeight || 560;
  const tooltip = createTooltip(container);

  const svg = d3.select(container).append("svg").attr("class", "graph-svg").attr("viewBox", [0, 0, width, height]);
  const defs = svg.append("defs");
  const addMarker = (id, klass) =>
    defs.append("marker")
      .attr("id", id)
      .attr("viewBox", "0 -5 10 10")
      .attr("refX", 10)
      .attr("refY", 0)
      .attr("markerWidth", 7)
      .attr("markerHeight", 7)
      .attr("orient", "auto")
      .append("path")
      .attr("class", klass)
      .attr("d", "M0,-5L10,0L0,5");
  addMarker("onto-arrow", "marker-property");
  addMarker("onto-arrow-sub", "marker-subclass");
  addMarker("onto-arrow-start", "marker-property");

  const layer = svg.append("g");
  svg.call(
    d3.zoom().scaleExtent([0.25, 4]).on("zoom", (event) => {
      layer.attr("transform", event.transform);
      tooltip.hide();
    }),
  );

  const nodes = graph.nodes.map((node) => ({ ...node }));
  const nodeById = new Map(nodes.map((node) => [node.id, node]));
  const links = graph.links
    .filter((link) => nodeById.has(link.source) && nodeById.has(link.target))
    .map((link) => ({ ...link }));

  const link = layer.append("g")
    .attr("class", "graph-links")
    .selectAll("line")
    .data(links)
    .join("line")
    .attr("class", (d) => `graph-link ${d.kind}${d.bidirectional ? " bidirectional" : ""}`)
    .attr("marker-end", (d) => `url(#${d.kind === "subclass" ? "onto-arrow-sub" : "onto-arrow"})`)
    .attr("marker-start", (d) => (d.bidirectional ? "url(#onto-arrow-start)" : null));

  const linkLabel = layer.append("g")
    .attr("class", "graph-link-labels")
    .selectAll("text")
    .data(links.filter((d) => d.kind === "property"))
    .join("text")
    .attr("class", "graph-link-label")
    .text((d) => d.label);

  const node = layer.append("g")
    .attr("class", "graph-nodes")
    .selectAll("g")
    .data(nodes)
    .join("g")
    .attr("class", (d) => `graph-node${d.mapped ? " mapped" : " unmapped"}`)
    .call(
      d3.drag()
        // Treat sub-4px gestures as clicks, not drags, so node click
        // handlers still fire after an imperfect pointer press.
        .clickDistance(4)
        .on("start", (event, d) => {
          if (!event.active) simulation.alphaTarget(0.3).restart();
          d.fx = d.x;
          d.fy = d.y;
        })
        .on("drag", (event, d) => {
          d.fx = event.x;
          d.fy = event.y;
        })
        .on("end", (event, d) => {
          if (!event.active) simulation.alphaTarget(0);
          d.fx = null;
          d.fy = null;
        }),
    );
  node.append("circle").attr("r", nodeRadius);
  node.append("text").attr("class", "graph-node-label").attr("dy", (d) => nodeRadius(d) + 14).text((d) => d.label);

  node
    .on("mouseenter", (event, d) => {
      tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.id)}</span>`);
    })
    .on("mousemove", (event, d) => tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.id)}</span>`))
    .on("mouseleave", () => tooltip.hide())
    .on("click", (event, d) => {
      event.stopPropagation();
      options.onSelectTerm?.(d.term);
    });
  link
    .on("mouseenter", (event, d) => {
      tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.uri)}</span>`);
    })
    .on("mousemove", (event, d) => tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.uri)}</span>`))
    .on("mouseleave", () => tooltip.hide())
    .on("click", (event, d) => {
      event.stopPropagation();
      const term = options.getLinkTerm?.(d);
      if (term) options.onSelectTerm?.(term);
    });
  svg.on("click", () => options.onSelectTerm?.(null));

  const ticked = () => {
    link
      .attr("x1", (d) => d.source.x)
      .attr("y1", (d) => d.source.y)
      .attr("x2", (d) => d.target.x)
      .attr("y2", (d) => d.target.y);
    linkLabel
      .attr("x", (d) => (d.source.x + d.target.x) / 2)
      .attr("y", (d) => (d.source.y + d.target.y) / 2 - 4);
    node.attr("transform", (d) => `translate(${d.x},${d.y})`);
  };
  const simulation = d3.forceSimulation(nodes)
    .force("link", d3.forceLink(links).id((d) => d.id).distance(130))
    .force("charge", d3.forceManyBody().strength(-420))
    .force("center", d3.forceCenter(width / 2, height / 2))
    .force("x", d3.forceX(width / 2).strength(0.07))
    .force("y", d3.forceY(height / 2).strength(0.1))
    .force("collide", d3.forceCollide((d) => nodeRadius(d) + 26))
    .on("tick", ticked)
    .on("end", () => fitViewBox(svg, nodes, width, height));

  // Run the layout synchronously instead of relying on wall-clock ticks:
  // headless throttling makes live convergence unpredictable, and a settled
  // static layout keeps the graph stable for screenshots and testing. Drag
  // still reheats the simulation interactively. Note d3's manual tick() does
  // NOT dispatch tick/end events, so the DOM update and viewBox fit are
  // invoked explicitly afterwards.
  simulation.stop();
  simulation.tick(400);
  ticked();
  fitViewBox(svg, nodes, width, height);

  return {
    setSearch(text) {
      const query = String(text ?? "").trim().toLowerCase();
      const matched = new Set(
        query
          ? nodes.filter((d) => d.label.toLowerCase().includes(query) || d.id.toLowerCase().includes(query)).map((d) => d.id)
          : nodes.map((d) => d.id),
      );
      node.classed("dimmed", (d) => !matched.has(d.id));
      link.classed("dimmed", (d) => !query || !(matched.has(d.source.id ?? d.source) && matched.has(d.target.id ?? d.target)));
      linkLabel.classed("dimmed", (d) => !query || !(matched.has(d.source.id ?? d.source) && matched.has(d.target.id ?? d.target)));
    },
    focusNode(uri) {
      node.classed("focused", (d) => d.id === uri);
    },
    destroy() {
      simulation.stop();
      container.innerHTML = "";
      container.classList.remove("graph-dark");
    },
  };
}

// renderMappingGraph draws the static bipartite mapping view. options:
// { onPickPredicate(uri) }.
export function renderMappingGraph(container, graph, options = {}) {
  const d3 = ensureD3();
  container.innerHTML = "";
  container.classList.add("graph-dark");
  const tooltip = createTooltip(container);

  const TABLE_W = 250;
  const RIGHT_W = 280;
  const ROW_H = 22;
  const HEAD_H = 30;
  const GAP = 16;
  const PAD = 24;
  const width = Math.max(container.clientWidth || 960, TABLE_W + RIGHT_W + 320);
  const rightX = width - RIGHT_W - PAD;

  const points = new Map();
  const tableBoxes = new Map();
  let y = PAD;
  for (const table of graph.tables) {
    tableBoxes.set(table.name, { x: PAD, y, w: TABLE_W, h: HEAD_H + table.columns.length * ROW_H + 8 });
    y += HEAD_H;
    for (const column of table.columns) {
      points.set(`col:${table.name}.${column}`, { x: PAD + TABLE_W, y: y + ROW_H / 2 });
      y += ROW_H;
    }
    y += 8 + GAP;
  }
  const leftHeight = y;
  y = PAD;
  for (const klass of graph.classes) {
    y += HEAD_H;
    for (const predicate of klass.predicates) {
      points.set(`pred:${klass.uri}|${predicate.uri}`, { x: rightX, y: y + ROW_H / 2 });
      y += ROW_H;
    }
    y += 8 + GAP;
  }
  const contentHeight = Math.max(leftHeight, y);
  const containerHeight = container.clientHeight || 560;
  const height = Math.max(contentHeight, containerHeight);
  // Vertically center small graphs inside the available stage.
  const offsetY = contentHeight < containerHeight ? (containerHeight - contentHeight) / 2 : 0;
  if (offsetY > 0) {
    for (const point of points.values()) point.y += offsetY;
    for (const box of tableBoxes.values()) box.y += offsetY;
  }

  const svg = d3.select(container).append("svg")
    .attr("class", "graph-svg mapping-svg")
    .attr("width", width)
    .attr("height", height)
    .attr("viewBox", [0, 0, width, height]);
  const defs = svg.append("defs");
  defs.append("marker")
    .attr("id", "map-join-arrow")
    .attr("viewBox", "0 -5 10 10")
    .attr("refX", 10)
    .attr("refY", 0)
    .attr("markerWidth", 7)
    .attr("markerHeight", 7)
    .attr("orient", "auto")
    .append("path")
    .attr("class", "marker-join")
    .attr("d", "M0,-5L10,0L0,5");

  // Table groups.
  const tableGroup = svg.append("g").selectAll("g").data(graph.tables).join("g").attr("class", "mapping-table");
  tableGroup.append("rect")
    .attr("x", (d) => tableBoxes.get(d.name).x)
    .attr("y", (d) => tableBoxes.get(d.name).y + offsetY * 0)
    .attr("width", TABLE_W)
    .attr("height", (d) => tableBoxes.get(d.name).h)
    .attr("rx", 8)
    .attr("class", "mapping-table-box");
  tableGroup.append("text")
    .attr("x", PAD + 12)
    .attr("y", (d) => tableBoxes.get(d.name).y + 20)
    .attr("class", "mapping-table-name")
    .text((d) => d.name);
  const columnRow = tableGroup.selectAll("g.mapping-col").data((d) => d.columns.map((column) => ({ table: d.name, column }))).join("g").attr("class", "mapping-col");
  columnRow.append("text")
    .attr("x", PAD + 20)
    .attr("y", (d) => points.get(`col:${d.table}.${d.column}`).y + 4)
    .attr("class", "mapping-col-name")
    .text((d) => d.column);
  columnRow.append("circle")
    .attr("cx", (d) => points.get(`col:${d.table}.${d.column}`).x)
    .attr("cy", (d) => points.get(`col:${d.table}.${d.column}`).y)
    .attr("r", 3.5)
    .attr("class", "mapping-port");

  // Class groups.
  const classYStart = new Map();
  {
    let cursor = PAD + offsetY;
    for (const klass of graph.classes) {
      classYStart.set(klass.uri, cursor);
      cursor += HEAD_H + klass.predicates.length * ROW_H + 8 + GAP;
    }
  }
  const classGroup = svg.append("g").selectAll("g").data(graph.classes).join("g").attr("class", "mapping-class");
  classGroup.append("rect")
    .attr("x", rightX)
    .attr("y", (d) => classYStart.get(d.uri))
    .attr("width", RIGHT_W)
    .attr("height", (d) => HEAD_H + d.predicates.length * ROW_H + 8)
    .attr("rx", 8)
    .attr("class", "mapping-class-box");
  classGroup.append("text")
    .attr("x", rightX + 12)
    .attr("y", (d) => classYStart.get(d.uri) + 20)
    .attr("class", "mapping-class-name")
    .text((d) => d.label);
  const predicateRow = classGroup.selectAll("g.mapping-pred").data((d) => d.predicates.map((predicate) => ({ klass: d, predicate }))).join("g")
    .attr("class", "mapping-pred")
    .on("click", (event, d) => {
      event.stopPropagation();
      options.onPickPredicate?.(d.predicate.uri);
    });
  predicateRow.append("circle")
    .attr("cx", (d) => points.get(`pred:${d.klass.uri}|${d.predicate.uri}`).x)
    .attr("cy", (d) => points.get(`pred:${d.klass.uri}|${d.predicate.uri}`).y)
    .attr("r", 3.5)
    .attr("class", "mapping-port predicate");
  predicateRow.append("text")
    .attr("x", rightX + 16)
    .attr("y", (d) => points.get(`pred:${d.klass.uri}|${d.predicate.uri}`).y + 4)
    .attr("class", "mapping-pred-name")
    .text((d) => d.predicate.label);

  // Column -> predicate links.
  svg.append("g")
    .selectAll("path")
    .data(graph.links.filter((d) => points.has(`col:${d.table}.${d.column}`) && points.has(`pred:${d.classURI}|${d.predicateURI}`)))
    .join("path")
    .attr("class", "mapping-link")
    .attr("d", (d) => {
      const from = points.get(`col:${d.table}.${d.column}`);
      const to = points.get(`pred:${d.classURI}|${d.predicateURI}`);
      const midX = (from.x + to.x) / 2;
      return `M${from.x},${from.y} C${midX},${from.y} ${midX},${to.y} ${to.x},${to.y}`;
    })
    .on("mouseenter", function (event, d) {
      d3.select(this).classed("hover", true);
      tooltip.show(
        event,
        `<strong>${escapeHTML(d.table)}.${escapeHTML(d.column)}</strong><span>→ ${escapeHTML(d.predicateLabel)} → ${escapeHTML(d.classLabel)}</span>`,
      );
    })
    .on("mousemove", function (event, d) {
      d3.select(this).classed("hover", true);
      tooltip.show(
        event,
        `<strong>${escapeHTML(d.table)}.${escapeHTML(d.column)}</strong><span>→ ${escapeHTML(d.predicateLabel)} → ${escapeHTML(d.classLabel)}</span>`,
      );
    })
    .on("mouseleave", function () {
      d3.select(this).classed("hover", false);
      tooltip.hide();
    });

  // JOIN lines between child and parent tables.
  svg.append("g")
    .selectAll("path")
    .data(graph.joins.filter((d) => tableBoxes.has(d.childTable) && tableBoxes.has(d.parentTable)))
    .join("path")
    .attr("class", "mapping-join")
    .attr("marker-end", "url(#map-join-arrow)")
    .attr("d", (d) => {
      const child = tableBoxes.get(d.childTable);
      const parent = tableBoxes.get(d.parentTable);
      const fromY = child.y + child.h + 4;
      const toY = parent.y + parent.h + 4;
      return `M${child.x + 40},${fromY} C${child.x + 40},${fromY + 24} ${parent.x + 120},${toY + 24} ${parent.x + 120},${toY}`;
    })
    .on("mouseenter", function (event, d) {
      d3.select(this).classed("hover", true);
      tooltip.show(event, `<strong>JOIN</strong><span>${escapeHTML(d.childTable)}.${escapeHTML(d.childColumn)} = ${escapeHTML(d.parentTable)}.${escapeHTML(d.parentColumn)}</span>`);
    })
    .on("mouseleave", function () {
      d3.select(this).classed("hover", false);
      tooltip.hide();
    });

  return {
    destroy() {
      container.innerHTML = "";
      container.classList.remove("graph-dark");
    },
  };
}

// renderCapabilityGraph draws capability class nodes and query-path edges.
// options: { onSelectNode(node), selectMode: "class"|"path"|null,
// onPick({kind, uri, id, label}) }.
export function renderCapabilityGraph(container, graph, options = {}) {
  const d3 = ensureD3();
  container.innerHTML = "";
  container.classList.add("graph-dark");
  const width = container.clientWidth || 960;
  const height = container.clientHeight || 560;
  const tooltip = createTooltip(container);
  const selectMode = options.selectMode ?? null;

  const svg = d3.select(container).append("svg").attr("class", "graph-svg").attr("viewBox", [0, 0, width, height]);
  const defs = svg.append("defs");
  defs.append("marker")
    .attr("id", "cap-arrow")
    .attr("viewBox", "0 -5 10 10")
    .attr("refX", 10)
    .attr("refY", 0)
    .attr("markerWidth", 7)
    .attr("markerHeight", 7)
    .attr("orient", "auto")
    .append("path")
    .attr("class", "marker-capability")
    .attr("d", "M0,-5L10,0L0,5");

  const layer = svg.append("g");
  svg.call(
    d3.zoom().scaleExtent([0.25, 4]).on("zoom", (event) => {
      layer.attr("transform", event.transform);
      tooltip.hide();
    }),
  );

  const nodes = graph.nodes.map((node) => ({ ...node }));
  const nodeById = new Map(nodes.map((node) => [node.id, node]));
  const links = graph.links
    .filter((link) => nodeById.has(link.source) && nodeById.has(link.target))
    .map((link) => ({ ...link }));

  const link = layer.append("g")
    .attr("class", "graph-links")
    .selectAll("line")
    .data(links)
    .join("line")
    .attr("class", (d) => `cap-link${d.verified ? "" : " unverified"}${selectMode === "path" ? " pickable" : ""}`)
    .attr("marker-end", "url(#cap-arrow)");
  const linkLabel = layer.append("g")
    .selectAll("text")
    .data(links)
    .join("text")
    .attr("class", "graph-link-label")
    .text((d) => d.label);

  const node = layer.append("g")
    .attr("class", "graph-nodes")
    .selectAll("g")
    .data(nodes)
    .join("g")
    .attr("class", (d) => `cap-node${d.capability ? "" : " stub"}${selectMode === "class" ? " pickable" : ""}`)
    .call(
      d3.drag()
        // Treat sub-4px gestures as clicks, not drags, so node click
        // handlers still fire after an imperfect pointer press.
        .clickDistance(4)
        .on("start", (event, d) => {
          if (!event.active) simulation.alphaTarget(0.3).restart();
          d.fx = d.x;
          d.fy = d.y;
        })
        .on("drag", (event, d) => {
          d.fx = event.x;
          d.fy = event.y;
        })
        .on("end", (event, d) => {
          if (!event.active) simulation.alphaTarget(0);
          d.fx = null;
          d.fy = null;
        }),
    );
  node.append("circle").attr("r", 17);
  node.append("text").attr("class", "graph-node-label").attr("dy", 31).text((d) => d.label);

  node
    .on("mouseenter", (event, d) => tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.id)}</span>`))
    .on("mousemove", (event, d) => tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.id)}</span>`))
    .on("mouseleave", () => tooltip.hide())
    .on("click", (event, d) => {
      event.stopPropagation();
      if (selectMode === "class") {
        options.onPick?.({ kind: "class", uri: d.id, id: d.capability?.id ?? "", label: d.label });
        return;
      }
      if (!selectMode) options.onSelectNode?.(d);
    });
  const pickPath = (event, d) => {
    event.stopPropagation();
    options.onPick?.({ kind: "path", uri: d.predicate, id: d.id, label: d.label });
  };
  link
    .on("mouseenter", (event, d) => tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.predicate)}</span>`))
    .on("mousemove", (event, d) => tooltip.show(event, `<strong>${escapeHTML(d.label)}</strong><span>${escapeHTML(d.predicate)}</span>`))
    .on("mouseleave", () => tooltip.hide())
    .on("click", (event, d) => {
      if (selectMode === "path") pickPath(event, d);
    });
  svg.on("click", () => {
    if (!selectMode) options.onSelectNode?.(null);
  });

  const ticked = () => {
    link
      .attr("x1", (d) => d.source.x)
      .attr("y1", (d) => d.source.y)
      .attr("x2", (d) => d.target.x)
      .attr("y2", (d) => d.target.y);
    linkLabel
      .attr("x", (d) => (d.source.x + d.target.x) / 2)
      .attr("y", (d) => (d.source.y + d.target.y) / 2 - 4);
    node.attr("transform", (d) => `translate(${d.x},${d.y})`);
  };
  const simulation = d3.forceSimulation(nodes)
    .force("link", d3.forceLink(links).id((d) => d.id).distance(150))
    .force("charge", d3.forceManyBody().strength(-380))
    .force("center", d3.forceCenter(width / 2, height / 2))
    .force("x", d3.forceX(width / 2).strength(0.08))
    .force("y", d3.forceY(height / 2).strength(0.12))
    .force("collide", d3.forceCollide(48))
    .on("tick", ticked)
    .on("end", () => fitViewBox(svg, nodes, width, height));

  // Same synchronous-layout strategy as the ontology force graph.
  simulation.stop();
  simulation.tick(400);
  ticked();
  fitViewBox(svg, nodes, width, height);

  const applySets = (klass, nodeURIs, linkIDs) => {
    node.classed(klass, (d) => nodeURIs.includes(d.id));
    link.classed(klass, (d) => linkIDs.includes(d.id));
  };

  return {
    // fadeOut marks soon-to-be-removed elements before the enhanced graph is
    // rendered, producing a visible fade transition.
    fadeOut(diff) {
      applySets("removing", diff.hiddenCapabilities ?? [], diff.hiddenPaths ?? []);
    },
    // flashAdded plays the one-shot green glow on newly added elements.
    flashAdded(diff) {
      applySets("added-flash", diff.addedCapabilities ?? [], diff.addedPaths ?? []);
    },
    // flashTemporary highlights preview diff sets and restores after `ms`.
    flashTemporary(highlight, ms = 2600) {
      applySets("flash-red", highlight.red?.nodes ?? [], highlight.red?.links ?? []);
      applySets("flash-green", highlight.green?.nodes ?? [], highlight.green?.links ?? []);
      globalThis.setTimeout?.(() => {
        node.classed("flash-red", false).classed("flash-green", false);
        link.classed("flash-red", false).classed("flash-green", false);
      }, ms);
    },
    focusNode(uri) {
      node.classed("focused", (d) => d.id === uri);
    },
    destroy() {
      simulation.stop();
      container.innerHTML = "";
      container.classList.remove("graph-dark");
    },
  };
}
