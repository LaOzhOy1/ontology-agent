package service

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const defaultIsMappedURI = "http://ontofly.dev/vocab/ontofly#isMapped"

type parsedEntity struct {
	URI                  string
	Kind                 string
	Label                string
	Comment              string
	Domains              []string
	Ranges               []string
	SuperClasses         []string
	SuperProperties      []string
	EquivalentClasses    []string
	EquivalentProperties []string
	InverseOf            string
	Mapped               bool
}

type parsedOntology struct {
	OntologyURI    string
	Sanitized      string
	Entities       []parsedEntity
	ClassCount     int
	MappedClasses  int
	PropertyCount  int
	AxiomCount     int
	StrippedMarker int
}

var (
	prefixDirectivePattern = regexp.MustCompile(`(?i)^\s*(?:@prefix|PREFIX)\s+([A-Za-z][\w-]*|):\s*<([^>]+)>`)
	labelValuePattern      = regexp.MustCompile(`(?is)\brdfs:label\s+("(?:\\.|[^"\\])*")`)
	commentValuePattern    = regexp.MustCompile(`(?is)\brdfs:comment\s+("(?:\\.|[^"\\])*")`)
	classObjectPattern     = regexp.MustCompile(`(?im)\brr:class\s+([^\r\n]+)`)
	predicateObjectPattern = regexp.MustCompile(`(?im)\brr:predicate\s+([^\r\n]+)`)
	iriTokenPattern        = regexp.MustCompile(`<[^>]+>|(?:[A-Za-z][\w-]*|):[A-Za-z_][\w.-]*`)
)

func parseAndSanitize(ontology, mapping, markerURI string) (parsedOntology, error) {
	if strings.TrimSpace(ontology) == "" {
		return parsedOntology{}, fmt.Errorf("ontology Turtle is empty")
	}
	if strings.TrimSpace(mapping) == "" || !strings.Contains(mapping, "rr:TriplesMap") {
		return parsedOntology{}, fmt.Errorf("mapping must contain rr:TriplesMap")
	}
	if markerURI == "" {
		markerURI = defaultIsMappedURI
	}
	prefixes := parsePrefixMap(ontology + "\n" + mapping)
	mappedClasses := extractMappedIRIs(mapping, classObjectPattern, prefixes)
	mappedProperties := extractMappedIRIs(mapping, predicateObjectPattern, prefixes)

	statements, err := splitTurtleStatements(ontology)
	if err != nil {
		return parsedOntology{}, err
	}
	cleaned := make([]string, 0, len(statements)+len(mappedClasses))
	stripped := 0
	for _, statement := range statements {
		clean, removed, err := stripIsMappedFromStatement(statement, prefixes)
		if err != nil {
			return parsedOntology{}, err
		}
		stripped += removed
		if strings.TrimSpace(clean) != "" {
			cleaned = append(cleaned, clean)
		}
	}

	entities := []parsedEntity{}
	ontologyURI := ""
	classCount := 0
	propertyCount := 0
	for _, statement := range cleaned {
		if prefixDirectivePattern.MatchString(statement) {
			continue
		}
		kind := ontologyEntityKind(statement, prefixes)
		subject := firstTurtleToken(statement)
		uri := resolveTurtleToken(subject, prefixes)
		if ontologyURI == "" && statementHasType(statement, prefixes, "http://www.w3.org/2002/07/owl#Ontology") {
			ontologyURI = uri
		}
		if kind == "" || uri == "" {
			continue
		}
		entity := parsedEntity{
			URI: uri, Kind: kind, Label: firstQuotedValue(labelValuePattern, statement),
			Comment:              firstQuotedValue(commentValuePattern, statement),
			Domains:              statementResourceValues(statement, prefixes, "http://www.w3.org/2000/01/rdf-schema#domain"),
			Ranges:               statementResourceValues(statement, prefixes, "http://www.w3.org/2000/01/rdf-schema#range"),
			SuperClasses:         statementResourceValues(statement, prefixes, "http://www.w3.org/2000/01/rdf-schema#subClassOf"),
			SuperProperties:      statementResourceValues(statement, prefixes, "http://www.w3.org/2000/01/rdf-schema#subPropertyOf"),
			EquivalentClasses:    statementResourceValues(statement, prefixes, "http://www.w3.org/2002/07/owl#equivalentClass"),
			EquivalentProperties: statementResourceValues(statement, prefixes, "http://www.w3.org/2002/07/owl#equivalentProperty"),
			InverseOf:            firstStatementResource(statement, prefixes, "http://www.w3.org/2002/07/owl#inverseOf"),
		}
		if kind == "class" {
			classCount++
			entity.Mapped = mappedClasses[uri]
		} else {
			propertyCount++
			entity.Mapped = mappedProperties[uri]
		}
		entities = append(entities, entity)
	}
	if classCount == 0 && propertyCount == 0 {
		return parsedOntology{}, fmt.Errorf("ontology does not declare any named classes or properties")
	}

	mappedClassURIs := make([]string, 0, len(mappedClasses))
	knownClasses := map[string]bool{}
	for _, entity := range entities {
		if entity.Kind == "class" {
			knownClasses[entity.URI] = true
		}
	}
	for uri := range mappedClasses {
		if knownClasses[uri] {
			mappedClassURIs = append(mappedClassURIs, uri)
		}
	}
	sort.Strings(mappedClassURIs)
	for _, uri := range mappedClassURIs {
		cleaned = append(cleaned, fmt.Sprintf("<%s> <%s> true .", uri, markerURI))
	}

	sanitized := strings.TrimSpace(strings.Join(cleaned, "\n\n")) + "\n"
	return parsedOntology{
		OntologyURI: ontologyURI, Sanitized: sanitized, Entities: entities,
		ClassCount: classCount, MappedClasses: len(mappedClassURIs), PropertyCount: propertyCount,
		AxiomCount: estimateTripleCount(cleaned), StrippedMarker: stripped,
	}, nil
}

func splitTurtleStatements(content string) ([]string, error) {
	statements := []string{}
	var current strings.Builder
	inIRI := false
	quote := rune(0)
	escaped := false
	depth := 0
	inComment := false
	runes := []rune(content)
	for index, char := range runes {
		if inComment {
			if char == '\n' {
				inComment = false
				current.WriteRune(char)
			}
			continue
		}
		if quote != 0 {
			current.WriteRune(char)
			if escaped {
				escaped = false
				continue
			}
			if char == '\\' {
				escaped = true
				continue
			}
			if char == quote {
				quote = 0
			}
			continue
		}
		if inIRI {
			current.WriteRune(char)
			if char == '>' {
				inIRI = false
			}
			continue
		}
		switch char {
		case '#':
			inComment = true
		case '<':
			inIRI = true
			current.WriteRune(char)
		case '\'', '"':
			quote = char
			current.WriteRune(char)
		case '[', '(':
			depth++
			current.WriteRune(char)
		case ']', ')':
			if depth > 0 {
				depth--
			}
			current.WriteRune(char)
		case '.':
			current.WriteRune(char)
			nextBoundary := index+1 == len(runes) || unicode.IsSpace(runes[index+1]) || runes[index+1] == '#'
			if depth == 0 && nextBoundary {
				statement := strings.TrimSpace(current.String())
				if statement != "" {
					statements = append(statements, statement)
				}
				current.Reset()
			}
		default:
			current.WriteRune(char)
		}
	}
	if quote != 0 || inIRI || depth != 0 {
		return nil, fmt.Errorf("ontology Turtle contains an unterminated string, IRI, or collection")
	}
	if trailing := strings.TrimSpace(current.String()); trailing != "" {
		return nil, fmt.Errorf("ontology Turtle statement is missing a terminating dot")
	}
	return statements, nil
}

func stripIsMappedFromStatement(statement string, prefixes map[string]string) (string, int, error) {
	if prefixDirectivePattern.MatchString(statement) {
		return statement, 0, nil
	}
	body := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(statement), "."))
	clauses := splitTopLevel(body, ';')
	if len(clauses) == 0 {
		return statement, 0, nil
	}
	kept := []string{}
	removed := 0
	for index, clause := range clauses {
		tokens := turtleTokens(clause)
		predicateIndex := 0
		if index == 0 {
			predicateIndex = 1
		}
		if len(tokens) <= predicateIndex {
			kept = append(kept, strings.TrimSpace(clause))
			continue
		}
		if isIsMappedToken(tokens[predicateIndex], prefixes) {
			removed++
			continue
		}
		kept = append(kept, strings.TrimSpace(clause))
	}
	if removed == 0 {
		if containsIsMappedPredicate(body, prefixes) {
			return "", 0, fmt.Errorf("ontology contains a nested isMapped assertion that cannot be sanitized safely")
		}
		return statement, 0, nil
	}
	if len(kept) == 0 || (len(kept) == 1 && len(turtleTokens(kept[0])) < 3) {
		return "", removed, nil
	}
	return strings.Join(kept, " ;\n  ") + " .", removed, nil
}

func splitTopLevel(value string, separator rune) []string {
	parts := []string{}
	var current strings.Builder
	quote := rune(0)
	inIRI := false
	escaped := false
	depth := 0
	for _, char := range value {
		if quote != 0 {
			current.WriteRune(char)
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == quote {
				quote = 0
			}
			continue
		}
		if inIRI {
			current.WriteRune(char)
			if char == '>' {
				inIRI = false
			}
			continue
		}
		switch char {
		case '<':
			inIRI = true
		case '\'', '"':
			quote = char
		case '[', '(':
			depth++
		case ']', ')':
			if depth > 0 {
				depth--
			}
		}
		if char == separator && depth == 0 {
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteRune(char)
	}
	parts = append(parts, current.String())
	return parts
}

func turtleTokens(value string) []string {
	tokens := []string{}
	var current strings.Builder
	quote := rune(0)
	inIRI := false
	escaped := false
	depth := 0
	flush := func() {
		if token := strings.TrimSpace(current.String()); token != "" {
			tokens = append(tokens, token)
		}
		current.Reset()
	}
	for _, char := range value {
		if quote != 0 {
			current.WriteRune(char)
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == quote {
				quote = 0
			}
			continue
		}
		if inIRI {
			current.WriteRune(char)
			if char == '>' {
				inIRI = false
			}
			continue
		}
		if char == '<' {
			inIRI = true
			current.WriteRune(char)
			continue
		}
		if char == '\'' || char == '"' {
			quote = char
			current.WriteRune(char)
			continue
		}
		if char == '[' || char == '(' {
			depth++
		}
		if char == ']' || char == ')' {
			if depth > 0 {
				depth--
			}
		}
		if unicode.IsSpace(char) && depth == 0 {
			flush()
			continue
		}
		current.WriteRune(char)
	}
	flush()
	return tokens
}

func containsIsMappedPredicate(value string, prefixes map[string]string) bool {
	for _, token := range iriTokenPattern.FindAllString(value, -1) {
		if isIsMappedToken(token, prefixes) {
			return true
		}
	}
	return false
}

func isIsMappedToken(token string, prefixes map[string]string) bool {
	iri := resolveTurtleToken(token, prefixes)
	if iri != "" {
		return localIRIName(iri) == "isMapped"
	}
	return strings.TrimSpace(token) == "isMapped"
}

func parsePrefixMap(content string) map[string]string {
	result := map[string]string{
		"rdf":  "http://www.w3.org/1999/02/22-rdf-syntax-ns#",
		"rdfs": "http://www.w3.org/2000/01/rdf-schema#",
		"owl":  "http://www.w3.org/2002/07/owl#",
		"rr":   "http://www.w3.org/ns/r2rml#",
	}
	for _, line := range strings.Split(content, "\n") {
		if match := prefixDirectivePattern.FindStringSubmatch(line); len(match) == 3 {
			result[strings.TrimSuffix(match[1], ":")] = match[2]
		}
	}
	return result
}

func extractMappedIRIs(mapping string, pattern *regexp.Regexp, prefixes map[string]string) map[string]bool {
	result := map[string]bool{}
	for _, match := range pattern.FindAllStringSubmatch(mapping, -1) {
		objects := match[1]
		if boundary := strings.IndexAny(objects, ";]"); boundary >= 0 {
			objects = objects[:boundary]
		}
		for _, token := range iriTokenPattern.FindAllString(objects, -1) {
			if iri := resolveTurtleToken(token, prefixes); iri != "" {
				result[iri] = true
			}
		}
	}
	return result
}

func resolveTurtleToken(token string, prefixes map[string]string) string {
	token = strings.TrimSpace(strings.Trim(token, ",;"))
	if strings.HasPrefix(token, "<") && strings.HasSuffix(token, ">") {
		return strings.TrimSuffix(strings.TrimPrefix(token, "<"), ">")
	}
	prefix, local, found := strings.Cut(token, ":")
	if !found || local == "" {
		return ""
	}
	base, ok := prefixes[prefix]
	if !ok {
		return ""
	}
	return base + local
}

func ontologyEntityKind(statement string, prefixes map[string]string) string {
	for _, entityType := range statementTypes(statement, prefixes) {
		switch entityType {
		case "http://www.w3.org/2002/07/owl#Class", "http://www.w3.org/2000/01/rdf-schema#Class":
			return "class"
		case "http://www.w3.org/2002/07/owl#ObjectProperty":
			return "object_property"
		case "http://www.w3.org/2002/07/owl#DatatypeProperty":
			return "datatype_property"
		case "http://www.w3.org/1999/02/22-rdf-syntax-ns#Property", "http://www.w3.org/2002/07/owl#AnnotationProperty":
			return "property"
		}
	}
	return ""
}

func statementHasType(statement string, prefixes map[string]string, want string) bool {
	for _, entityType := range statementTypes(statement, prefixes) {
		if entityType == want {
			return true
		}
	}
	return false
}

func statementTypes(statement string, prefixes map[string]string) []string {
	body := strings.TrimSuffix(strings.TrimSpace(statement), ".")
	clauses := splitTopLevel(body, ';')
	if len(clauses) == 0 {
		return nil
	}
	tokens := turtleTokens(clauses[0])
	if len(tokens) < 3 {
		return nil
	}
	predicate := resolveTurtleToken(tokens[1], prefixes)
	if tokens[1] != "a" && predicate != "http://www.w3.org/1999/02/22-rdf-syntax-ns#type" {
		return nil
	}
	result := []string{}
	for _, token := range tokens[2:] {
		for _, candidate := range strings.Split(token, ",") {
			if iri := resolveTurtleToken(candidate, prefixes); iri != "" {
				result = append(result, iri)
			}
		}
	}
	return result
}

func statementResourceValues(statement string, prefixes map[string]string, predicateURI string) []string {
	body := strings.TrimSuffix(strings.TrimSpace(statement), ".")
	clauses := splitTopLevel(body, ';')
	result := []string{}
	for index, clause := range clauses {
		tokens := turtleTokens(clause)
		predicateIndex := 0
		if index == 0 {
			predicateIndex = 1
		}
		if len(tokens) <= predicateIndex+1 {
			continue
		}
		predicate := resolveTurtleToken(tokens[predicateIndex], prefixes)
		if tokens[predicateIndex] == "a" {
			predicate = "http://www.w3.org/1999/02/22-rdf-syntax-ns#type"
		}
		if predicate != predicateURI {
			continue
		}
		objects := strings.Join(tokens[predicateIndex+1:], " ")
		for _, object := range splitTopLevel(objects, ',') {
			if iri := resolveTurtleToken(strings.TrimSpace(object), prefixes); iri != "" {
				result = append(result, iri)
			}
		}
	}
	sort.Strings(result)
	return compactStrings(result)
}

func compactStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	result := values[:1]
	for _, value := range values[1:] {
		if value != result[len(result)-1] {
			result = append(result, value)
		}
	}
	return result
}

func firstStatementResource(statement string, prefixes map[string]string, predicateURI string) string {
	values := statementResourceValues(statement, prefixes, predicateURI)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func firstTurtleToken(statement string) string {
	tokens := turtleTokens(statement)
	if len(tokens) == 0 {
		return ""
	}
	return tokens[0]
}

func firstQuotedValue(pattern *regexp.Regexp, statement string) string {
	match := pattern.FindStringSubmatch(statement)
	if len(match) != 2 {
		return ""
	}
	value, err := strconv.Unquote(match[1])
	if err != nil {
		return ""
	}
	return value
}

func localIRIName(iri string) string {
	if index := strings.LastIndexAny(iri, "#/"); index >= 0 && index+1 < len(iri) {
		return iri[index+1:]
	}
	return iri
}

func estimateTripleCount(statements []string) int {
	total := 0
	for _, statement := range statements {
		if prefixDirectivePattern.MatchString(statement) {
			continue
		}
		clauses := splitTopLevel(strings.TrimSuffix(strings.TrimSpace(statement), "."), ';')
		for _, clause := range clauses {
			objects := splitTopLevel(clause, ',')
			if len(objects) > 0 {
				total += len(objects)
			}
		}
	}
	return total
}
