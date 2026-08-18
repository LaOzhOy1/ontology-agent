// Package query holds the shared ontology query primitives used by both the
// in-process skill handlers and the standalone ontology service tools. The
// SPARQL validation logic is security critical and must exist exactly once in
// this repository; every caller delegates to this package.
package query

import (
	"sort"
	"strings"
	"unicode"

	ontologymodel "ontofly/internal/ontology/model"
)

// CapabilitySearchResult is one scored catalog match for a natural-language
// query.
type CapabilitySearchResult struct {
	CapabilityID    string                               `json:"capability_id"`
	SubjectClassURI string                               `json:"subject_class_uri"`
	SubjectLabel    string                               `json:"subject_label,omitempty"`
	Parameters      []ontologymodel.CapabilityParameter  `json:"parameters,omitempty"`
	Projections     []ontologymodel.CapabilityProjection `json:"projections,omitempty"`
	QueryPaths      []ontologymodel.QueryPath            `json:"query_paths,omitempty"`
	Verification    ontologymodel.CapabilityVerification `json:"verification"`
	Score           int                                  `json:"-"`
}

// SearchCapabilityCatalog returns the capabilities, projections, and verified
// query paths of catalog that are relevant to query, ranked by a deterministic
// text score and capped at limit entries.
func SearchCapabilityCatalog(query string, limit int, catalog *ontologymodel.CapabilityCatalog) map[string]any {
	terms := make(map[string]ontologymodel.SemanticTerm, len(catalog.Terms))
	for _, term := range catalog.Terms {
		terms[term.URI] = term
	}
	paths := make(map[string]ontologymodel.QueryPath, len(catalog.QueryPaths))
	for _, path := range catalog.QueryPaths {
		paths[path.ID] = path
	}
	tokens := QueryTokens(query)
	queryLower := strings.ToLower(query)
	matches := []CapabilitySearchResult{}
	rejected := 0
	for _, capability := range catalog.Capabilities {
		if !capability.Verification.MappingValid || !capability.Verification.DomainRangeValid {
			rejected++
			continue
		}
		subject := terms[capability.SubjectClassURI]
		score := semanticTextScore(queryLower, tokens, strings.Join([]string{
			subject.URI, subject.Label, subject.Comment, LocalName(subject.URI),
		}, " "))
		for _, projection := range capability.Projections {
			term := terms[projection.PredicateURI]
			projectionScore := semanticTextScore(queryLower, tokens, strings.Join([]string{
				term.URI, term.Label, term.Comment, projection.Name,
			}, " "))
			if projectionScore > 0 {
				score += projectionScore + 3
			}
		}
		queryPaths := []ontologymodel.QueryPath{}
		for _, pathID := range capability.QueryPathIDs {
			path, ok := paths[pathID]
			if !ok || !path.Verified {
				continue
			}
			pathTerm := terms[path.PredicateURI]
			pathScore := semanticTextScore(queryLower, tokens, strings.Join([]string{
				path.PredicateURI, pathTerm.Label, pathTerm.Comment, terms[path.ToClassURI].Label,
			}, " "))
			if pathScore > 0 {
				score += pathScore + 2
			}
			queryPaths = append(queryPaths, path)
		}
		if score == 0 {
			continue
		}
		matches = append(matches, CapabilitySearchResult{
			CapabilityID: capability.ID, SubjectClassURI: capability.SubjectClassURI, SubjectLabel: subject.Label,
			Parameters:  append([]ontologymodel.CapabilityParameter(nil), capability.Parameters...),
			Projections: append([]ontologymodel.CapabilityProjection(nil), capability.Projections...),
			QueryPaths:  queryPaths, Verification: capability.Verification, Score: score,
		})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].CapabilityID < matches[j].CapabilityID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	for index := range matches {
		matches[index].Score = 0
	}
	return map[string]any{
		"mode": "compiled_capabilities",
		"catalog": map[string]any{
			"schema_version": catalog.SchemaVersion, "compiler_version": catalog.CompilerVersion,
			"namespace": catalog.Namespace, "ontology_id": catalog.OntologyID, "version": catalog.Version,
			"ontology_sha256": catalog.OntologySHA256, "mapping_sha256": catalog.MappingSHA256,
		},
		"counts": map[string]int{
			"terms": len(catalog.Terms), "mapping_bindings": len(catalog.Mappings),
			"query_paths": len(catalog.QueryPaths), "capabilities": len(catalog.Capabilities),
			"structurally_invalid_capabilities": rejected,
		},
		"capabilities": matches,
	}
}

// semanticTextScore scores how well text matches the query: whole-field
// containment in the query weighs most, token hits add one point each.
func semanticTextScore(queryLower string, tokens []string, text string) int {
	haystack := strings.ToLower(text)
	score := 0
	for _, field := range strings.Fields(text) {
		field = strings.ToLower(strings.TrimSpace(field))
		if field != "" && strings.Contains(queryLower, field) {
			score += 20
		}
	}
	for _, token := range tokens {
		if strings.Contains(haystack, token) {
			score++
		}
	}
	return score
}

// LocalName extracts the fragment after the last '/' or '#' of an IRI.
func LocalName(iri string) string {
	iri = strings.TrimRight(iri, "/#")
	if index := strings.LastIndexAny(iri, "/#"); index >= 0 {
		return iri[index+1:]
	}
	return iri
}

// QueryTokens tokenizes a natural-language query into lowercase search
// tokens, adding Han bigrams for CJK text without word boundaries.
func QueryTokens(query string) []string {
	query = strings.ToLower(query)
	tokens := map[string]bool{}
	for _, field := range strings.FieldsFunc(query, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.In(r, unicode.Han))
	}) {
		runes := []rune(field)
		if len(runes) >= 2 {
			tokens[field] = true
		}
		if len(runes) > 2 && containsHan(runes) {
			for index := 0; index+1 < len(runes); index++ {
				tokens[string(runes[index:index+2])] = true
			}
		}
	}
	result := make([]string, 0, len(tokens))
	for token := range tokens {
		result = append(result, token)
	}
	return result
}

// containsHan reports whether runes contain at least one CJK character.
func containsHan(runes []rune) bool {
	for _, value := range runes {
		if unicode.In(value, unicode.Han) {
			return true
		}
	}
	return false
}
