import { currentLocale, t } from "./i18n.js";

let catalog = null;

export function setUICatalog(nextCatalog) {
  catalog = nextCatalog && typeof nextCatalog === "object" ? nextCatalog : null;
}

export function listCatalogLocales() {
  return Array.isArray(catalog?.locales) ? catalog.locales : [];
}

export function listSkills() {
  return localizeItems(catalog?.skills).map((skill) => ({ ...skill, tools: localizeItems((catalog?.skills ?? []).find((item) => item.id === skill.id)?.tools) }));
}

export function listMCPServers() {
  return (Array.isArray(catalog?.mcp_servers) ? catalog.mcp_servers : []).map((server) => ({
    id: server.id,
    label: localized(server.name),
    detail: localized(server.description),
    tools: localizeItems(server.tools),
  }));
}

export function applicationType(typeID) {
  const item = catalogItem(catalog?.application_types, typeID);
  return item
    ? localizeItem(item)
    : { id: typeID, label: typeID === "chatflow" ? "Chatflow" : typeID, detail: t("inspector.catalogUnavailable") };
}

export function nodeDefinition(typeID) {
  const item = catalogItem(catalog?.node_types, typeID);
  if (item) return localizeItem(item);
  return {
    id: typeID,
    label: t(`nodes.${typeID}.name`),
    defaultName: t(`nodes.${typeID}.name`),
    shortDescription: t(`nodes.${typeID}.short`),
    detail: t("inspector.catalogUnavailable"),
  };
}

export function hasUICatalog() {
  return catalog !== null;
}

function localizeItems(items) {
  return (Array.isArray(items) ? items : []).map(localizeItem);
}

function localizeItem(item) {
  return {
    id: item.id,
    label: localized(item.name),
    defaultName: localized(item.default_name) || localized(item.name),
    shortDescription: localized(item.short_description),
    detail: localized(item.description),
    parameters: localizeParameters(item.parameters),
  };
}

function localizeParameters(parameters) {
  return (Array.isArray(parameters) ? parameters : []).map((parameter) => ({
    name: String(parameter?.name ?? ""),
    type: String(parameter?.type ?? "string"),
    required: Boolean(parameter?.required),
    detail: localized(parameter?.description),
  })).filter((parameter) => parameter.name);
}

function localized(value) {
  if (!value || typeof value !== "object") return "";
  return value[currentLocale()] ?? value[catalog?.default_locale] ?? Object.values(value).find(Boolean) ?? "";
}

function catalogItem(items, itemID) {
  return (Array.isArray(items) ? items : []).find((item) => item.id === itemID) ?? null;
}
