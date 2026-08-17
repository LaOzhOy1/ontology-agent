let providers = [];
let providersByID = new Map();

export function setModelProviders(nextProviders) {
  providers = (Array.isArray(nextProviders) ? nextProviders : []).map(normalizeProvider);
  providersByID = new Map(providers.map((provider) => [provider.id, provider]));
}

export function listModelProviders() {
  return providers;
}

export function getModelProvider(providerID) {
  return providersByID.get(providerID) ?? null;
}

export function defaultProviderID() {
  return providers.find((provider) => provider.configured)?.id ?? providers[0]?.id ?? "";
}

export function defaultModelID(providerID) {
  const provider = getModelProvider(providerID);
  if (!provider) return "";
  return provider.default_model || provider.models[0]?.id || "";
}

export function modelIDs(providerID) {
  return (getModelProvider(providerID)?.models ?? []).map((model) => model.id);
}

// modelSelectionNeedsReconciliation identifies persisted selections that the
// current backend catalog will replace. Callers use this before normalization
// so a migrated in-memory selection is not mistaken for an already-synced one.
export function modelSelectionNeedsReconciliation(config) {
  if (!providers.length) return false;
  const provider = getModelProvider(config?.provider);
  if (!provider) return true;
  return !provider.models.some((model) => model.id === config?.model_id);
}

// SYSTEM_PROMPT_FIELD is rendered independently of the provider catalog so the
// prompt editor stays available even when model discovery fails and
// providerFields returns an empty list.
export const SYSTEM_PROMPT_FIELD = {
  key: "system_prompt",
  labelKey: "model.systemPrompt",
  type: "textarea",
  placeholderKey: "model.systemPromptPlaceholder",
};

export function providerFields(providerID, modelID) {
  const provider = getModelProvider(providerID);
  if (!provider) return [];
  const selectedModel = provider.models.find((model) => model.id === modelID) ?? provider.models[0] ?? null;
  const fields = [
    {
      key: "model_id",
      labelKey: "model.model",
      type: "select",
      options: provider.models.map((model) => model.id),
    },
  ];
  const temperature = selectedModel?.parameters?.temperature;
  if (temperature?.supported) {
    fields.push({
      key: "temperature",
      labelKey: "model.temperature",
      type: temperature.type || "number",
      min: numberOr(temperature.min, 0),
      max: numberOr(temperature.max, 2),
      step: numberOr(temperature.step, 0.1),
      default: numberOr(temperature.default, 0.3),
    });
  }
  for (const [parameterKey, rule] of Object.entries(selectedModel?.parameters ?? {})) {
    if (parameterKey === "temperature" || !rule?.supported) continue;
    fields.push({
      key: `parameters.${parameterKey}`,
      parameterKey,
      label: parameterKey,
      type: rule.type || "number",
      min: numberOr(rule.min, 0), max: numberOr(rule.max, 8192),
      step: numberOr(rule.step, 1), default: numberOr(rule.default, 0),
    });
  }
  return fields;
}

export function reconcileAgentModelConfig(config) {
  if (!config || typeof config !== "object") return config;
  // Provider metadata loads asynchronously after a browser draft is restored.
  // Preserve the stored selection until the backend catalog is available;
  // treating an empty catalog as an invalid selection would erase provider and
  // model IDs before the first request completes.
  if (!providers.length) {
    if (typeof config.system_prompt !== "string") config.system_prompt = "";
    return config;
  }
  if (!getModelProvider(config.provider)) config.provider = defaultProviderID();
  const models = modelIDs(config.provider);
  if (!models.includes(config.model_id)) config.model_id = defaultModelID(config.provider);
  const fields = providerFields(config.provider, config.model_id);
  const temperature = fields.find((field) => field.key === "temperature");
  if (temperature && typeof config.temperature !== "number") config.temperature = temperature.default;
  if (typeof config.system_prompt !== "string") config.system_prompt = "";
  if (!config.parameters || typeof config.parameters !== "object") config.parameters = {};
  for (const field of fields) {
    if (!field.parameterKey) continue;
    if (typeof config.parameters[field.parameterKey] !== "number") config.parameters[field.parameterKey] = field.default ?? field.min ?? 0;
  }
  return config;
}

function normalizeProvider(provider) {
  return {
    ...provider,
    models: (Array.isArray(provider.models) ? provider.models : []).map((model) =>
      typeof model === "string" ? { id: model, label: model, parameters: {} } : { parameters: {}, ...model },
    ),
  };
}

function numberOr(value, fallback) {
  return typeof value === "number" && Number.isFinite(value) ? value : fallback;
}
