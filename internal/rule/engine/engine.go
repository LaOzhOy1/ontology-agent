// Package engine applies business rules on top of a compiled capability
// catalog at runtime. Extension rules run first, narrowing rules run last, so
// a hide can never be overridden by an add.
package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	ontologymodel "ontofly/internal/ontology/model"
	"ontofly/internal/rule/model"
)

// ApplyRules applies the given rules to a deep copy of catalog and returns the
// enhanced catalog. The input catalog is never modified. Rules are filtered to
// status=active and matching OntologyID (empty OntologyID means global), then
// applied in two phases: extension rules first, narrowing rules last, each in
// descending Priority order. An empty rule list returns a copy of the catalog.
func ApplyRules(catalog *ontologymodel.CapabilityCatalog, rules []model.Rule) *ontologymodel.CapabilityCatalog {
	if catalog == nil {
		return nil
	}
	enhanced := deepCopyCatalog(catalog)
	active := filterRules(rules, catalog.OntologyID)
	if len(active) == 0 {
		return enhanced
	}

	affected := make(map[int][]string, len(active))

	// Phase 1: extension rules (add_projection, add_path, override_constraint,
	// allow_path).
	for index, rule := range active {
		switch rule.Type {
		case model.RuleTypeAddProjection:
			affected[index] = applyAddProjection(enhanced, rule)
		case model.RuleTypeAddPath:
			affected[index] = applyAddPath(enhanced, rule)
		case model.RuleTypeOverrideConstraint:
			affected[index] = applyOverrideConstraint(enhanced, rule)
		case model.RuleTypeAllowPath:
			affected[index] = applyAllowPath(enhanced, rule)
		}
	}

	// Phase 2: narrowing rules (hide_*, reject_path, forbid_filter,
	// inject_filter). These are the final word and cannot be undone by phase 1.
	for index, rule := range active {
		switch rule.Type {
		case model.RuleTypeHideCapability:
			affected[index] = applyHideCapability(enhanced, rule)
		case model.RuleTypeHideProjection:
			affected[index] = applyHideProjection(enhanced, rule)
		case model.RuleTypeHidePath:
			affected[index] = applyHidePath(enhanced, rule)
		case model.RuleTypeRejectPath:
			affected[index] = applyRejectPath(enhanced, rule)
		case model.RuleTypeForbidFilter:
			affected[index] = applyForbidFilter(enhanced, rule)
		case model.RuleTypeInjectFilter:
			affected[index] = applyInjectFilter(enhanced, rule)
		}
	}

	for index, rule := range active {
		entry := ontologymodel.AppliedRuleEntry{
			RuleID:   rule.ID,
			RuleName: rule.Name,
			Type:     string(rule.Type),
			Affected: affected[index],
		}
		if rule.Type == model.RuleTypeAllowPath {
			entry.Detail = allowPathEvidence(rule.Config)
		}
		if rule.Type == model.RuleTypeRejectPath {
			entry.Detail = rejectPathDetail(rule.Config)
		}
		enhanced.AppliedRules = append(enhanced.AppliedRules, entry)
	}
	return enhanced
}

// deepCopyCatalog returns an independent copy of catalog via JSON round-trip,
// keeping ApplyRules safe for concurrent reads of the shared compiled catalog.
func deepCopyCatalog(catalog *ontologymodel.CapabilityCatalog) *ontologymodel.CapabilityCatalog {
	data, err := json.Marshal(catalog)
	if err != nil {
		// CapabilityCatalog is always JSON-serializable; fall back to a shallow
		// copy defensively rather than mutating the input.
		fallback := *catalog
		return &fallback
	}
	copy := &ontologymodel.CapabilityCatalog{}
	if err := json.Unmarshal(data, copy); err != nil {
		fallback := *catalog
		return &fallback
	}
	return copy
}

// filterRules keeps active rules that target the given ontology (or are
// global) and sorts them by descending Priority, keeping a stable order for
// equal priorities.
func filterRules(rules []model.Rule, ontologyID string) []model.Rule {
	active := make([]model.Rule, 0, len(rules))
	for _, rule := range rules {
		if rule.Status != model.RuleStatusActive {
			continue
		}
		if rule.OntologyID != "" && rule.OntologyID != ontologyID {
			continue
		}
		active = append(active, rule)
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].Priority > active[j].Priority })
	return active
}

// applyHideCapability removes capabilities whose subject class URI is in
// TargetIRIs or whose ID is in TargetIDs. It returns the hidden class URIs.
func applyHideCapability(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	kept := catalog.Capabilities[:0]
	affected := []string{}
	for _, capability := range catalog.Capabilities {
		if containsString(rule.TargetIRIs, capability.SubjectClassURI) || containsString(rule.TargetIDs, capability.ID) {
			affected = appendUnique(affected, capability.SubjectClassURI)
			continue
		}
		kept = append(kept, capability)
	}
	catalog.Capabilities = kept
	return affected
}

// applyHideProjection removes projections whose predicate URI is in
// TargetIRIs from every capability. It returns the hidden predicate URIs.
func applyHideProjection(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	affected := []string{}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		kept := capability.Projections[:0]
		for _, projection := range capability.Projections {
			if containsString(rule.TargetIRIs, projection.PredicateURI) {
				affected = appendUnique(affected, projection.PredicateURI)
				continue
			}
			kept = append(kept, projection)
		}
		capability.Projections = kept
	}
	return affected
}

// applyHidePath removes query paths whose predicate URI is in TargetIRIs or
// whose ID is in TargetIDs, and drops the removed IDs from every capability's
// QueryPathIDs. It returns the hidden predicate URIs.
func applyHidePath(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	removedIDs := map[string]bool{}
	kept := catalog.QueryPaths[:0]
	affected := []string{}
	for _, path := range catalog.QueryPaths {
		if containsString(rule.TargetIRIs, path.PredicateURI) || containsString(rule.TargetIDs, path.ID) {
			removedIDs[path.ID] = true
			affected = appendUnique(affected, path.PredicateURI)
			continue
		}
		kept = append(kept, path)
	}
	catalog.QueryPaths = kept
	if len(removedIDs) == 0 {
		return affected
	}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		keptIDs := capability.QueryPathIDs[:0]
		for _, id := range capability.QueryPathIDs {
			if !removedIDs[id] {
				keptIDs = append(keptIDs, id)
			}
		}
		capability.QueryPathIDs = keptIDs
	}
	return affected
}

// applyRejectPath removes query paths whose predicate URI is in TargetIRIs or
// whose ID is in TargetIDs, and drops the removed IDs from every capability's
// QueryPathIDs. Its execution effect is identical to applyHidePath (including
// compile-time verified paths: a review rejection means "do not use"), the
// difference is semantic: hide_path hides an otherwise usable path for
// business reasons, while reject_path records that a review denied the path
// itself (e.g. a redundant path produced by the mapping, whose proper fix is
// cleaning the mapping/ontology). It returns the rejected predicate URIs,
// which feed the same fail-closed blacklist as hide-type rules. The blacklist
// is predicate-granular, so a predicate is only reported when no remaining
// path still uses it; otherwise blacklisting it would take down the legit
// paths sharing the predicate with the rejected one.
func applyRejectPath(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	removedIDs := map[string]bool{}
	rejectedPredicates := []string{}
	kept := catalog.QueryPaths[:0]
	for _, path := range catalog.QueryPaths {
		if containsString(rule.TargetIRIs, path.PredicateURI) || containsString(rule.TargetIDs, path.ID) {
			removedIDs[path.ID] = true
			rejectedPredicates = appendUnique(rejectedPredicates, path.PredicateURI)
			continue
		}
		kept = append(kept, path)
	}
	catalog.QueryPaths = kept
	if len(removedIDs) == 0 {
		return nil
	}
	remainingPredicates := map[string]bool{}
	for _, path := range catalog.QueryPaths {
		remainingPredicates[path.PredicateURI] = true
	}
	affected := []string{}
	for _, predicate := range rejectedPredicates {
		if !remainingPredicates[predicate] {
			affected = append(affected, predicate)
		}
	}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		keptIDs := capability.QueryPathIDs[:0]
		for _, id := range capability.QueryPathIDs {
			if !removedIDs[id] {
				keptIDs = append(keptIDs, id)
			}
		}
		capability.QueryPathIDs = keptIDs
	}
	return affected
}

// applyForbidFilter sets Filterable=false and FilterDisabledReason on
// projections whose predicate URI is in TargetIRIs. Config key "reason"
// carries the human-readable cause. It returns the affected predicate URIs.
func applyForbidFilter(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	reason := configString(rule.Config, "reason")
	if reason == "" {
		reason = "filter disabled by rule: " + rule.Name
	}
	affected := []string{}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		for projectionIndex := range capability.Projections {
			projection := &capability.Projections[projectionIndex]
			if containsString(rule.TargetIRIs, projection.PredicateURI) {
				projection.Filterable = false
				projection.FilterDisabledReason = reason
				affected = appendUnique(affected, projection.PredicateURI)
			}
		}
	}
	return affected
}

// applyInjectFilter appends the config "projection_uri" to the
// RequiredFilters of capabilities whose class URI is in TargetIRIs or whose
// ID is in TargetIDs. Config keys "operator" and "description" describe the
// intended filter semantics and are rendered into prompt hints at query time.
func applyInjectFilter(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	projectionURI := configString(rule.Config, "projection_uri")
	if projectionURI == "" {
		return nil
	}
	operator := configString(rule.Config, "operator")
	description := configString(rule.Config, "description")
	affected := []string{}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		if !containsString(rule.TargetIRIs, capability.SubjectClassURI) && !containsString(rule.TargetIDs, capability.ID) {
			continue
		}
		if !containsString(capability.RequiredFilters, projectionURI) {
			capability.RequiredFilters = append(capability.RequiredFilters, projectionURI)
		}
		if operator != "" {
			if capability.FilterConstraints == nil {
				capability.FilterConstraints = map[string]ontologymodel.FilterConstraint{}
			}
			capability.FilterConstraints[projectionURI] = ontologymodel.FilterConstraint{
				Operator:    operator,
				Description: description,
			}
		}
		affected = appendUnique(affected, projectionURI)
	}
	return affected
}

// applyAddProjection appends a new projection to capabilities matching the
// config "capability_class" (or TargetIRIs/TargetIDs). The generated binding
// ID is a stable hash of the rule identity and parameters, so re-applying the
// same rule is idempotent. It returns the added predicate URIs.
func applyAddProjection(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	predicateURI := configString(rule.Config, "predicate_uri")
	capabilityClass := configString(rule.Config, "capability_class")
	column := configString(rule.Config, "column")
	if predicateURI == "" || (capabilityClass == "" && len(rule.TargetIRIs) == 0 && len(rule.TargetIDs) == 0) {
		return nil
	}
	affected := []string{}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		if capability.SubjectClassURI != capabilityClass &&
			!containsString(rule.TargetIRIs, capability.SubjectClassURI) &&
			!containsString(rule.TargetIDs, capability.ID) {
			continue
		}
		if hasProjection(capability, predicateURI) {
			continue
		}
		capability.Projections = append(capability.Projections, ontologymodel.CapabilityProjection{
			Name:         localName(predicateURI),
			PredicateURI: predicateURI,
			DatatypeURI:  configString(rule.Config, "datatype"),
			BindingID:    ruleScopedID("binding", rule, capability.SubjectClassURI, predicateURI, column),
			Filterable:   configBool(rule.Config, "filterable", true),
		})
		affected = appendUnique(affected, predicateURI)
	}
	return affected
}

// applyAddPath appends a new query path built from the rule config and links
// its ID into the QueryPathIDs of capabilities whose class URI matches
// "from_class". The path ID is a stable hash of the rule identity and
// parameters, so re-applying the same rule is idempotent. It returns the new
// path ID and predicate URI.
func applyAddPath(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	fromClass := configString(rule.Config, "from_class")
	toClass := configString(rule.Config, "to_class")
	predicateURI := configString(rule.Config, "predicate_uri")
	childColumn := configString(rule.Config, "child_column")
	parentColumn := configString(rule.Config, "parent_column")
	if fromClass == "" || toClass == "" || predicateURI == "" {
		return nil
	}
	pathID := ruleScopedID("path", rule, fromClass, toClass, predicateURI, childColumn, parentColumn)
	for _, path := range catalog.QueryPaths {
		if path.ID == pathID {
			return nil
		}
	}
	catalog.QueryPaths = append(catalog.QueryPaths, ontologymodel.QueryPath{
		ID:             pathID,
		PredicateURI:   predicateURI,
		FromClassURI:   fromClass,
		ToClassURI:     toClass,
		JoinConditions: []ontologymodel.JoinCondition{{ChildColumn: childColumn, ParentColumn: parentColumn}},
		Verified:       true,
	})
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		if capability.SubjectClassURI == fromClass && !containsString(capability.QueryPathIDs, pathID) {
			capability.QueryPathIDs = append(capability.QueryPathIDs, pathID)
		}
	}
	return []string{pathID, predicateURI}
}

// applyOverrideConstraint rewrites a verification flag on the capability or
// path identified by config "target_id". Config "field" selects
// mapping_valid/domain_range_valid (capabilities) or verified (paths), and
// "value" is the new boolean. It returns the affected target ID.
func applyOverrideConstraint(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	targetID := configString(rule.Config, "target_id")
	field := configString(rule.Config, "field")
	value, ok := rule.Config["value"].(bool)
	if targetID == "" || !ok {
		return nil
	}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		if capability.ID != targetID {
			continue
		}
		switch field {
		case "mapping_valid":
			capability.Verification.MappingValid = value
		case "domain_range_valid":
			capability.Verification.DomainRangeValid = value
		default:
			return nil
		}
		return []string{targetID}
	}
	if field != "verified" {
		return nil
	}
	for index := range catalog.QueryPaths {
		if catalog.QueryPaths[index].ID == targetID {
			catalog.QueryPaths[index].Verified = value
			return []string{targetID}
		}
	}
	return nil
}

// applyAllowPath marks query paths matched by TargetIDs (path ID) or
// TargetIRIs (predicate URI) as verified: the path failed compile-time
// ontology/mapping verification but was validated by actually executing it.
// The DataStatus of capabilities linking an allowed path is stamped
// "runtime_verified". It returns the allowed path IDs. As an extension rule
// it runs in phase 1, so a hide_path rule (phase 2) always wins over
// allow_path for the same path.
func applyAllowPath(catalog *ontologymodel.CapabilityCatalog, rule model.Rule) []string {
	allowedIDs := map[string]bool{}
	affected := []string{}
	for index := range catalog.QueryPaths {
		path := &catalog.QueryPaths[index]
		if !containsString(rule.TargetIDs, path.ID) && !containsString(rule.TargetIRIs, path.PredicateURI) {
			continue
		}
		path.Verified = true
		allowedIDs[path.ID] = true
		affected = appendUnique(affected, path.ID)
	}
	if len(allowedIDs) == 0 {
		return affected
	}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		for _, id := range capability.QueryPathIDs {
			if allowedIDs[id] {
				capability.Verification.DataStatus = "runtime_verified"
				break
			}
		}
	}
	return affected
}

// allowPathEvidence renders the optional config "evidence" object (free-form
// fields like verified_at, method, sample_query, row_count) into a compact
// "key=value" summary for the audit entry and LLM guidance. The content is
// not validated; an absent or empty evidence yields an empty string.
func allowPathEvidence(config map[string]any) string {
	evidence, ok := config["evidence"].(map[string]any)
	if !ok || len(evidence) == 0 {
		return ""
	}
	keys := make([]string, 0, len(evidence))
	for key := range evidence {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", key, evidence[key]))
	}
	return strings.Join(parts, ", ")
}

// rejectPathDetail renders the review record of a reject_path rule for the
// audit entry and LLM guidance: config "reason" (flagged as 未填写原因 when
// absent), plus the optional "reviewed_at" and "suggested_fix" fields.
func rejectPathDetail(config map[string]any) string {
	reason := configString(config, "reason")
	if reason == "" {
		reason = "未填写原因"
	}
	detail := "拒绝原因：" + reason
	if reviewedAt := configString(config, "reviewed_at"); reviewedAt != "" {
		detail += "；评审时间：" + reviewedAt
	}
	if fix := configString(config, "suggested_fix"); fix != "" {
		detail += "；修复建议：" + fix
	}
	return detail
}

// ruleScopedID builds a deterministic ID from the rule identity and the given
// parameters, prefixed like "path:rule_1a2b3c4d", so generated catalog entries
// are stable across runs and idempotent on re-application.
func ruleScopedID(prefix string, rule model.Rule, parts ...string) string {
	key := rule.ID
	if key == "" {
		key = rule.Name
	}
	digest := sha256.Sum256([]byte(key + "\x00" + strings.Join(parts, "\x00")))
	return prefix + ":rule_" + hex.EncodeToString(digest[:4])
}

// configString reads a string value from a rule config map.
func configString(config map[string]any, key string) string {
	value, _ := config[key].(string)
	return value
}

// configBool reads a boolean value from a rule config map, falling back to
// the given default when the key is absent or not a bool.
func configBool(config map[string]any, key string, fallback bool) bool {
	value, ok := config[key].(bool)
	if !ok {
		return fallback
	}
	return value
}

// localName extracts the fragment after the last '#' or '/' of a URI.
func localName(uri string) string {
	if index := strings.LastIndexAny(uri, "#/"); index >= 0 && index < len(uri)-1 {
		return uri[index+1:]
	}
	return uri
}

// containsString reports whether values contains target.
func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// hasProjection reports whether the capability already exposes the predicate.
func hasProjection(capability *ontologymodel.QueryCapability, predicateURI string) bool {
	for _, projection := range capability.Projections {
		if projection.PredicateURI == predicateURI {
			return true
		}
	}
	return false
}

// appendUnique appends value when it is not already present.
func appendUnique(values []string, value string) []string {
	if containsString(values, value) {
		return values
	}
	return append(values, value)
}
