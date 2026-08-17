package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ontofly/internal/ontology/model"
)

const (
	capabilitySchemaVersion   = "1"
	capabilityCompilerVersion = "query-capability-compiler/v1"
	rdfTypeURI                = "http://www.w3.org/1999/02/22-rdf-syntax-ns#type"
	rrBaseURI                 = "http://www.w3.org/ns/r2rml#"
)

var templateParameterPattern = regexp.MustCompile(`\{([^{}]+)\}`)

type mappingValue struct {
	resource string
	literal  string
}

type mappingGraph map[string]map[string][]mappingValue

type compiledTriplesMap struct {
	id              string
	tableName       string
	subjectTemplate string
	classes         []string
	bindings        []model.MappingBinding
}

// compileCapabilityCatalog transforms an ontology+R2RML pair into a deterministic,
// verified catalog of query capabilities and paths. This is the ONLY place where
// ontology reasoning happens; the result is cached and used at runtime without re-inference.
//
// Reasoning scope:
//   - RDFS subClassOf transitive closure (for domain/range validation)
//   - Does NOT perform full OWL reasoning (equivalentClass, propertyChain, etc.)
//   - See docs/ontology-reasoning.md for supported rules and extension guidelines
//
// Output guarantees:
//   - Deterministic: same input always produces byte-identical output
//   - Verified: every QueryCapability has structural validation status
//   - Self-contained: runtime needs no access to raw ontology/mapping text
func compileCapabilityCatalog(
	namespace, ontologyID, version, ontologySHA256, mappingSHA256, mapping string,
	parsed parsedOntology,
) (*model.CapabilityCatalog, error) {
	graph, prefixes, err := parseR2RMLGraph(mapping)
	if err != nil {
		return nil, err
	}
	triplesMaps := compileTriplesMaps(graph, prefixes, mapping)
	if len(triplesMaps) == 0 {
		return nil, fmt.Errorf("mapping does not define any usable rr:TriplesMap")
	}

	terms := make([]model.SemanticTerm, 0, len(parsed.Entities))
	termByURI := make(map[string]model.SemanticTerm, len(parsed.Entities))
	for _, entity := range parsed.Entities {
		term := model.SemanticTerm{
			URI: entity.URI, Kind: entity.Kind, Label: entity.Label, Comment: entity.Comment,
			Domains: append([]string(nil), entity.Domains...), Ranges: append([]string(nil), entity.Ranges...),
			SuperClasses: append([]string(nil), entity.SuperClasses...), Mapped: entity.Mapped,
		}
		terms = append(terms, term)
		termByURI[term.URI] = term
	}
	sort.Slice(terms, func(i, j int) bool { return terms[i].URI < terms[j].URI })

	classByTriplesMap := map[string][]string{}
	for _, triplesMap := range triplesMaps {
		classByTriplesMap[triplesMap.id] = append([]string(nil), triplesMap.classes...)
	}

	allBindings := []model.MappingBinding{}
	paths := []model.QueryPath{}
	pathIDsByTriplesMap := map[string][]string{}
	for _, triplesMap := range triplesMaps {
		allBindings = append(allBindings, triplesMap.bindings...)
		for _, binding := range triplesMap.bindings {
			if binding.ParentTriplesMap == "" {
				continue
			}
			toClasses := classByTriplesMap[binding.ParentTriplesMap]
			for _, fromClass := range triplesMap.classes {
				for _, toClass := range toClasses {
					issues := []string{}
					predicate, predicateKnown := termByURI[binding.PredicateURI]
					if !predicateKnown || !predicate.Mapped {
						issues = append(issues, "predicate is not a mapped ontology term")
					}
					if !classMatchesAnyDomain(fromClass, predicate.Domains, termByURI) {
						issues = append(issues, "source class does not satisfy predicate domain")
					}
					if !classMatchesAnyRange(toClass, predicate.Ranges, termByURI) {
						issues = append(issues, "target class does not satisfy predicate range")
					}
					if len(binding.JoinConditions) == 0 {
						issues = append(issues, "parentTriplesMap has no join condition")
					}
					pathID := stableID("path", strings.Join([]string{triplesMap.id, binding.PredicateURI, binding.ParentTriplesMap, fromClass, toClass}, "\x00"))
					paths = append(paths, model.QueryPath{
						ID: pathID, PredicateURI: binding.PredicateURI, FromClassURI: fromClass, ToClassURI: toClass,
						TriplesMapID: triplesMap.id, ParentTriplesMap: binding.ParentTriplesMap,
						JoinConditions: append([]model.JoinCondition(nil), binding.JoinConditions...),
						Verified:       len(issues) == 0, Issues: issues,
					})
					pathIDsByTriplesMap[triplesMap.id] = append(pathIDsByTriplesMap[triplesMap.id], pathID)
				}
			}
		}
	}
	sort.Slice(allBindings, func(i, j int) bool { return allBindings[i].ID < allBindings[j].ID })
	sort.Slice(paths, func(i, j int) bool { return paths[i].ID < paths[j].ID })

	capabilities := []model.QueryCapability{}
	for _, triplesMap := range triplesMaps {
		for _, classURI := range triplesMap.classes {
			issues := []string{}
			classTerm, classKnown := termByURI[classURI]
			mappingValid := classKnown && classTerm.Kind == "class" && classTerm.Mapped
			if !mappingValid {
				issues = append(issues, "subject class is not a mapped ontology class")
			}
			domainRangeValid := true
			projections := []model.CapabilityProjection{}
			for _, binding := range triplesMap.bindings {
				if binding.ClassURI != classURI || binding.ParentTriplesMap != "" {
					continue
				}
				predicate, known := termByURI[binding.PredicateURI]
				if !known || !predicate.Mapped {
					mappingValid = false
					issues = append(issues, "projection "+binding.PredicateURI+" is not a mapped ontology property")
					continue
				}
				if !classMatchesAnyDomain(classURI, predicate.Domains, termByURI) {
					domainRangeValid = false
					issues = append(issues, "projection "+binding.PredicateURI+" does not match subject domain")
					continue
				}
				projections = append(projections, model.CapabilityProjection{
					Name: localIRIName(binding.PredicateURI), PredicateURI: binding.PredicateURI,
					DatatypeURI: firstNonEmpty(binding.DatatypeURI, firstString(predicate.Ranges)),
					BindingID:   binding.ID, Filterable: binding.Column != "" || binding.ObjectTemplate != "",
				})
			}
			sort.Slice(projections, func(i, j int) bool { return projections[i].PredicateURI < projections[j].PredicateURI })
			parameters := templateParameters(triplesMap.subjectTemplate)
			pathIDs := compactSortedStrings(pathIDsByTriplesMap[triplesMap.id])
			capabilities = append(capabilities, model.QueryCapability{
				ID: stableID("capability", triplesMap.id+"\x00"+classURI), TriplesMapID: triplesMap.id,
				SubjectClassURI: classURI, TableName: triplesMap.tableName, SubjectTemplate: triplesMap.subjectTemplate,
				Parameters: parameters, Projections: projections, QueryPathIDs: pathIDs,
				Verification: model.CapabilityVerification{
					MappingValid: mappingValid, DomainRangeValid: domainRangeValid,
					DataStatus: "not_verified", Issues: compactSortedStrings(issues),
				},
			})
		}
	}
	sort.Slice(capabilities, func(i, j int) bool { return capabilities[i].ID < capabilities[j].ID })

	return &model.CapabilityCatalog{
		SchemaVersion: capabilitySchemaVersion, CompilerVersion: capabilityCompilerVersion,
		Namespace: namespace, OntologyID: ontologyID, Version: version,
		OntologySHA256: ontologySHA256, MappingSHA256: mappingSHA256,
		Terms: terms, Mappings: allBindings, QueryPaths: paths, Capabilities: capabilities,
	}, nil
}

func parseR2RMLGraph(content string) (mappingGraph, map[string]string, error) {
	statements, err := splitTurtleStatements(content)
	if err != nil {
		return nil, nil, fmt.Errorf("parse R2RML: %w", err)
	}
	prefixes := parsePrefixMap(content)
	graph := mappingGraph{}
	for _, statement := range statements {
		if prefixDirectivePattern.MatchString(statement) {
			continue
		}
		body := strings.TrimSuffix(strings.TrimSpace(statement), ".")
		clauses := splitTopLevel(body, ';')
		if len(clauses) == 0 {
			continue
		}
		subject := ""
		for index, clause := range clauses {
			tokens := turtleTokens(clause)
			predicateIndex := 0
			if index == 0 {
				if len(tokens) < 3 {
					continue
				}
				subject = mappingResource(tokens[0], prefixes)
				predicateIndex = 1
			}
			if subject == "" || len(tokens) <= predicateIndex+1 {
				continue
			}
			predicate := mappingResource(tokens[predicateIndex], prefixes)
			if tokens[predicateIndex] == "a" {
				predicate = rdfTypeURI
			}
			if predicate == "" {
				continue
			}
			objects := strings.Join(tokens[predicateIndex+1:], " ")
			for objectIndex, object := range splitTopLevel(objects, ',') {
				addMappingObject(graph, prefixes, subject, predicate, strings.TrimSpace(object), objectIndex)
			}
		}
	}
	return graph, prefixes, nil
}

func addMappingObject(
	graph mappingGraph,
	prefixes map[string]string,
	subject, predicate, token string,
	objectIndex int,
) {
	if strings.HasPrefix(token, "[") && strings.HasSuffix(strings.TrimSpace(token), "]") {
		generated := "_:generated-" + strings.TrimPrefix(stableID("node", strings.Join([]string{subject, predicate, strconv.Itoa(objectIndex), token}, "\x00")), "node:")
		appendMappingValue(graph, subject, predicate, mappingValue{resource: generated})
		body := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(token), "["), "]"))
		for clauseIndex, clause := range splitTopLevel(body, ';') {
			tokens := turtleTokens(clause)
			if len(tokens) < 2 {
				continue
			}
			nestedPredicate := mappingResource(tokens[0], prefixes)
			if tokens[0] == "a" {
				nestedPredicate = rdfTypeURI
			}
			if nestedPredicate == "" {
				continue
			}
			nestedObjects := strings.Join(tokens[1:], " ")
			for nestedIndex, nestedObject := range splitTopLevel(nestedObjects, ',') {
				addMappingObject(
					graph, prefixes, generated, nestedPredicate, strings.TrimSpace(nestedObject),
					clauseIndex*1000+nestedIndex,
				)
			}
		}
		return
	}
	if value, ok := parseMappingValue(token, prefixes); ok {
		appendMappingValue(graph, subject, predicate, value)
	}
}

func appendMappingValue(graph mappingGraph, subject, predicate string, value mappingValue) {
	if graph[subject] == nil {
		graph[subject] = map[string][]mappingValue{}
	}
	graph[subject][predicate] = append(graph[subject][predicate], value)
}

func parseMappingValue(token string, prefixes map[string]string) (mappingValue, bool) {
	if strings.HasPrefix(token, "(") {
		return mappingValue{}, false
	}
	if strings.HasPrefix(token, "\"") || strings.HasPrefix(token, "'") {
		quote := token[0]
		end := 1
		escaped := false
		for ; end < len(token); end++ {
			if escaped {
				escaped = false
				continue
			}
			if token[end] == '\\' {
				escaped = true
				continue
			}
			if token[end] == quote {
				break
			}
		}
		if end >= len(token) {
			return mappingValue{}, false
		}
		literalToken := token[:end+1]
		literal, err := strconv.Unquote(literalToken)
		if err != nil && quote == '\'' {
			literal = strings.Trim(literalToken, "'")
		} else if err != nil {
			return mappingValue{}, false
		}
		return mappingValue{literal: literal}, true
	}
	resource := mappingResource(token, prefixes)
	return mappingValue{resource: resource}, resource != ""
}

func mappingResource(token string, prefixes map[string]string) string {
	token = strings.TrimSpace(strings.Trim(token, ",;"))
	if strings.HasPrefix(token, "_:") {
		return token
	}
	return resolveTurtleToken(token, prefixes)
}

func compileTriplesMaps(graph mappingGraph, prefixes map[string]string, rawMapping string) []compiledTriplesMap {
	triplesMapType := rrBaseURI + "TriplesMap"
	ids := []string{}
	for subject := range graph {
		if hasResource(graph, subject, rdfTypeURI, triplesMapType) {
			ids = append(ids, subject)
		}
	}
	sort.Strings(ids)
	result := make([]compiledTriplesMap, 0, len(ids))
	for _, id := range ids {
		subjectMap := firstResource(graph, id, rrBaseURI+"subjectMap")
		classes := resources(graph, subjectMap, rrBaseURI+"class")
		logicalTable := firstResource(graph, id, rrBaseURI+"logicalTable")
		triplesMap := compiledTriplesMap{
			id: id, tableName: firstLiteral(graph, logicalTable, rrBaseURI+"tableName"),
			subjectTemplate: firstLiteral(graph, subjectMap, rrBaseURI+"template"), classes: compactSortedStrings(classes),
		}
		for _, pom := range resources(graph, id, rrBaseURI+"predicateObjectMap") {
			predicates := resources(graph, pom, rrBaseURI+"predicate")
			objectMap := firstResource(graph, pom, rrBaseURI+"objectMap")
			for _, classURI := range triplesMap.classes {
				for _, predicateURI := range predicates {
					binding := model.MappingBinding{
						ID:           stableID("binding", strings.Join([]string{id, classURI, predicateURI, pom}, "\x00")),
						TriplesMapID: id, TableName: triplesMap.tableName, SubjectTemplate: triplesMap.subjectTemplate,
						ClassURI: classURI, PredicateURI: predicateURI,
						Column:           firstLiteral(graph, objectMap, rrBaseURI+"column"),
						DatatypeURI:      firstResource(graph, objectMap, rrBaseURI+"datatype"),
						ObjectTemplate:   firstLiteral(graph, objectMap, rrBaseURI+"template"),
						ParentTriplesMap: firstResource(graph, objectMap, rrBaseURI+"parentTriplesMap"),
					}
					for _, join := range resources(graph, objectMap, rrBaseURI+"joinCondition") {
						condition := model.JoinCondition{
							ChildColumn:  firstLiteral(graph, join, rrBaseURI+"child"),
							ParentColumn: firstLiteral(graph, join, rrBaseURI+"parent"),
						}
						if condition.ChildColumn != "" || condition.ParentColumn != "" {
							binding.JoinConditions = append(binding.JoinConditions, condition)
						}
					}
					triplesMap.bindings = append(triplesMap.bindings, binding)
				}
			}
		}
		if len(triplesMap.classes) == 0 {
			triplesMap.classes = inlineTriplesMapClasses(rawMapping, id, prefixes)
		}
		result = append(result, triplesMap)
	}
	return result
}

func inlineTriplesMapClasses(mapping, id string, prefixes map[string]string) []string {
	for _, statement := range mustSplitStatements(mapping) {
		if mappingResource(firstTurtleToken(statement), prefixes) != id {
			continue
		}
		return compactSortedStrings(mapKeys(extractMappedIRIs(statement, classObjectPattern, prefixes)))
	}
	return nil
}

func mustSplitStatements(content string) []string {
	statements, _ := splitTurtleStatements(content)
	return statements
}

func mapKeys(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	return result
}

func hasResource(graph mappingGraph, subject, predicate, want string) bool {
	for _, value := range graph[subject][predicate] {
		if value.resource == want {
			return true
		}
	}
	return false
}

func resources(graph mappingGraph, subject, predicate string) []string {
	result := []string{}
	for _, value := range graph[subject][predicate] {
		if value.resource != "" {
			result = append(result, value.resource)
		}
	}
	return compactSortedStrings(result)
}

func firstResource(graph mappingGraph, subject, predicate string) string {
	values := resources(graph, subject, predicate)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func firstLiteral(graph mappingGraph, subject, predicate string) string {
	for _, value := range graph[subject][predicate] {
		if value.literal != "" {
			return value.literal
		}
	}
	return ""
}

func templateParameters(template string) []model.CapabilityParameter {
	names := []string{}
	for _, match := range templateParameterPattern.FindAllStringSubmatch(template, -1) {
		if len(match) == 2 {
			names = append(names, strings.TrimSpace(match[1]))
		}
	}
	names = compactSortedStrings(names)
	result := make([]model.CapabilityParameter, 0, len(names))
	for _, name := range names {
		result = append(result, model.CapabilityParameter{Name: name, Source: "subject_template", Required: true})
	}
	return result
}

func classMatchesAnyDomain(classURI string, domains []string, terms map[string]model.SemanticTerm) bool {
	if len(domains) == 0 {
		return true
	}
	for _, domain := range domains {
		if classIsOrExtends(classURI, domain, terms, map[string]bool{}) {
			return true
		}
	}
	return false
}

func classMatchesAnyRange(classURI string, ranges []string, terms map[string]model.SemanticTerm) bool {
	if len(ranges) == 0 {
		return true
	}
	for _, rangeURI := range ranges {
		if classIsOrExtends(classURI, rangeURI, terms, map[string]bool{}) {
			return true
		}
	}
	return false
}

// classIsOrExtends implements RDFS subClassOf transitive closure for domain/range validation.
//
// Supported inference rules:
//   - rdfs:subClassOf transitivity (rdfs11): A→B→C implies A→C
//   - Cycle detection via visited map (prevents infinite loops)
//
// NOT supported (by design):
//   - owl:equivalentClass / owl:sameAs (class/instance equivalence)
//   - rdfs:subPropertyOf (property hierarchy)
//   - owl:inverseOf, owl:TransitiveProperty, owl:SymmetricProperty
//   - owl:propertyChainAxiom (multi-hop reasoning)
//   - Cardinality restrictions, disjoint classes, etc.
//
// Rationale: This is a minimal inference engine optimized for R2RML domain/range validation
// during capability compilation. Full OWL reasoning is deferred to external reasoners if needed.
// See docs/ontology-reasoning.md for extension guidelines.
func classIsOrExtends(classURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
	if classURI == target {
		return true
	}
	if visited[classURI] {
		return false
	}
	visited[classURI] = true
	for _, parent := range terms[classURI].SuperClasses {
		if classIsOrExtends(parent, target, terms, visited) {
			return true
		}
	}
	return false
}

func compactSortedStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	copyValues := append([]string(nil), values...)
	sort.Strings(copyValues)
	result := copyValues[:1]
	for _, value := range copyValues[1:] {
		if value != "" && value != result[len(result)-1] {
			result = append(result, value)
		}
	}
	if len(result) == 1 && result[0] == "" {
		return nil
	}
	return result
}

func stableID(prefix, value string) string {
	digest := sha256.Sum256([]byte(value))
	return prefix + ":" + hex.EncodeToString(digest[:8])
}

func firstString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
