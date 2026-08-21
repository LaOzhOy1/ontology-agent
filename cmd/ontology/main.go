// Package main starts the standalone ontology service: the ontology/rule
// management REST API plus the MCP tool endpoint (JSON-RPC 2.0 over HTTP).
package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	healthhandler "ontofly/internal/health"
	"ontofly/internal/mcpserver"
	ontologyhandler "ontofly/internal/ontology/handler"
	ontologyquery "ontofly/internal/ontology/query"
	ontologyrepo "ontofly/internal/ontology/repo"
	ontologyservice "ontofly/internal/ontology/service"
	ontologytool "ontofly/internal/ontology/tool"
	rulehandler "ontofly/internal/rule/handler"
	rulerepo "ontofly/internal/rule/repo"
	"ontofly/pkg/logger"
	"ontofly/pkg/mysql"
)

// Config contains the ontology service startup settings. It mirrors
// configs/ontology-service.json; "${VAR}" placeholders in the file are
// expanded from the environment.
type Config struct {
	Port   int    `json:"port"`
	APIKey string `json:"api_key"`

	Storage struct {
		RegistryPath string `json:"registry_path"`
		ArtifactDir  string `json:"artifact_dir"`
		RuleDir      string `json:"rule_dir"`
		GraphDir     string `json:"graph_dir"`
		VectorPath   string `json:"vector_path"`
	} `json:"storage"`

	Ontop struct {
		BaseURL        string  `json:"base_url"`
		QueryPath      string  `json:"query_path"`
		Token          string  `json:"token"`
		Username       string  `json:"username"`
		Password       string  `json:"password"`
		TimeoutSeconds float64 `json:"timeout_seconds"`
	} `json:"ontop"`

	Embedding struct {
		ModelID    string `json:"model_id"`
		Provider   string `json:"provider"`
		Dimensions int    `json:"dimensions"`
	} `json:"embedding"`

	GraphBaseURI string `json:"graph_base_uri"`
	VectorIndex  string `json:"vector_index"`
}

// Addr returns the HTTP listen address.
func (c Config) Addr() string {
	return fmt.Sprintf(":%d", c.Port)
}

func main() {
	ctx := context.Background()
	log := logger.New()
	if err := loadDotEnv(".env"); err != nil {
		log.Error(ctx, "load .env failed", "error", err)
		os.Exit(1)
	}
	if externalDotEnv := strings.TrimSpace(os.Getenv("ONTOLOGY_SERVICE_DOTENV_PATH")); externalDotEnv != "" {
		if err := loadDotEnv(externalDotEnv); err != nil {
			log.Error(ctx, "load external .env failed", "path", externalDotEnv, "error", err)
			os.Exit(1)
		}
	}

	config, err := loadConfig("configs/ontology-service.json")
	if err != nil {
		log.Error(ctx, "load config failed", "error", err)
		os.Exit(1)
	}

	var mysqlDB *sql.DB
	if dsn := strings.TrimSpace(os.Getenv("ONTOAGENT_MYSQL_DSN")); dsn != "" {
		var err error
		mysqlDB, err = mysql.Open(ctx, dsn)
		if err != nil {
			log.Error(ctx, "open mysql failed", "error", err)
			os.Exit(1)
		}
	}

	ontologyService, artifacts := buildOntologyService(config, mysqlDB)
	var ruleRepository rulerepo.Repository
	if mysqlDB != nil {
		ruleRepository = rulerepo.NewMySQLRepository(mysqlDB)
	} else {
		ruleRepository = rulerepo.NewFileRepository(config.Storage.RuleDir)
	}

	ontop := ontologyquery.NewOntopClient(ontologyquery.OntopConfig{
		BaseURL:   config.Ontop.BaseURL,
		QueryPath: config.Ontop.QueryPath,
		Token:     config.Ontop.Token,
		Username:  config.Ontop.Username,
		Password:  config.Ontop.Password,
		Timeout:   time.Duration(config.Ontop.TimeoutSeconds * float64(time.Second)),
	})
	catalogCache := ontologytool.NewCatalogCache()
	toolDeps := ontologytool.Deps{Loader: ontologyService, Rules: ruleRepository, Ontop: ontop, Cache: catalogCache}
	mcpHandler := mcpserver.New(
		config.APIKey,
		ontologytool.NewQueryContextTool(toolDeps),
		ontologytool.NewSearchOntologyTool(toolDeps),
		ontologytool.NewCapabilityDetailTool(toolDeps),
		ontologytool.NewValidateSPARQLTool(toolDeps),
		ontologytool.NewExecuteSPARQLTool(toolDeps),
	)

	ontologyHandler := ontologyhandler.New(ontologyService, config.APIKey).
		WithRuleLister(ruleRepository).
		WithCatalogInvalidator(catalogCache)
	ruleHandler := rulehandler.New(ruleRepository, ontologyService, config.APIKey).
		WithCatalogInvalidator(catalogCache)
	healthHandler := healthhandler.New(artifacts)

	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/health", healthHandler)
	mux.Handle("/health/", healthHandler)
	mux.Handle("/ontologies", ontologyHandler)
	mux.Handle("/ontologies/", ontologyHandler)
	mux.Handle("/rules", ruleHandler)
	mux.Handle("/rules/", ruleHandler)

	server := &http.Server{
		Addr:              config.Addr(),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Info(ctx, "starting ontology service", "addr", config.Addr())
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error(ctx, "ontology service failed", "error", err)
		os.Exit(1)
	}
}

// loadConfig reads the JSON config, expands "${VAR}" environment placeholders,
// and applies environment overrides on top of the defaults.
func loadConfig(path string) (Config, error) {
	config := Config{Port: 8081, APIKey: "ontology-dev-key", GraphBaseURI: "http://ontofly.dev/graphs", VectorIndex: "ontofly-ontology-embeddings"}
	config.Storage.RegistryPath = "/tmp/ontofly-ontology-registry.json"
	config.Storage.ArtifactDir = "/tmp/ontofly-ontology-artifacts"
	config.Storage.RuleDir = "/tmp/ontofly-rules"
	config.Storage.GraphDir = "/tmp/ontofly-ontology-graphs"
	config.Storage.VectorPath = "/tmp/ontofly-ontology-vectors.json"
	config.Ontop.QueryPath = "/sparql"
	config.Ontop.TimeoutSeconds = 120
	config.Embedding.ModelID = "text-embedding-3-small"
	config.Embedding.Dimensions = 64

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal([]byte(os.ExpandEnv(string(data))), &config); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}

	if value := os.Getenv("ONTOLOGY_SERVICE_PORT"); value != "" {
		port, parseErr := strconv.Atoi(value)
		if parseErr != nil {
			return Config{}, fmt.Errorf("parse ONTOLOGY_SERVICE_PORT: %w", parseErr)
		}
		config.Port = port
	}
	if value := os.Getenv("ONTOLOGY_SERVICE_API_KEY"); value != "" {
		config.APIKey = value
	}
	if value := os.Getenv("ONTOP_BASE_URL"); value != "" {
		config.Ontop.BaseURL = value
	}
	if value := os.Getenv("ONTOLOGY_REGISTRY_STORE_PATH"); value != "" {
		config.Storage.RegistryPath = value
	}
	if value := os.Getenv("ONTOLOGY_ARTIFACT_STORE_PATH"); value != "" {
		config.Storage.ArtifactDir = value
	}
	if value := os.Getenv("ONTOLOGY_RULE_STORE_PATH"); value != "" {
		config.Storage.RuleDir = value
	}
	if value := os.Getenv("ONTOLOGY_GRAPH_STORE_PATH"); value != "" {
		config.Storage.GraphDir = value
	}
	if value := os.Getenv("ONTOLOGY_VECTOR_STORE_PATH"); value != "" {
		config.Storage.VectorPath = value
	}
	return config, nil
}

// buildOntologyService wires the ontology domain service with file-backed
// stores; external graph/vector/embedding endpoints are enabled through the
// same environment variables as the API server.
func buildOntologyService(config Config, mysqlDB *sql.DB) (*ontologyservice.Service, ontologyservice.ArtifactStore) {
	var registry ontologyservice.Registry
	if mysqlDB != nil {
		registry = ontologyrepo.NewMySQLRepository(mysqlDB)
	} else {
		registry = ontologyrepo.NewFileRepository(config.Storage.RegistryPath)
	}
	artifacts := ontologyservice.NewFileArtifactStore(config.Storage.ArtifactDir)
	var graphStore ontologyservice.GraphStore = ontologyservice.NewFileGraphStore(config.Storage.GraphDir)
	if endpoint := strings.TrimSpace(os.Getenv("ONTOLOGY_GRAPH_STORE_ENDPOINT")); endpoint != "" {
		graphStore = &ontologyservice.HTTPGraphStore{
			Endpoint: endpoint,
			Token:    strings.TrimSpace(os.Getenv("ONTOLOGY_GRAPH_STORE_TOKEN")),
			Username: strings.TrimSpace(os.Getenv("ONTOLOGY_GRAPH_STORE_USERNAME")),
			Password: os.Getenv("ONTOLOGY_GRAPH_STORE_PASSWORD"),
			Client:   &http.Client{Timeout: 120 * time.Second},
		}
	}
	var vectorStore ontologyservice.VectorStore = ontologyservice.NewFileVectorStore(config.Storage.VectorPath)
	if endpoint := strings.TrimSpace(os.Getenv("ONTOLOGY_OPENSEARCH_ENDPOINT")); endpoint != "" {
		vectorStore = &ontologyservice.OpenSearchVectorStore{
			Endpoint: endpoint,
			Token:    strings.TrimSpace(os.Getenv("ONTOLOGY_OPENSEARCH_TOKEN")),
			Username: strings.TrimSpace(os.Getenv("ONTOLOGY_OPENSEARCH_USERNAME")),
			Password: os.Getenv("ONTOLOGY_OPENSEARCH_PASSWORD"),
			Client:   &http.Client{Timeout: 120 * time.Second},
		}
	}
	var embedder ontologyservice.Embedder = ontologyservice.HashEmbedder{Dimensions: config.Embedding.Dimensions}
	if endpoint := strings.TrimSpace(os.Getenv("ONTOLOGY_EMBEDDING_ENDPOINT")); endpoint != "" {
		embedder = &ontologyservice.HTTPEmbedder{
			Endpoint: endpoint,
			APIKey:   os.Getenv("ONTOLOGY_EMBEDDING_API_KEY"),
			Model:    config.Embedding.ModelID,
			Client:   &http.Client{Timeout: 120 * time.Second},
		}
	}
	service := ontologyservice.New(
		registry, graphStore, vectorStore, embedder, artifacts,
		ontologyservice.Config{
			GraphBaseURI: config.GraphBaseURI,
			VectorIndex:  config.VectorIndex,
			IsMappedURI:  defaultEnv("ONTOLOGY_IS_MAPPED_URI", "http://ontofly.dev/vocab/ontofly#isMapped"),
		},
	)
	return service, artifacts
}

func defaultEnv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// loadDotEnv loads simple KEY=VALUE entries without overriding process-level
// environment variables. It keeps local secrets out of JSON configuration.
func loadDotEnv(path string) error {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("open dotenv: %w", err)
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			continue
		}
		if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			if unquoted, unquoteErr := strconv.Unquote(value); unquoteErr == nil {
				value = unquoted
			} else if value[0] == '\'' {
				value = value[1 : len(value)-1]
			}
		} else if commentIndex := strings.Index(value, " #"); commentIndex >= 0 {
			value = strings.TrimSpace(value[:commentIndex])
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("set dotenv key %q: %w", key, err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan dotenv: %w", err)
	}
	return nil
}
