export function buildBuilderRunInput(request, options = {}) {
  return {
    request: String(request ?? "").trim(),
    ontology_id: ontologyID(options.ontologyBinding, options.ontologyRef),
    target_agent_id: String(options.targetAgentID ?? "").trim(),
  };
}

function ontologyID(binding, legacyReference) {
  const bindingID = String(binding?.ontology_id ?? "").trim();
  if (bindingID) return bindingID;
  return String(legacyReference?.ontology_id ?? "").trim();
}
