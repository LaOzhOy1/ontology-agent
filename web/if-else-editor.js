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

  const logic = document.createElement("div");
  logic.className = "if-else-case-logic";
  const logicLabel = document.createElement("span");
  logicLabel.textContent = t("ifElse.matchMode");
  const logicSelect = document.createElement("select");
  for (const value of ["and", "or"]) {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = t(`ifElse.logical.${value}`);
    logicSelect.append(option);
  }
  logicSelect.value = conditionCase.logical_operator ?? "and";
  logicSelect.addEventListener("change", () => {
    conditionCase.logical_operator = logicSelect.value;
    editor.onDirty();
  });
  logic.append(logicLabel, logicSelect);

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
  card.append(header, logic, conditions, addCondition);
  return card;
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
  const mode = document.createElement("select");
  mode.className = "if-else-value-mode";
  for (const value of ["literal", "variable"]) {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = t(`ifElse.valueMode.${value}`);
    mode.append(option);
  }
  mode.value = condition.value_selector?.length ? "variable" : "literal";
  mode.addEventListener("change", () => {
    if (mode.value === "variable") {
      delete condition.value;
      condition.value_selector = firstSelector(editor);
    } else {
      delete condition.value_selector;
      condition.value = defaultLiteralForVariableType(selectorType, condition.operator);
    }
    editor.onDirty();
    editor.onInspectorRender();
  });
  wrapper.append(mode);
  if (mode.value === "variable") {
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
  field.append(input, createHint(t("ifElse.routeHint"), "warning"));
  return field;
}

function renderRoutes(editor) {
  const { node, nodes, edges, t } = editor;
  const routes = document.createElement("div");
  routes.className = "field";
  routes.innerHTML = `<label>${t("ifElse.outgoingRoutes")}</label>`;
  const outgoing = edges.filter((edge) => edge.source === node.id);
  if (outgoing.length === 0) routes.append(createHint(t("ifElse.noOutgoingRoutes"), "warning"));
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
    routes.append(row);
  }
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
