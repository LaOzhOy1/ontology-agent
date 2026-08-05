const OPERATOR_DEFINITIONS = [
  { value: "is", key: "is", types: ["any", "string", "number", "boolean", "list", "map", "null"] },
  { value: "is not", key: "isNot", types: ["any", "string", "number", "boolean", "list", "map", "null"] },
  { value: "contains", key: "contains", types: ["any", "string", "list", "map"] },
  { value: "not contains", key: "notContains", types: ["any", "string", "list", "map"] },
  { value: "all of", key: "allOf", types: ["any", "list"] },
  { value: "start with", key: "startsWith", types: ["any", "string"] },
  { value: "end with", key: "endsWith", types: ["any", "string"] },
  { value: ">", key: "greaterThan", types: ["any", "number"] },
  { value: ">=", key: "greaterOrEqual", types: ["any", "number"] },
  { value: "<", key: "lessThan", types: ["any", "number"] },
  { value: "<=", key: "lessOrEqual", types: ["any", "number"] },
  { value: "empty", key: "empty", types: ["any", "string", "list", "map", "null"], unary: true },
  { value: "not empty", key: "notEmpty", types: ["any", "string", "list", "map", "null"], unary: true },
  { value: "exists", key: "exists", types: ["any", "string", "number", "boolean", "list", "map", "null"], unary: true },
  { value: "not exists", key: "notExists", types: ["any", "string", "number", "boolean", "list", "map", "null"], unary: true },
];

const SUPPORTED_OPERATORS = new Set(OPERATOR_DEFINITIONS.map((item) => item.value));
const UNARY_OPERATORS = new Set(OPERATOR_DEFINITIONS.filter((item) => item.unary).map((item) => item.value));

export function normalizeVariableType(type) {
  const normalized = String(type ?? "any").toLowerCase();
  if (["integer", "float"].includes(normalized)) return "number";
  if (normalized === "array") return "list";
  if (normalized === "object") return "map";
  return ["any", "string", "number", "boolean", "list", "map", "null"].includes(normalized)
    ? normalized
    : "any";
}

export function operatorsForVariableType(type) {
  const normalized = normalizeVariableType(type);
  return OPERATOR_DEFINITIONS.filter((item) => item.types.includes(normalized));
}

export function isSupportedConditionOperator(operator) {
  return SUPPORTED_OPERATORS.has(String(operator ?? "").trim().toLowerCase());
}

export function conditionOperatorNeedsValue(operator) {
  return !UNARY_OPERATORS.has(String(operator ?? "").trim().toLowerCase());
}

export function defaultOperatorForVariableType(type) {
  const normalized = normalizeVariableType(type);
  return ["string", "list", "map", "null", "any"].includes(normalized) ? "not empty" : "is";
}

export function defaultLiteralForVariableType(type, operator = "is") {
  const normalized = operator === "all of" ? "list" : normalizeVariableType(type);
  if (normalized === "number") return 0;
  if (normalized === "boolean") return true;
  if (normalized === "list") return [];
  if (normalized === "map") return {};
  if (normalized === "null") return null;
  return "";
}

export function formatConditionLiteral(value, type, operator = "is") {
  const normalized = operator === "all of" ? "list" : normalizeVariableType(type);
  if (["list", "map"].includes(normalized)) return JSON.stringify(value ?? defaultLiteralForVariableType(normalized));
  if (normalized === "boolean") return String(Boolean(value));
  if (value === null || value === undefined) return "";
  return String(value);
}

export function parseConditionLiteral(rawValue, type, operator = "is") {
  const normalized = operator === "all of" ? "list" : normalizeVariableType(type);
  if (normalized === "number") {
    const value = Number(rawValue);
    return { valid: String(rawValue).trim() !== "" && Number.isFinite(value), value };
  }
  if (normalized === "boolean") return { valid: true, value: String(rawValue) === "true" };
  if (normalized === "null") return { valid: true, value: null };
  if (["list", "map"].includes(normalized)) {
    try {
      const value = JSON.parse(String(rawValue));
      const valid = normalized === "list"
        ? Array.isArray(value)
        : Boolean(value) && typeof value === "object" && !Array.isArray(value);
      return { valid, value };
    } catch {
      return { valid: false, value: rawValue };
    }
  }
  return { valid: true, value: String(rawValue ?? "") };
}

export function nextConditionCaseID(cases = []) {
  const used = new Set(cases.map((item) => String(item?.id ?? "")));
  let index = 1;
  while (used.has(`case_${index}`)) index += 1;
  return `case_${index}`;
}
