import {
  conditionOperatorNeedsValue,
  canonicalizeConditionOperator,
  comparisonValueType,
  defaultLiteralForVariableType,
  defaultOperatorForVariableType,
  formatConditionLiteral,
  nextConditionCaseID,
  normalizeVariableType,
  operatorsForVariableType,
  parseConditionLiteral,
} from "./if-else-config.js";
import { formatSelector, variableSuggestions } from "./variable-selectors.js";

// Tracks which nodes have their outgoing-routes section manually expanded, so
// an inspector re-render does not collapse it again. Routes with a missing
// source handle always force the section open regardless of this set.
const userExpandedRoutes = new Set();

export function renderIfElseEditor(options) {
  const editor = {
    ...options,
    nodes: options.nodes ?? [],
    edges: options.edges ?? [],
    onDirty: options.onDirty ?? (() => {}),
    onRender: options.onRender ?? (() => {}),
    onInspectorRender: options.onInspectorRender ?? (() => {}),
    onEdgesChanged: options.onEdgesChanged ?? (() => {}),
  };
  const fragment = document.createDocumentFragment();
  fragment.append(renderCaseEditor(editor), renderElseField(editor), renderRoutes(editor));
  return fragment;
}

function renderCaseEditor(editor) {
  const { node, t } = editor;
  const wrapper = document.createElement("section");
  wrapper.className = "field if-else-editor";
  const heading = document.createElement("div");
  heading.className = "field-label-row if-else-editor-heading";
  const label = document.createElement("label");
  label.textContent = t("ifElse.cases");
  const addCase = document.createElement("button");
  addCase.className = "button ghost compact-button";
  addCase.type = "button";
  addCase.textContent = t("ifElse.addCase");
  addCase.addEventListener("click", () => {
    node.config.cases.push({
      id: nextConditionCaseID(node.config.cases),
      logical_operator: "and",
      conditions: [newCondition(editor)],
    });
    editor.onDirty();
    editor.onRender();
  });
  heading.append(label, addCase);

  const list = document.createElement("div");
  list.className = "if-else-case-list";
  for (const [caseIndex, conditionCase] of (node.config.cases ?? []).entries()) {
    list.append(renderCase(editor, conditionCase, caseIndex));
  }
  if (!node.config.cases?.length) list.append(createHint(t("ifElse.noCases"), "warning"));
  wrapper.append(heading, list, createHint(t("ifElse.visualHint")));
  return wrapper;
}

function renderCase(editor, conditionCase, caseIndex) {
  const { node, t } = editor;
  const card = document.createElement("article");
  card.className = "if-else-case-card";
  const header = document.createElement("div");
  header.className = "if-else-case-header";
  const title = document.createElement("strong");
  title.textContent = t("ifElse.caseTitle", { index: caseIndex + 1 });
  const caseID = document.createElement("input");
  caseID.className = "if-else-case-id";
  caseID.value = conditionCase.id;
  caseID.placeholder = `case_${caseIndex + 1}`;
  caseID.title = t("ifElse.branchId");
  caseID.addEventListener("change", () => {
    const nextID = caseID.value.trim();
    const duplicate = node.config.cases.some((item) => item !== conditionCase && item.id === nextID);
    if (!nextID || duplicate || nextID === node.config.else_case_id) {
      caseID.setCustomValidity(t("ifElse.uniqueBranchId"));
      return;
    }
    caseID.setCustomValidity("");
    replaceHandle(editor, conditionCase.id, nextID);
    conditionCase.id = nextID;
    editor.onDirty();
    editor.onRender();
  });
  const removeCase = document.createElement("button");
  removeCase.className = "icon-button compact";
  removeCase.type = "button";
  removeCase.textContent = "×";
  removeCase.title = t("ifElse.removeCase");
  removeCase.disabled = node.config.cases.length <= 1;
  removeCase.addEventListener("click", () => {
    node.config.cases.splice(caseIndex, 1);
    replaceHandle(editor, conditionCase.id, "");
    editor.onDirty();
    editor.onRender();
  });
  header.append(title, caseID, removeCase);

  const conditions = document.createElement("div");
  conditions.className = "if-else-condition-list";
  for (const [conditionIndex, condition] of (conditionCase.conditions ?? []).entries()) {
    conditions.append(renderCondition(editor, conditionCase, condition, conditionIndex));
  }
  const addCondition = document.createElement("button");
  addCondition.className = "button ghost compact-button if-else-add-condition";
  addCondition.type = "button";
  addCondition.textContent = t("ifElse.addCondition");
  addCondition.addEventListener("click", () => {
    conditionCase.conditions ??= [];
    conditionCase.conditions.push(newCondition(editor));
    editor.onDirty();
    editor.onInspectorRender();
  });
  card.append(header);
  if ((conditionCase.conditions ?? []).length > 1) card.append(renderLogicToggle(editor, conditionCase));
  card.append(conditions, addCondition);
  return card;
}

function renderLogicToggle(editor, conditionCase) {
  const { t } = editor;
  const group = document.createElement("div");
  group.className = "if-else-logic-toggle";
  group.setAttribute("role", "group");
  group.setAttribute("aria-label", t("ifElse.matchMode"));
  const current = conditionCase.logical_operator ?? "and";
  for (const value of ["and", "or"]) {
    const option = document.createElement("button");
    option.type = "button";
    option.className = `if-else-logic-option${current === value ? " active" : ""}`;
    option.textContent = t(`ifElse.logicShort.${value}`);
    option.setAttribute("aria-pressed", String(current === value));
    option.title = t(`ifElse.logical.${value}`);
    option.addEventListener("click", () => {
      if (current === value) return;
      conditionCase.logical_operator = value;
      editor.onDirty();
      editor.onInspectorRender();
    });
    group.append(option);
  }
  return group;
}

function renderCondition(editor, conditionCase, condition, conditionIndex) {
  const { node, t } = editor;
  condition.operator = canonicalizeConditionOperator(condition.operator);
  const row = document.createElement("div");
  row.className = "if-else-condition-row";
  const selectorType = variableType(editor, condition.selector);
  const selector = editor.createSelectorInput(node, condition.selector, (value) => {
    if (formatSelector(value) === formatSelector(condition.selector)) return;
    condition.selector = value;
    const nextType = variableType(editor, value);
    const available = operatorsForVariableType(nextType);
    if (!available.some((item) => item.value === condition.operator)) {
      condition.operator = defaultOperatorForVariableType(nextType);
    }
    if (conditionOperatorNeedsValue(condition.operator) &&
        !Object.prototype.hasOwnProperty.call(condition, "value") && !condition.value_selector?.length) {
      condition.value = defaultLiteralForVariableType(nextType, condition.operator);
    }
    editor.onDirty();
    editor.onInspectorRender();
  });
  selector.classList.add("if-else-variable-selector");

  const operator = document.createElement("select");
  operator.className = "if-else-operator";
  let operators = operatorsForVariableType(selectorType);
  if (!operators.some((item) => item.value === condition.operator)) {
    const legacy = operatorsForVariableType("any").find((item) => item.value === condition.operator);
    if (legacy) operators = [legacy, ...operators];
  }
  for (const item of operators) {
    const option = document.createElement("option");
    option.value = item.value;
    option.textContent = t(`ifElse.operator.${item.key}`);
    operator.append(option);
  }
  operator.value = condition.operator;
  operator.addEventListener("change", () => {
    condition.operator = operator.value;
    if (!conditionOperatorNeedsValue(condition.operator)) {
      delete condition.value;
      delete condition.value_selector;
    } else if (!condition.value_selector?.length && !Object.prototype.hasOwnProperty.call(condition, "value")) {
      condition.value = defaultLiteralForVariableType(selectorType, condition.operator);
    }
    editor.onDirty();
    editor.onInspectorRender();
  });

  const valueControl = renderConditionValue(editor, condition, selectorType);
  const remove = document.createElement("button");
  remove.className = "icon-button compact if-else-remove-condition";
  remove.type = "button";
  remove.textContent = "×";
  remove.title = t("ifElse.removeCondition");
  remove.disabled = conditionCase.conditions.length <= 1;
  remove.addEventListener("click", () => {
    conditionCase.conditions.splice(conditionIndex, 1);
    editor.onDirty();
    editor.onInspectorRender();
  });
  row.append(selector, operator);
  if (valueControl) row.append(valueControl);
  row.append(remove);
  return row;
}

function renderConditionValue(editor, condition, selectorType) {
  const { node, t } = editor;
  if (!conditionOperatorNeedsValue(condition.operator)) return null;
  const wrapper = document.createElement("div");
  wrapper.className = "if-else-value-control";
  const isVariable = Boolean(condition.value_selector?.length);
  const modeToggle = document.createElement("button");
  modeToggle.className = "icon-button compact if-else-value-mode-toggle";
  modeToggle.type = "button";
  modeToggle.textContent = isVariable ? "{x}" : "ab";
  modeToggle.title = t(`ifElse.valueMode.${isVariable ? "variable" : "literal"}`);
  modeToggle.setAttribute("aria-label", modeToggle.title);
  modeToggle.addEventListener("click", () => {
    if (isVariable) {
      delete condition.value_selector;
      condition.value = defaultLiteralForVariableType(selectorType, condition.operator);
    } else {
      delete condition.value;
      condition.value_selector = firstSelector(editor);
    }
    editor.onDirty();
    editor.onInspectorRender();
  });
  wrapper.append(modeToggle);
  if (isVariable) {
    wrapper.append(editor.createSelectorInput(node, condition.value_selector, (value) => {
      condition.value_selector = value;
      editor.onDirty();
    }));
    return wrapper;
  }

  const literalType = comparisonValueType(selectorType, condition.operator);
  if (literalType === "null") {
    const nullValue = document.createElement("span");
    nullValue.className = "if-else-null-value";
    nullValue.textContent = "null";
    wrapper.append(nullValue);
    return wrapper;
  }
  const literal = literalType === "boolean" ? document.createElement("select") : document.createElement("input");
  literal.className = "if-else-literal";
  if (literalType === "boolean") {
    for (const value of ["true", "false"]) {
      const option = document.createElement("option");
      option.value = value;
      option.textContent = value;
      literal.append(option);
    }
  } else if (literalType === "number") {
    literal.type = "number";
    literal.step = "any";
  }
  literal.value = formatConditionLiteral(condition.value, literalType, condition.operator);
  literal.placeholder = t("ifElse.compareValue");
  const commitLiteral = () => {
    const parsed = parseConditionLiteral(literal.value, literalType, condition.operator);
    literal.setCustomValidity(parsed.valid ? "" : t("ifElse.invalidValue"));
    if (!parsed.valid) return;
    condition.value = parsed.value;
    delete condition.value_selector;
    editor.onDirty();
  };
  literal.addEventListener("change", commitLiteral);
  literal.addEventListener("blur", commitLiteral);
  wrapper.append(literal);
  return wrapper;
}

function renderElseField(editor) {
  const { node, t } = editor;
  const field = document.createElement("div");
  field.className = "field";
  field.innerHTML = `<label>${t("ifElse.elseHandle")}</label>`;
  const input = document.createElement("input");
  input.value = node.config.else_case_id;
  input.addEventListener("change", () => {
    const nextID = input.value.trim();
    if (!nextID || node.config.cases.some((item) => item.id === nextID)) {
      input.setCustomValidity(t("ifElse.uniqueBranchId"));
      return;
    }
    input.setCustomValidity("");
    replaceHandle(editor, node.config.else_case_id, nextID);
    node.config.else_case_id = nextID;
    editor.onDirty();
    editor.onRender();
  });
  field.append(input);
  return field;
}

function renderRoutes(editor) {
  const { node, nodes, edges, t } = editor;
  const routes = document.createElement("div");
  routes.className = "field if-else-routes";
  const outgoing = edges.filter((edge) => edge.source === node.id);
  const unconfigured = outgoing.filter((edge) => !edge.sourceHandle).length;
  const expanded = unconfigured > 0 || userExpandedRoutes.has(node.id);

  const header = document.createElement("button");
  header.className = "if-else-routes-header";
  header.type = "button";
  header.setAttribute("aria-expanded", String(expanded));
  const headerTitle = document.createElement("span");
  headerTitle.className = "if-else-routes-title";
  headerTitle.textContent = t("ifElse.outgoingRoutes");
  const summary = document.createElement("span");
  summary.className = `if-else-routes-summary${unconfigured ? " warning" : ""}`;
  summary.textContent = outgoing.length
    ? t("ifElse.routesConfigured", { done: outgoing.length - unconfigured, total: outgoing.length })
    : "";
  const chevron = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  chevron.setAttribute("viewBox", "0 0 16 16");
  chevron.setAttribute("aria-hidden", "true");
  chevron.classList.add("if-else-routes-chevron");
  chevron.innerHTML = `<path d="m4 6 4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/>`;
  header.append(headerTitle, summary, chevron);
  header.addEventListener("click", () => {
    if (userExpandedRoutes.has(node.id)) userExpandedRoutes.delete(node.id);
    else userExpandedRoutes.add(node.id);
    editor.onInspectorRender();
  });
  routes.append(header);
  if (!expanded) return routes;

  const body = document.createElement("div");
  body.className = "if-else-routes-body";
  if (outgoing.length === 0) body.append(createHint(t("ifElse.noOutgoingRoutes"), "warning"));
  if (unconfigured) body.append(createHint(t("ifElse.routeHint"), "warning"));
  const handles = [...(node.config.cases ?? []).map((item) => item.id), node.config.else_case_id].filter(Boolean);
  for (const edge of outgoing) {
    const row = document.createElement("div");
    row.className = "route-row";
    const target = nodes.find((candidate) => candidate.id === edge.target);
    const targetLabel = document.createElement("span");
    targetLabel.textContent = `→ ${target?.name ?? edge.target}`;
    const select = document.createElement("select");
    const empty = document.createElement("option");
    empty.value = "";
    empty.textContent = t("ifElse.selectHandle");
    select.append(empty);
    for (const handle of handles) {
      const option = document.createElement("option");
      option.value = handle;
      option.textContent = handle;
      select.append(option);
    }
    select.value = edge.sourceHandle ?? "";
    select.addEventListener("change", () => {
      edge.sourceHandle = select.value;
      editor.onDirty();
      editor.onEdgesChanged();
    });
    row.append(targetLabel, select);
    body.append(row);
  }
  routes.append(body);
  return routes;
}

function newCondition(editor) {
  const selector = firstSelector(editor);
  return { selector, operator: defaultOperatorForVariableType(variableType(editor, selector)) };
}

function firstSelector(editor) {
  return structuredClone(variableSuggestions(editor.nodes, editor.node.id, editor.edges)[0]?.selector ?? ["sys", "input"]);
}

function variableType(editor, selector) {
  const formatted = formatSelector(selector);
  const suggestion = variableSuggestions(editor.nodes, editor.node.id, editor.edges)
    .find((item) => formatSelector(item.selector) === formatted);
  return normalizeVariableType(suggestion?.type ?? "any");
}

function replaceHandle(editor, previous, next) {
  for (const edge of editor.edges) {
    if (edge.source === editor.node.id && edge.sourceHandle === previous) edge.sourceHandle = next;
  }
}

function createHint(text, variant = "") {
  const element = document.createElement("div");
  element.className = `field-hint ${variant}`.trim();
  element.textContent = text;
  return element;
}
