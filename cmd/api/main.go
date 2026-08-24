// Package main starts the M1 HTTP API server.
package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	adminhandler "ontofly/internal/admin/handler"
	adminrepo "ontofly/internal/admin/repo"
	adminservice "ontofly/internal/admin/service"
	"ontofly/internal/agentbuilder"
	agentdslhandler "ontofly/internal/agentdsl/handler"
	agentdslrepo "ontofly/internal/agentdsl/repo"
	agentdslservice "ontofly/internal/agentdsl/service"
	agentrunrepo "ontofly/internal/agentrun/repo"
	agentrunservice "ontofly/internal/agentrun/service"
	"ontofly/internal/auth"
	builderhandler "ontofly/internal/builder/handler"
	builderrepo "ontofly/internal/builder/repo"
	builderservice "ontofly/internal/builder/service"
	chathandler "ontofly/internal/chat/handler"
	chatrepo "ontofly/internal/chat/repo"
	chatservice "ontofly/internal/chat/service"
	chatvarrepo "ontofly/internal/chatvar/repo"
	chatvarservice "ontofly/internal/chatvar/service"
	"ontofly/internal/fundary"
	healthhandler "ontofly/internal/health"
	"ontofly/internal/httpapi"
	"ontofly/internal/mcpserver"
	appmetrics "ontofly/internal/metrics"
	"ontofly/internal/modelprovider"
	anthropicprovider "ontofly/internal/modelprovider/anthropic"
	deepseekprovider "ontofly/internal/modelprovider/deepseek"
	openaiprovider "ontofly/internal/modelprovider/openai"
	observabilityhandler "ontofly/internal/observability/handler"
	observabilityrepo "ontofly/internal/observability/repo"
	observabilityservice "ontofly/internal/observability/service"
	ontologyproxy "ontofly/internal/ontology/proxy"
	ontologyrepo "ontofly/internal/ontology/repo"
	ontologyservice "ontofly/internal/ontology/service"
	"ontofly/internal/quota"
	"ontofly/internal/registration"
	rulerepo "ontofly/internal/rule/repo"
	sessionhandler "ontofly/internal/session/handler"
	sessionrepo "ontofly/internal/session/repo"
	sessionservice "ontofly/internal/session/service"
	skillhandler "ontofly/internal/skill/handler"
	skillservice "ontofly/internal/skill/service"
	"ontofly/internal/uicatalog"
	workflowhandler "ontofly/internal/workflow/handler"
	workflowservice "ontofly/internal/workflow/service"
	"ontofly/pkg/logger"
	"ontofly/pkg/mysql"
	"ontofly/pkg/postgres"
)

// AlitaSense application identity constants are fixed in source per the
// platform contract.
const (
	alitaSenseApplicationCode = "ontofly"
	alitaSenseDisplayName     = "OntoFly"
)

// alitaSenseManagerOrigin returns the configured Manager origin, deriving it
// from the SSO endpoint when it is not set explicitly.
func alitaSenseManagerOrigin(config Config) string {
	if config.AlitaSenseManagerOrigin != "" {
		return config.AlitaSenseManagerOrigin
	}
	if parsed, err := url.Parse(config.AlitaSenseSSOEndpoint); err == nil && parsed.Host != "" {
		return parsed.Scheme + "://" + parsed.Host
	}
	return ""
}

// Config contains process startup settings.
type Config struct {
	Addr                        string                            `json:"addr"`
	APIKey                      string                            `json:"api_key"`
	AgentDSLPath                string                            `json:"agent_dsl_path"`
	DefinitionStorePath         string                            `json:"definition_store_path"`
	SessionStorePath            string                            `json:"session_store_path"`
	ChatVarStorePath            string                            `json:"chat_var_store_path"`
	TraceStorePath              string                            `json:"trace_store_path"`
	SnapshotStorePath           string                            `json:"snapshot_store_path"`
	PostgresDSN                 string                            `json:"postgres_dsn"`
	MySQLDSN                    string                            `json:"mysql_dsn"`
	MaxParallelNodes            int                               `json:"max_parallel_nodes"`
	MCPServers                  []agentrunservice.MCPServerConfig `json:"mcp_servers"`
	SeedDSLExtraPaths           []string                          `json:"seed_dsl_paths"`
	ModelProviderPath           string                            `json:"model_provider_path"`
	UICatalogPath               string                            `json:"ui_catalog_path"`
	DemoMode                    bool                              `json:"demo_mode"`
	OntologyRegistryStorePath   string                            `json:"ontology_registry_store_path"`
	OntologyArtifactStorePath   string                            `json:"ontology_artifact_store_path"`
	OntologyGraphStorePath      string                            `json:"ontology_graph_store_path"`
	OntologyVectorStorePath     string                            `json:"ontology_vector_store_path"`
	OntologyGraphBaseURI        string                            `json:"ontology_graph_base_uri"`
	OntologyVectorIndex         string                            `json:"ontology_vector_index"`
	OntologyEmbeddingDimensions int                               `json:"ontology_embedding_dimensions"`
	RuleStorePath               string                            `json:"rule_store_path"`
	OntologyServiceBaseURL      string                            `json:"ontology_service_base_url"`
	OntologyServiceAPIKey       string                            `json:"ontology_service_api_key"`
	OntologyServiceTimeoutMS    int                               `json:"ontology_service_timeout_ms"`
	FundaryGRPCAddress          string                            `json:"fundary_grpc_address"`
	AlitaSenseEnabled           bool                              `json:"alitasense_enabled"`
	AlitaSenseSSOEndpoint       string                            `json:"alitasense_sso_endpoint"`
	AlitaSenseUpstreamOrigin    string                            `json:"alitasense_upstream_origin"`
	AlitaSenseManagerOrigin     string                            `json:"alitasense_manager_origin"`
	AlitaSenseSpecRevision      uint64                            `json:"alitasense_spec_revision"`
}

// SeedDSLPaths returns the DSL files used to seed the store on first run. The
// primary AgentDSLPath comes first so it remains the runtime default, followed
// by any explicitly configured additional seed definitions.
func (c Config) SeedDSLPaths() []string {
	paths := []string{c.AgentDSLPath}
	paths = append(paths, c.SeedDSLExtraPaths...)
	return paths
}

func main() {
	ctx := context.Background()
	log := logger.New()
	if err := loadDotEnv(".env"); err != nil {
		log.Error(ctx, "load .env failed", "error", err)
		os.Exit(1)
	}
	if externalDotEnv := strings.TrimSpace(os.Getenv("ONTOAGENT_DOTENV_PATH")); externalDotEnv != "" {
		if err := loadDotEnv(externalDotEnv); err != nil {
			log.Error(ctx, "load external .env failed", "path", externalDotEnv, "error", err)
			os.Exit(1)
		}
	}

	config, err := loadConfig("configs/app.json")
	if err != nil {
		log.Error(ctx, "load config failed", "error", err)
		os.Exit(1)
	}
	quotaLimits, err := quota.LoadFromEnv()
	if err != nil {
		log.Error(ctx, "load quota limits failed", "error", err)
		os.Exit(1)
	}
	manifests, err := modelprovider.LoadManifests(config.ModelProviderPath)
	if err != nil {
		log.Error(ctx, "load model provider manifests failed", "error", err)
		os.Exit(1)
	}
	providerRegistry, err := buildModelProviderRegistry(manifests, config.DemoMode)
	if err != nil {
		log.Error(ctx, "build model provider registry failed", "error", err)
		os.Exit(1)
	}
	uiCatalog, err := uicatalog.Load(config.UICatalogPath)
	if err != nil {
		log.Error(ctx, "load ui catalog failed", "error", err)
		os.Exit(1)
	}

	var dslRepo agentdslservice.DefinitionRepository
	var mysqlDB *sql.DB
	if config.MySQLDSN != "" {
		var err error
		mysqlDB, err = mysql.Open(ctx, config.MySQLDSN)
		if err != nil {
			log.Error(ctx, "open mysql failed", "error", err)
			os.Exit(1)
		}
		mysqlDSLRepo := agentdslrepo.NewMySQLRepository(mysqlDB, config.SeedDSLPaths()...)
		if err := mysqlDSLRepo.Migrate(ctx); err != nil {
			log.Error(ctx, "migrate agent definition store (mysql) failed", "error", err)
			os.Exit(1)
		}
		dslRepo = mysqlDSLRepo
	} else {
		if config.AlitaSenseEnabled {
			log.Error(ctx, "mysql is required when alitasense is enabled")
			os.Exit(1)
		}
		fileRepo := agentdslrepo.NewStoreRepository(config.DefinitionStorePath, config.SeedDSLPaths()...)
		if err := fileRepo.Migrate(ctx); err != nil {
			log.Error(ctx, "migrate agent definition store failed", "error", err)
			os.Exit(1)
		}
		dslRepo = fileRepo
	}
	dslService := agentdslservice.New(dslRepo, providerRegistry)
	var sessionRepo sessionservice.MessageRepository
	if mysqlDB != nil {
		sessionRepo = sessionrepo.NewMySQLRepository(mysqlDB)
		log.Info(ctx, "using mysql tenant session repository")
	} else {
		sessionRepo, err = buildSessionRepository(ctx, config, log)
		if err != nil {
			log.Error(ctx, "build session repository failed", "error", err)
			os.Exit(1)
		}
	}
	sessionService := sessionservice.New(sessionRepo)
	var chatVarRepo chatvarservice.Repository
	if mysqlDB != nil {
		chatVarRepo = chatvarrepo.NewMySQLRepository(mysqlDB)
		log.Info(ctx, "using mysql tenant chat variable repository")
	} else {
		chatVarRepo, err = buildChatVarRepository(ctx, config, log)
		if err != nil {
			log.Error(ctx, "build chat variable repository failed", "error", err)
			return
		}
	}
	chatVarService := chatvarservice.New(chatVarRepo)
	var traceRepo observabilityservice.TraceRepository
	if mysqlDB != nil {
		traceRepo = observabilityrepo.NewMySQLRepository(mysqlDB)
		log.Info(ctx, "using mysql tenant trace repository")
	} else {
		traceRepo = observabilityrepo.NewFileRepository(config.TraceStorePath)
	}
	traceService := observabilityservice.New(traceRepo)
	skillService := skillservice.NewStrictOntologySkills(skillservice.OntologyToolConfigFromEnv())
	if err := uiCatalog.ValidateBindings(skillService.IDs(), mcpServerIDs(config.MCPServers)); err != nil {
		log.Error(ctx, "validate ui catalog bindings failed", "error", err)
		os.Exit(1)
	}
	mcpPool := agentrunservice.NewMCPPool(config.MCPServers)
	defer func() {
		if err := mcpPool.Close(); err != nil {
			log.Error(ctx, "close mcp pool failed", "error", err)
		}
	}()
	deepseekAdapter, ok := providerRegistry.Get("deepseek")
	if !ok {
		log.Error(ctx, "deepseek provider is required")
		os.Exit(1)
	}
	agentService := agentrunservice.NewWithProvider(
		"deepseek",
		deepseekAdapter,
		sessionService,
		skillService,
	).WithMCPTools(mcpPool)
	for _, provider := range providerRegistry.Providers() {
		agentService.WithAdapter(provider.ID(), provider)
	}
	ontologyService, ontologyArtifacts := buildOntologyService(config, mysqlDB)
	dslService.WithOntologyValidator(agentdslservice.NewOntologyRegistryValidator(ontologyService))
	var ruleRepo rulerepo.Repository
	if mysqlDB != nil {
		ruleRepo = rulerepo.NewMySQLRepository(mysqlDB)
	} else {
		ruleRepo = rulerepo.NewFileRepository(config.RuleStorePath)
	}
	var snapshotRepo workflowservice.SnapshotStore
	if mysqlDB != nil {
		snapshotRepo = agentrunrepo.NewSnapshotMySQLRepository(mysqlDB).WithLimits(quotaLimits)
	} else {
		snapshotRepo = agentrunrepo.NewSnapshotFileRepository(config.SnapshotStorePath)
	}
	workflowService := workflowservice.NewWithConfig(
		dslService,
		agentService,
		log,
		config.MaxParallelNodes,
		traceService,
	).WithSnapshotStore(snapshotRepo).WithChatVariableStore(chatVarService).WithOntologyArtifacts(ontologyService).WithSkillDispatcher(skillService).WithRuleRepository(ruleRepo)
	if config.FundaryGRPCAddress != "" {
		fundaryClient, err := fundary.New(config.FundaryGRPCAddress)
		if err != nil {
			log.Error(ctx, "build Fundary gRPC client failed", "error", err)
			os.Exit(1)
		}
		defer func() {
			if err := fundaryClient.Close(); err != nil {
				log.Error(ctx, "close Fundary gRPC client failed", "error", err)
			}
		}()
		workflowService.WithFundaryCatalogs(fundaryClient)
	}
	// In AlitaSense mode the outer JWT middleware authenticates requests;
	// per-handler X-API-Key checks are disabled by passing an empty key.
	handlerAPIKey := config.APIKey
	if config.AlitaSenseEnabled {
		handlerAPIKey = ""
	}
	var chatHandler *chathandler.Handler
	var builderHandler *builderhandler.Handler
	var adminHandler *adminhandler.Handler
	if mysqlDB != nil {
		chatRepository := chatrepo.NewMySQLRepository(mysqlDB).WithLimits(quotaLimits)
		if recovered, err := chatRepository.RecoverStaleRuns(ctx, time.Now().UTC().Add(-5*time.Minute)); err != nil {
			log.Error(ctx, "recover stale Chat Runs failed", "error", err)
			os.Exit(1)
		} else if recovered > 0 {
			appmetrics.AddStaleRecoveries(recovered)
			log.Info(ctx, "recovered stale Chat Runs", "count", recovered)
		}
		go runChatRecovery(ctx, chatRepository, log)
		chatHandler = chathandler.New(chatservice.New(chatRepository, workflowService), handlerAPIKey)
		builderRepository := builderrepo.NewMySQLRepository(mysqlDB).WithLimits(quotaLimits)
		if recovered, err := builderRepository.RecoverStaleRuns(ctx, time.Now().UTC().Add(-5*time.Minute)); err != nil {
			log.Error(ctx, "recover stale Builder Runs failed", "error", err)
			os.Exit(1)
		} else if recovered > 0 {
			appmetrics.AddStaleRecoveries(recovered)
			log.Info(ctx, "recovered stale Builder Runs", "count", recovered)
		}
		go runBuilderRecovery(ctx, builderRepository, log)
		builderHandler = builderhandler.New(builderservice.New(builderRepository, workflowService), handlerAPIKey)
		adminHandler = adminhandler.New(
			adminservice.New(adminrepo.NewMySQLRepository(mysqlDB)),
			handlerAPIKey,
		)
	}
	workflowHandler := workflowhandler.New(workflowService, handlerAPIKey)
	resumeHandler := workflowhandler.NewResumeHandler(workflowService, handlerAPIKey)
	agentDSLHandler := agentdslhandler.New(dslService, handlerAPIKey)
	sessionHandler := sessionhandler.New(sessionService, handlerAPIKey)
	traceHandler := observabilityhandler.New(traceService, handlerAPIKey)
	modelHandler := modelprovider.NewModelHandler(handlerAPIKey, providerRegistry)
	uiCatalogHandler := uicatalog.NewHandler(handlerAPIKey, uiCatalog)
	skillDebugHandler := skillhandler.New(skillService, handlerAPIKey, mcpPool)
	builderMCPHandler := mcpserver.New(handlerAPIKey, agentbuilder.Tools(dslService, uiCatalog, agentbuilder.Dependencies{
		Ontologies: ontologyService,
		Rules:      ruleRepo,
	})...)
	ontologyProxy, err := ontologyproxy.New(ontologyproxy.Config{
		BaseURL:        config.OntologyServiceBaseURL,
		APIKey:         config.OntologyServiceAPIKey,
		Timeout:        time.Duration(config.OntologyServiceTimeoutMS) * time.Millisecond,
		AllowAnonymous: !config.AlitaSenseEnabled,
	})
	if err != nil {
		log.Error(ctx, "build ontology service proxy failed", "error", err)
		os.Exit(1)
	}
	healthHandler := healthhandler.New(ontologyArtifacts)

	mux := http.NewServeMux()
	metricsHandler := appmetrics.NewHandler(mysqlDB)
	mux.Handle("/health", healthHandler)
	mux.Handle("/health/", healthHandler)
	mux.Handle("/metrics", metricsHandler)
	mux.Handle("/model-providers", modelHandler)
	mux.Handle("/ui-catalog", uiCatalogHandler)
	mux.Handle("/tools/debug", skillDebugHandler)
	mux.Handle("/_internal/builder-mcp", builderMCPHandler)
	mux.Handle("/api/ontologies", ontologyProxy)
	mux.Handle("/api/ontologies/", ontologyProxy)
	mux.Handle("/api/rules", ontologyProxy)
	mux.Handle("/api/rules/", ontologyProxy)
	mux.Handle("/agents", agentDSLHandler) // GET /agents lists the space's agents.
	mux.Handle("/agents/", routeAgentRequests(workflowHandler, agentDSLHandler))
	mux.HandleFunc("/platform/system-agents/", agentDSLHandler.ServePlatformHTTP)
	if config.AlitaSenseEnabled {
		mux.HandleFunc("/sessions/", func(w http.ResponseWriter, r *http.Request) {
			httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
		})
	} else {
		mux.Handle("/sessions/", sessionHandler)
	}
	if config.AlitaSenseEnabled {
		mux.Handle("/runs/", traceHandler)
	} else {
		mux.Handle("/runs/", routeRunRequests(resumeHandler, traceHandler))
	}
	mux.Handle("/logs/runs", traceHandler)
	mux.Handle("/logs/runs/", traceHandler)
	if chatHandler != nil {
		mux.Handle("/chats", chatHandler)
		mux.Handle("/chats/", chatHandler)
	}
	if builderHandler != nil {
		mux.Handle("/builder/threads", builderHandler)
		mux.Handle("/builder/threads/", builderHandler)
	}
	if adminHandler != nil {
		mux.Handle("/admin/", adminHandler)
	}
	mux.Handle("/", workflowHandler)

	// rootHandler is the outermost handler; in AlitaSense mode it exposes the
	// platform health endpoint without JWT and protects everything else with
	// the JWT middleware.
	var rootHandler http.Handler = mux
	if config.AlitaSenseEnabled {
		// The health endpoint must be reachable before registration, so it
		// is registered on the outer mux ahead of the JWT-protected routes.
		outer := http.NewServeMux()
		outer.HandleFunc(registration.HealthPath, registration.HealthHandler)
		outer.Handle("/metrics", metricsHandler)
		outer.Handle("/", auth.JWTMiddleware(config.AlitaSenseSSOEndpoint, alitaSenseApplicationCode)(mux))
		rootHandler = outer

		registrar := registration.NewRegistrar(registration.Config{
			ManagerOrigin:   alitaSenseManagerOrigin(config),
			ApplicationCode: alitaSenseApplicationCode,
			DisplayName:     alitaSenseDisplayName,
			UpstreamOrigin:  config.AlitaSenseUpstreamOrigin,
			SpecRevision:    config.AlitaSenseSpecRevision,
		}, log)
		// Registration runs in the background and never blocks startup.
		go func() {
			if err := registrar.Register(ctx); err != nil {
				log.Error(ctx, "alitasense registration stopped", "error", err)
			}
		}()
	}
	rootHandler = httpapi.RequestIDMiddleware(rootHandler)

	server := &http.Server{
		Addr:              config.Addr,
		Handler:           rootHandler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Info(ctx, "starting api server", "addr", config.Addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error(ctx, "api server failed", "error", err)
		os.Exit(1)
	}
}

func runChatRecovery(ctx context.Context, repository *chatrepo.MySQLRepository, log *logger.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			recovered, err := repository.RecoverStaleRuns(ctx, time.Now().UTC().Add(-5*time.Minute))
			if err != nil {
				log.Error(ctx, "periodic stale Chat Run recovery failed", "error", err)
			} else if recovered > 0 {
				appmetrics.AddStaleRecoveries(recovered)
				log.Info(ctx, "recovered stale Chat Runs", "count", recovered)
			}
		case <-ctx.Done():
			return
		}
	}
}

func runBuilderRecovery(ctx context.Context, repository *builderrepo.MySQLRepository, log *logger.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			recovered, err := repository.RecoverStaleRuns(ctx, time.Now().UTC().Add(-5*time.Minute))
			if err != nil {
				log.Error(ctx, "periodic stale Builder Run recovery failed", "error", err)
			} else if recovered > 0 {
				appmetrics.AddStaleRecoveries(recovered)
				log.Info(ctx, "recovered stale Builder Runs", "count", recovered)
			}
		case <-ctx.Done():
			return
		}
	}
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

func loadConfig(path string) (Config, error) {
	config := Config{
		Addr:                        ":8080",
		APIKey:                      "dev-api-key",
		AgentDSLPath:                "examples/default_data_query_agent.json",
		DefinitionStorePath:         "/tmp/ontofly-agent-definitions.json",
		SessionStorePath:            "/tmp/ontofly-session-messages.jsonl",
		ChatVarStorePath:            "/tmp/ontofly-chat-variables.jsonl",
		TraceStorePath:              "/tmp/ontofly-trace-events.jsonl",
		SnapshotStorePath:           "/tmp/ontofly-run-snapshots.json",
		PostgresDSN:                 "",
		MaxParallelNodes:            4,
		ModelProviderPath:           "configs/model_providers",
		UICatalogPath:               "configs/ui_catalog.json",
		OntologyRegistryStorePath:   "/tmp/ontofly-ontology-registry.json",
		OntologyArtifactStorePath:   "/tmp/ontofly-ontology-artifacts",
		OntologyGraphStorePath:      "/tmp/ontofly-ontology-graphs",
		OntologyVectorStorePath:     "/tmp/ontofly-ontology-vectors.json",
		OntologyGraphBaseURI:        "http://ontofly.dev/graphs",
		OntologyVectorIndex:         "ontofly-ontology-embeddings",
		OntologyEmbeddingDimensions: 64,
		RuleStorePath:               "/tmp/ontofly-rules",
		OntologyServiceBaseURL:      "http://localhost:8081",
		OntologyServiceAPIKey:       "ontology-dev-key",
		OntologyServiceTimeoutMS:    30000,
		AlitaSenseSpecRevision:      1,
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if value := os.Getenv("ONTOAGENT_ADDR"); value != "" {
		config.Addr = value
	}
	if value := os.Getenv("ONTOAGENT_API_KEY"); value != "" {
		config.APIKey = value
	}
	if value := os.Getenv("ONTOAGENT_AGENT_DSL_PATH"); value != "" {
		config.AgentDSLPath = value
	}
	if value := os.Getenv("ONTOAGENT_DEFINITION_STORE_PATH"); value != "" {
		config.DefinitionStorePath = value
	}
	if value := os.Getenv("ONTOAGENT_SESSION_STORE_PATH"); value != "" {
		config.SessionStorePath = value
	}
	if value := os.Getenv("ONTOAGENT_TRACE_STORE_PATH"); value != "" {
		config.TraceStorePath = value
	}
	if value := os.Getenv("ONTOAGENT_SNAPSHOT_STORE_PATH"); value != "" {
		config.SnapshotStorePath = value
	}
	if value := os.Getenv("ONTOAGENT_MODEL_PROVIDER_PATH"); value != "" {
		config.ModelProviderPath = value
	}
	if value := os.Getenv("ONTOAGENT_UI_CATALOG_PATH"); value != "" {
		config.UICatalogPath = value
	}
	if value := os.Getenv("ONTOAGENT_POSTGRES_DSN"); value != "" {
		config.PostgresDSN = value
	}
	if value := os.Getenv("ONTOAGENT_MYSQL_DSN"); value != "" {
		config.MySQLDSN = value
	}
	if value := os.Getenv("ONTOLOGY_REGISTRY_STORE_PATH"); value != "" {
		config.OntologyRegistryStorePath = value
	}
	if value := os.Getenv("ONTOLOGY_ARTIFACT_STORE_PATH"); value != "" {
		config.OntologyArtifactStorePath = value
	}
	if value := os.Getenv("ONTOLOGY_GRAPH_STORE_PATH"); value != "" {
		config.OntologyGraphStorePath = value
	}
	if value := os.Getenv("ONTOLOGY_VECTOR_STORE_PATH"); value != "" {
		config.OntologyVectorStorePath = value
	}
	if value := os.Getenv("ONTOLOGY_GRAPH_BASE_URI"); value != "" {
		config.OntologyGraphBaseURI = value
	}
	if value := os.Getenv("ONTOLOGY_VECTOR_INDEX"); value != "" {
		config.OntologyVectorIndex = value
	}
	if value := os.Getenv("ONTOLOGY_RULE_STORE_PATH"); value != "" {
		config.RuleStorePath = value
	}
	if value := os.Getenv("ONTOLOGY_SERVICE_BASE_URL"); value != "" {
		config.OntologyServiceBaseURL = value
	}
	if value := os.Getenv("ONTOLOGY_SERVICE_API_KEY"); value != "" {
		config.OntologyServiceAPIKey = value
	}
	if value := os.Getenv("ONTOLOGY_SERVICE_TIMEOUT_MS"); value != "" {
		timeoutMS, parseErr := strconv.Atoi(value)
		if parseErr != nil || timeoutMS <= 0 {
			return Config{}, fmt.Errorf("parse ONTOLOGY_SERVICE_TIMEOUT_MS: must be a positive integer")
		}
		config.OntologyServiceTimeoutMS = timeoutMS
	}
	if value := strings.TrimSpace(os.Getenv("FUNDARY_GRPC_ADDRESS")); value != "" {
		config.FundaryGRPCAddress = value
	}
	if value := os.Getenv("ONTOAGENT_DEMO_MODE"); value != "" {
		demoMode, parseErr := strconv.ParseBool(value)
		if parseErr != nil {
			return Config{}, fmt.Errorf("parse ONTOAGENT_DEMO_MODE: %w", parseErr)
		}
		config.DemoMode = demoMode
	}
	if value := os.Getenv("ALITASENSE_ENABLED"); value != "" {
		enabled, parseErr := strconv.ParseBool(value)
		if parseErr != nil {
			return Config{}, fmt.Errorf("parse ALITASENSE_ENABLED: %w", parseErr)
		}
		config.AlitaSenseEnabled = enabled
	}
	if value := os.Getenv("ALITASENSE_SSO_ENDPOINT"); value != "" {
		config.AlitaSenseSSOEndpoint = value
	}
	if value := os.Getenv("ALITASENSE_UPSTREAM_ORIGIN"); value != "" {
		config.AlitaSenseUpstreamOrigin = value
	}
	if value := os.Getenv("ALITASENSE_MANAGER_ORIGIN"); value != "" {
		config.AlitaSenseManagerOrigin = value
	}
	if value := os.Getenv("ALITASENSE_SPEC_REVISION"); value != "" {
		revision, parseErr := strconv.ParseUint(value, 10, 64)
		if parseErr != nil {
			return Config{}, fmt.Errorf("parse ALITASENSE_SPEC_REVISION: %w", parseErr)
		}
		config.AlitaSenseSpecRevision = revision
	}
	return config, nil
}

func buildOntologyService(config Config, mysqlDB *sql.DB) (*ontologyservice.Service, ontologyservice.ArtifactStore) {
	var registry ontologyservice.Registry
	if mysqlDB != nil {
		registry = ontologyrepo.NewMySQLRepository(mysqlDB)
	} else {
		registry = ontologyrepo.NewFileRepository(config.OntologyRegistryStorePath)
	}
	artifacts := ontologyservice.NewFileArtifactStore(config.OntologyArtifactStorePath)
	var graphStore ontologyservice.GraphStore = ontologyservice.NewFileGraphStore(config.OntologyGraphStorePath)
	if endpoint := strings.TrimSpace(os.Getenv("ONTOLOGY_GRAPH_STORE_ENDPOINT")); endpoint != "" {
		graphStore = &ontologyservice.HTTPGraphStore{
			Endpoint: endpoint,
			Token:    strings.TrimSpace(os.Getenv("ONTOLOGY_GRAPH_STORE_TOKEN")),
			Username: strings.TrimSpace(os.Getenv("ONTOLOGY_GRAPH_STORE_USERNAME")),
			Password: os.Getenv("ONTOLOGY_GRAPH_STORE_PASSWORD"),
			Client:   &http.Client{Timeout: 120 * time.Second},
		}
	}
	var vectorStore ontologyservice.VectorStore = ontologyservice.NewFileVectorStore(config.OntologyVectorStorePath)
	if endpoint := strings.TrimSpace(os.Getenv("ONTOLOGY_OPENSEARCH_ENDPOINT")); endpoint != "" {
		vectorStore = &ontologyservice.OpenSearchVectorStore{
			Endpoint: endpoint,
			Token:    strings.TrimSpace(os.Getenv("ONTOLOGY_OPENSEARCH_TOKEN")),
			Username: strings.TrimSpace(os.Getenv("ONTOLOGY_OPENSEARCH_USERNAME")),
			Password: os.Getenv("ONTOLOGY_OPENSEARCH_PASSWORD"),
			Client:   &http.Client{Timeout: 120 * time.Second},
		}
	}
	var embedder ontologyservice.Embedder = ontologyservice.HashEmbedder{Dimensions: config.OntologyEmbeddingDimensions}
	if endpoint := strings.TrimSpace(os.Getenv("ONTOLOGY_EMBEDDING_ENDPOINT")); endpoint != "" {
		embedder = &ontologyservice.HTTPEmbedder{
			Endpoint: endpoint,
			APIKey:   os.Getenv("ONTOLOGY_EMBEDDING_API_KEY"),
			Model:    defaultEnv("ONTOLOGY_EMBEDDING_MODEL", "text-embedding-3-small"),
			Client:   &http.Client{Timeout: 120 * time.Second},
		}
	}
	service := ontologyservice.New(
		registry, graphStore, vectorStore, embedder, artifacts,
		ontologyservice.Config{
			GraphBaseURI: config.OntologyGraphBaseURI,
			VectorIndex:  config.OntologyVectorIndex,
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

func buildModelProviderRegistry(manifests []modelprovider.Manifest, demoMode bool) (*modelprovider.Registry, error) {
	registry := modelprovider.NewRegistry()
	for _, manifest := range manifests {
		var provider modelprovider.Provider
		var err error
		switch manifest.Adapter {
		case "messages":
			provider, err = anthropicprovider.New(
				manifest,
				&http.Client{Timeout: 30 * time.Second},
				anthropicprovider.WithLocalFallback(demoMode),
			)
		case "responses":
			provider, err = openaiprovider.New(manifest, &http.Client{Timeout: 60 * time.Second})
		case "chat_completions":
			provider, err = deepseekprovider.New(manifest, deepseekprovider.NewHTTPClient())
		default:
			return nil, fmt.Errorf("provider %q uses unsupported adapter %q", manifest.ID, manifest.Adapter)
		}
		if err != nil {
			return nil, fmt.Errorf("create provider %q: %w", manifest.ID, err)
		}
		if err := registry.Register(provider); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

func mcpServerIDs(servers []agentrunservice.MCPServerConfig) []string {
	result := make([]string, 0, len(servers))
	for _, server := range servers {
		result = append(result, server.ID)
	}
	return result
}

// routeRunRequests dispatches POST /runs/{id}/resume to the resume handler and
// GET /runs/{id}/trace to the trace handler.
func routeRunRequests(resumeHandler http.Handler, traceHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if workflowhandler.ResumePath(r.URL.Path) {
			resumeHandler.ServeHTTP(w, r)
			return
		}
		traceHandler.ServeHTTP(w, r)
	})
}

func routeAgentRequests(workflowHandler http.Handler, agentDSLHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/run") || strings.Contains(r.URL.Path, "/nodes/") {
			workflowHandler.ServeHTTP(w, r)
			return
		}
		agentDSLHandler.ServeHTTP(w, r)
	})
}

func buildSessionRepository(
	ctx context.Context,
	config Config,
	log *logger.Logger,
) (sessionservice.MessageRepository, error) {
	if config.PostgresDSN == "" {
		log.Info(ctx, "using file session repository", "path", config.SessionStorePath)
		return sessionrepo.NewFileRepository(config.SessionStorePath), nil
	}

	db, err := postgres.Open(ctx, config.PostgresDSN)
	if err != nil {
		return nil, err
	}
	repo := sessionrepo.NewPostgresRepository(db)
	if err := repo.Migrate(ctx); err != nil {
		closeErr := db.Close()
		if closeErr != nil {
			_ = closeErr
		}
		return nil, err
	}
	log.Info(ctx, "using postgres session repository")
	return repo, nil
}

func buildChatVarRepository(
	ctx context.Context,
	config Config,
	log *logger.Logger,
) (chatvarservice.Repository, error) {
	if config.PostgresDSN == "" {
		log.Info(ctx, "using file chat variable repository", "path", config.ChatVarStorePath)
		return chatvarrepo.NewFileRepository(config.ChatVarStorePath), nil
	}

	db, err := postgres.Open(ctx, config.PostgresDSN)
	if err != nil {
		return nil, err
	}
	repo := chatvarrepo.NewPostgresRepository(db)
	if err := repo.Migrate(ctx); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			_ = closeErr
		}
		return nil, err
	}
	log.Info(ctx, "using postgres chat variable repository")
	return repo, nil
}
