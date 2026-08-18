package query

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"ontofly/internal/requestidentity"
)

// OntopConfig contains the connection settings of one Ontop SPARQL endpoint.
// Secrets come from the environment or service config and are never stored in
// an Agent definition.
type OntopConfig struct {
	BaseURL   string
	QueryPath string
	Token     string
	Username  string
	Password  string
	Timeout   time.Duration
	// HTTPClient overrides the default client (mainly for tests).
	HTTPClient *http.Client
}

// OntopClient executes validated read-only SPARQL against one Ontop endpoint.
type OntopClient struct {
	config OntopConfig
	client *http.Client
}

// NewOntopClient builds a client from config, defaulting the timeout to 120s.
func NewOntopClient(config OntopConfig) *OntopClient {
	client := config.HTTPClient
	if client == nil {
		timeout := config.Timeout
		if timeout <= 0 {
			timeout = 120 * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	return &OntopClient{config: config, client: client}
}

// Configured reports whether the endpoint base URL is set.
func (c *OntopClient) Configured() bool {
	return strings.TrimSpace(c.config.BaseURL) != ""
}

// Execute posts sparql to the Ontop query endpoint and returns the flattened
// result columns and rows. Callers must validate the query before executing.
func (c *OntopClient) Execute(ctx context.Context, sparql string) ([]string, []map[string]any, error) {
	endpoint := strings.TrimRight(c.config.BaseURL, "/") + NormalizePath(c.config.QueryPath)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(sparql))
	if err != nil {
		return nil, nil, fmt.Errorf("create Ontop request: %w", err)
	}
	request.Header.Set("Accept", "application/sparql-results+json, application/json")
	request.Header.Set("Content-Type", "application/sparql-query")
	if identity, ok := requestidentity.FromContext(ctx); ok {
		request.Header.Set(requestidentity.HeaderUsername, identity.Username)
		request.Header.Set(requestidentity.HeaderToken, identity.Token)
	}
	if c.config.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.config.Token)
	} else if c.config.Username != "" {
		request.SetBasicAuth(c.config.Username, c.config.Password)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil, nil, fmt.Errorf("execute Ontop query: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, nil, fmt.Errorf("Ontop returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	var result sparqlResult
	if err := DecodeLimitedJSON(response.Body, &result); err != nil {
		return nil, nil, fmt.Errorf("decode Ontop result: %w", err)
	}
	rows := make([]map[string]any, 0, len(result.Results.Bindings))
	for _, binding := range result.Results.Bindings {
		row := map[string]any{}
		for _, name := range result.Head.Vars {
			if value, ok := binding[name]; ok {
				row[name] = value.Value
			}
		}
		rows = append(rows, row)
	}
	return result.Head.Vars, rows, nil
}

// sparqlResult is the SPARQL 1.1 JSON results envelope returned by Ontop.
type sparqlResult struct {
	Head struct {
		Vars []string `json:"vars"`
	} `json:"head"`
	Results struct {
		Bindings []map[string]struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"bindings"`
	} `json:"results"`
}

// NormalizePath ensures path is empty or starts with exactly one '/'.
func NormalizePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "/") {
		return path
	}
	return "/" + path
}

// DecodeLimitedJSON decodes one JSON document, capping the input at 8 MiB.
func DecodeLimitedJSON(reader io.Reader, target any) error {
	decoder := json.NewDecoder(io.LimitReader(reader, 8<<20))
	return decoder.Decode(target)
}
