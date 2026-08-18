package query

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	ontologymodel "ontofly/internal/ontology/model"
	rulemodel "ontofly/internal/rule/model"
)

var (
	mutationPattern    = regexp.MustCompile(`(?i)\b(INSERT|DELETE|LOAD|CLEAR|DROP|CREATE|MOVE|COPY|ADD)\b`)
	selectPattern      = regexp.MustCompile(`(?i)\bSELECT\b`)
	aggregatePattern   = regexp.MustCompile(`(?i)\b(COUNT|SUM|AVG|MIN|MAX|GROUP\s+BY)\b`)
	distinctPattern    = regexp.MustCompile(`(?i)\bSELECT\s+(DISTINCT|REDUCED)\b`)
	placeholderPattern = regexp.MustCompile(`(?i)["']\s*(某企业|某公司|该企业(的)?(全称|名称)?|企业全称|公司全称|xxx?公司)\s*["']`)
	selectWordPattern  = regexp.MustCompile(`(?i)\bSELECT\b`)
	quotedTextPattern  = regexp.MustCompile(`["'][^"']{2,}["']`)
)

// ValidateQueryForCapability runs the full read-only SPARQL guard: syntactic
// safety checks, the compiled-capability allowlist, and the business-rule
// blacklist. It returns the possibly rewritten query (DISTINCT enforced for
// non-aggregate projections). A nil catalog is rejected because unverified
// execution is never allowed on the capability path.
func ValidateQueryForCapability(raw, capabilityID string, catalog *ontologymodel.CapabilityCatalog) (string, error) {
	query, err := checkReadOnlySafety(raw)
	if err != nil {
		return "", err
	}
	if catalog == nil {
		return "", fmt.Errorf("compiled capability catalog is required; ontology artifacts must go through the ingest+compilation pipeline")
	}
	if err := ValidateCompiledCapabilityQuery(query, capabilityID, catalog); err != nil {
		return "", err
	}
	return enforceDistinct(query), nil
}

// SanitizeReadOnly applies only the syntactic read-only safety checks (no
// capability allowlist) and returns the DISTINCT-normalized query. It is the
// defense-in-depth floor for execution paths that do not bind a capability.
func SanitizeReadOnly(raw string) (string, error) {
	query, err := checkReadOnlySafety(raw)
	if err != nil {
		return "", err
	}
	return enforceDistinct(query), nil
}

// checkReadOnlySafety rejects anything but a filtered read-only SELECT query.
func checkReadOnlySafety(raw string) (string, error) {
	query := strings.TrimSpace(raw)
	if query == "" {
		return "", fmt.Errorf("sparql is required")
	}
	if !selectPattern.MatchString(query) || mutationPattern.MatchString(query) {
		return "", fmt.Errorf("only read-only SELECT SPARQL is allowed")
	}
	if strings.Count(query, "{") != strings.Count(query, "}") {
		return "", fmt.Errorf("SPARQL braces are unbalanced")
	}
	if placeholderPattern.MatchString(query) {
		return "", fmt.Errorf("SPARQL contains an unresolved enterprise placeholder")
	}
	upper := strings.ToUpper(query)
	hasTargetConstraint := strings.Contains(upper, "FILTER") || strings.Contains(upper, "VALUES") || quotedTextPattern.MatchString(query)
	if !aggregatePattern.MatchString(query) && !hasTargetConstraint {
		return "", fmt.Errorf("unfiltered ontology queries are forbidden; resolve and constrain the target first")
	}
	return query, nil
}

// enforceDistinct rewrites a plain SELECT into SELECT DISTINCT unless the
// query already aggregates or deduplicates. Result cardinality is governed by
// the query-plan/estimate stage; the guard never silently rewrites a
// user-approved plan's LIMIT.
func enforceDistinct(query string) string {
	if !aggregatePattern.MatchString(query) && !distinctPattern.MatchString(query) {
		query = selectWordPattern.ReplaceAllString(query, "SELECT DISTINCT")
	}
	return query
}

// ValidateCompiledCapabilityQuery validates query against the allowlist
// derived from the selected capability of catalog: the capability's own
// projections, its verified query paths, and the projections of the path
// target capabilities are the only permitted classes and predicates. The
// AppliedRules blacklist is enforced first so a query fails closed even when
// the rule engine failed to remove a hidden entry from the catalog.
func ValidateCompiledCapabilityQuery(query, capabilityID string, catalog *ontologymodel.CapabilityCatalog) error {
	if strings.TrimSpace(capabilityID) == "" {
		return fmt.Errorf("capability_id is required when compiled query capabilities are bound")
	}
	var selected *ontologymodel.QueryCapability
	capabilitiesByMapAndClass := map[string][]ontologymodel.QueryCapability{}
	for index := range catalog.Capabilities {
		capability := &catalog.Capabilities[index]
		capabilitiesByMapAndClass[capability.TriplesMapID+"\x00"+capability.SubjectClassURI] = append(
			capabilitiesByMapAndClass[capability.TriplesMapID+"\x00"+capability.SubjectClassURI], *capability,
		)
		if capability.ID == capabilityID {
			selected = capability
		}
	}
	if selected == nil {
		return fmt.Errorf("capability_id %q is not present in the bound capability catalog", capabilityID)
	}
	if !selected.Verification.MappingValid || !selected.Verification.DomainRangeValid {
		return fmt.Errorf("capability_id %q is not structurally verified: %s", capabilityID, strings.Join(selected.Verification.Issues, "; "))
	}

	used := QueryIRISet(query)
	if !used[selected.SubjectClassURI] {
		return fmt.Errorf("SPARQL does not constrain the selected capability subject class %q", selected.SubjectClassURI)
	}
	if used["http://www.w3.org/2000/01/rdf-schema#label"] {
		return fmt.Errorf("rdfs:label is ontology metadata and is not an allowed instance projection for capability %q", capabilityID)
	}

	usedIRIs := make([]string, 0, len(used))
	for iri := range used {
		usedIRIs = append(usedIRIs, iri)
	}
	sort.Strings(usedIRIs)

	// Check B (spec 7.4): blacklist re-check. Any IRI recorded by a hide-type
	// business rule in catalog.AppliedRules is rejected outright, so a query
	// fails closed even when the rule engine failed to remove the entry from
	// the catalog projections/paths.
	hiddenURIs := HiddenRuleIRIs(catalog)
	for _, iri := range usedIRIs {
		if hiddenURIs[iri] {
			return fmt.Errorf("IRI %q is restricted by business rule", iri)
		}
	}

	termByURI := map[string]ontologymodel.SemanticTerm{}
	customBases := map[string]bool{}
	for _, term := range catalog.Terms {
		termByURI[term.URI] = term
		if base := iriBase(term.URI); base != "" {
			customBases[base] = true
		}
	}
	allowedClasses := map[string]bool{selected.SubjectClassURI: true}
	allowedSourcePredicates := map[string]bool{}
	for _, projection := range selected.Projections {
		allowedSourcePredicates[projection.PredicateURI] = true
	}
	pathAllowances := []capabilityPathAllowance{}
	pathByID := map[string]ontologymodel.QueryPath{}
	for _, path := range catalog.QueryPaths {
		pathByID[path.ID] = path
	}
	for _, pathID := range selected.QueryPathIDs {
		path, ok := pathByID[pathID]
		if !ok || !path.Verified {
			continue
		}
		allowedClasses[path.ToClassURI] = true
		targetPredicates := map[string]bool{}
		for _, target := range capabilitiesByMapAndClass[path.ParentTriplesMap+"\x00"+path.ToClassURI] {
			if !target.Verification.MappingValid || !target.Verification.DomainRangeValid {
				continue
			}
			for _, projection := range target.Projections {
				targetPredicates[projection.PredicateURI] = true
			}
		}
		pathAllowances = append(pathAllowances, capabilityPathAllowance{path: path, targetPredicates: targetPredicates})
	}

	for _, iri := range usedIRIs {
		term, known := termByURI[iri]
		if !known {
			if isCatalogCustomIRI(iri, customBases) {
				return fmt.Errorf("SPARQL uses IRI %q that is not present in the compiled capability catalog", iri)
			}
			continue
		}
		if term.Kind == "class" {
			if !allowedClasses[iri] {
				return fmt.Errorf("class %q is outside capability %q and its verified paths", iri, capabilityID)
			}
			if iri != selected.SubjectClassURI && !hasUsedPathToClass(used, pathAllowances, iri) {
				return fmt.Errorf("class %q requires a verified query path from capability %q", iri, capabilityID)
			}
			continue
		}
		if allowedSourcePredicates[iri] {
			continue
		}
		if pathUsesPredicate(pathAllowances, iri) {
			continue
		}
		if allowance := targetPathForPredicate(pathAllowances, iri); allowance != nil {
			if used[allowance.path.PredicateURI] {
				continue
			}
			return fmt.Errorf("predicate %q requires verified query path %q from capability %q", iri, allowance.path.ID, capabilityID)
		}
		return fmt.Errorf("predicate %q is not an allowed projection or verified path for capability %q", iri, capabilityID)
	}

	// Check A (spec 7.4): predicate allowlist. Every predicate used in a
	// triple pattern must be granted by the selected capability — its own
	// projections, the predicates of its verified query paths, or the
	// projections of the path target capabilities. This rejects predicates the
	// catalog does not know at all (e.g. guessed URIs from other namespaces),
	// which the per-term loop above intentionally skips.
	allowedPredicates := map[string]bool{}
	for predicate := range allowedSourcePredicates {
		allowedPredicates[predicate] = true
	}
	for _, allowance := range pathAllowances {
		allowedPredicates[allowance.path.PredicateURI] = true
		for predicate := range allowance.targetPredicates {
			allowedPredicates[predicate] = true
		}
	}
	queryPredicates := ExtractPredicateURIs(query)
	sortedPredicates := make([]string, 0, len(queryPredicates))
	for predicate := range queryPredicates {
		sortedPredicates = append(sortedPredicates, predicate)
	}
	sort.Strings(sortedPredicates)
	for _, predicate := range sortedPredicates {
		if !allowedPredicates[predicate] {
			return fmt.Errorf("predicate %q is not permitted by capability %s", predicate, capabilityID)
		}
	}
	return nil
}

// HiddenRuleIRIs returns the set of URIs blacklisted by hide-type business
// rules recorded in catalog.AppliedRules. It backs the defense-in-depth
// blacklist check shared by capability validation and bare execution.
func HiddenRuleIRIs(catalog *ontologymodel.CapabilityCatalog) map[string]bool {
	hidden := map[string]bool{}
	if catalog == nil {
		return hidden
	}
	for _, entry := range catalog.AppliedRules {
		switch entry.Type {
		case string(rulemodel.RuleTypeHideProjection), string(rulemodel.RuleTypeHidePath), string(rulemodel.RuleTypeHideCapability):
			for _, uri := range entry.Affected {
				hidden[uri] = true
			}
		}
	}
	return hidden
}

// EnforceHiddenRuleBlacklist rejects query when it references any URI hidden
// by a hide-type business rule recorded in catalog.AppliedRules.
func EnforceHiddenRuleBlacklist(query string, catalog *ontologymodel.CapabilityCatalog) error {
	hidden := HiddenRuleIRIs(catalog)
	if len(hidden) == 0 {
		return nil
	}
	usedIRIs := make([]string, 0, len(hidden))
	for iri := range QueryIRISet(query) {
		usedIRIs = append(usedIRIs, iri)
	}
	sort.Strings(usedIRIs)
	for _, iri := range usedIRIs {
		if hidden[iri] {
			return fmt.Errorf("IRI %q is restricted by business rule", iri)
		}
	}
	return nil
}

// capabilityPathAllowance pairs a verified query path with the projection
// predicates available on its target class.
type capabilityPathAllowance struct {
	path             ontologymodel.QueryPath
	targetPredicates map[string]bool
}

// rdfTypeURI is the expanded form of the SPARQL "a" shorthand; rdf:type is a
// built-in structural predicate and never part of the capability allowlist.
const rdfTypeURI = "http://www.w3.org/1999/02/22-rdf-syntax-ns#type"

var (
	// predicateAfterSubjectPattern captures the predicate token of a triple
	// pattern written as "subject predicate object".
	predicateAfterSubjectPattern = regexp.MustCompile(`(?:\?\w+|<[^>]+>|[A-Za-z][\w-]*:[A-Za-z_][\w.-]*)\s+(a|<[^>]+>|[A-Za-z][\w-]*:[A-Za-z_][\w.-]*)`)
	// predicateAfterSemicolonPattern captures predicates of "; predicate
	// object" continuations in compact triple lists.
	predicateAfterSemicolonPattern = regexp.MustCompile(`;\s*(a|<[^>]+>|[A-Za-z][\w-]*:[A-Za-z_][\w.-]*)`)
)

// ExtractPredicateURIs returns the resolved URIs of the predicates used in
// the query's triple patterns. The rdf:type shorthand ("a") and the expanded
// rdf:type URI are excluded because they constrain classes, not projections.
func ExtractPredicateURIs(query string) map[string]bool {
	prefixes := ParsePrefixes(query)
	result := map[string]bool{}
	for _, pattern := range []*regexp.Regexp{predicateAfterSubjectPattern, predicateAfterSemicolonPattern} {
		for _, match := range pattern.FindAllStringSubmatch(query, -1) {
			if match[1] == "a" {
				continue
			}
			if iri := ResolveToken(match[1], prefixes); iri != "" && iri != rdfTypeURI {
				result[iri] = true
			}
		}
	}
	return result
}

// QueryIRISet returns every resolvable IRI referenced by the query, including
// class positions, so callers can check subject-class constraints.
func QueryIRISet(query string) map[string]bool {
	prefixes := ParsePrefixes(query)
	result := map[string]bool{}
	for _, token := range tokenPattern.FindAllString(query, -1) {
		if iri := ResolveToken(token, prefixes); iri != "" {
			result[iri] = true
		}
	}
	return result
}

// iriBase returns the namespace prefix of an IRI up to and including the last
// '#' or '/' separator.
func iriBase(iri string) string {
	if index := strings.LastIndexAny(iri, "#/"); index >= 0 {
		return iri[:index+1]
	}
	return ""
}

// isCatalogCustomIRI reports whether iri lives below one of the catalog's
// known namespace bases without being a known term.
func isCatalogCustomIRI(iri string, bases map[string]bool) bool {
	for base := range bases {
		if strings.HasPrefix(iri, base) && iri != base {
			return true
		}
	}
	return false
}

// hasUsedPathToClass reports whether the query uses a verified path predicate
// leading to classURI.
func hasUsedPathToClass(used map[string]bool, allowances []capabilityPathAllowance, classURI string) bool {
	for _, allowance := range allowances {
		if allowance.path.ToClassURI == classURI && used[allowance.path.PredicateURI] {
			return true
		}
	}
	return false
}

// pathUsesPredicate reports whether predicateURI is one of the path
// predicates themselves.
func pathUsesPredicate(allowances []capabilityPathAllowance, predicateURI string) bool {
	for _, allowance := range allowances {
		if allowance.path.PredicateURI == predicateURI {
			return true
		}
	}
	return false
}

// targetPathForPredicate returns the path allowance whose target class
// exposes predicateURI, or nil when no path grants it.
func targetPathForPredicate(allowances []capabilityPathAllowance, predicateURI string) *capabilityPathAllowance {
	for index := range allowances {
		if allowances[index].targetPredicates[predicateURI] {
			return &allowances[index]
		}
	}
	return nil
}

var (
	prefixPattern = regexp.MustCompile(`(?im)^\s*(?:@prefix|PREFIX)\s+([A-Za-z][\w-]*|):\s*<([^>]+)>\s*\.?`)
	tokenPattern  = regexp.MustCompile(`<[^>]+>|(?:[A-Za-z][\w-]*|):[A-Za-z_][\w.-]*`)
)

// ParsePrefixes extracts the SPARQL/Turtle prefix declarations of content.
func ParsePrefixes(content string) map[string]string {
	result := map[string]string{}
	for _, match := range prefixPattern.FindAllStringSubmatch(content, -1) {
		prefix := strings.TrimSuffix(match[1], ":")
		result[prefix] = match[2]
	}
	return result
}

// ResolveToken expands a prefixed name or bracketed IRI token to a full IRI
// using prefixes. It returns "" for unresolvable tokens.
func ResolveToken(token string, prefixes map[string]string) string {
	token = strings.TrimSpace(strings.Trim(token, ",;."))
	if strings.HasPrefix(token, "<") && strings.HasSuffix(token, ">") {
		return strings.TrimSuffix(strings.TrimPrefix(token, "<"), ">")
	}
	prefix, local, ok := strings.Cut(token, ":")
	if !ok || local == "" {
		return ""
	}
	base, ok := prefixes[prefix]
	if !ok {
		return ""
	}
	return base + local
}
