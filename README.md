# OntoFly / OntoAgent

This repository contains the Go orchestration backend and the dark B2B workflow editor for OntoAgent.

Project standards and architecture documents are indexed in [`docs/README.md`](docs/README.md). Model providers must follow [`docs/model-provider-guide.md`](docs/model-provider-guide.md).

## Run

```sh
make run
```

The default API key is `dev-api-key`, configured in `configs/app.json`.

```sh
curl -N -X POST http://127.0.0.1:8080/agents/default-data-query-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"查询蓝象智联的注册资本"}'
```

Session memory:

```sh
curl -N -X POST http://127.0.0.1:8080/agents/default-data-query-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"session_id":"session-a","input":"remember that the release is Friday"}'

curl -N -X POST http://127.0.0.1:8080/agents/default-data-query-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"session_id":"session-a","input":"what did I say?"}'
```

Published single-node execution:

```sh
curl -N -X POST http://127.0.0.1:8080/agents/default-data-query-agent/nodes/data_query/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'
```

Draft workflow and single-node debugging use separate routes so editor changes
can be tested without publishing them first:

```sh
curl -N -X POST http://127.0.0.1:8080/agents/default-data-query-agent/draft/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'

curl -N -X POST http://127.0.0.1:8080/agents/default-data-query-agent/draft/nodes/data_query/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'
```

Health check:

```sh
curl http://127.0.0.1:8080/healthz
```

Session messages:

```sh
curl -s http://127.0.0.1:8080/sessions/session-a/messages \
  -H 'X-API-Key: dev-api-key'
```

Draft and publish:

```sh
curl -s http://127.0.0.1:8080/agents/default-data-query-agent/draft \
  -H 'X-API-Key: dev-api-key'

curl -s -X POST http://127.0.0.1:8080/agents/default-data-query-agent/publish \
  -H 'X-API-Key: dev-api-key'

curl -s http://127.0.0.1:8080/agents/default-data-query-agent/versions \
  -H 'X-API-Key: dev-api-key'
```

The default Agent binds the `ontology_query` Skill bundle. Its tool loop follows
the OntoBiz question-answering boundary:

`resolve_entity → inspect_ontology → query_ontology`. The first tool performs
enterprise-name disambiguation, the second searches the Agent-bound TBox/R2RML
pair, and the third validates then executes a read-only, filtered, limited
SPARQL query through Ontop. Set the environment documented in `.env.example`.

Ontology publication is a separate trusted ingest stage. `POST /ontologies/ingest`
accepts the TBox and R2RML pair, removes every caller-supplied `isMapped`
assertion, derives trusted class markers only from `rr:class`, writes the
sanitized Turtle to a versioned named graph, embeds all named classes and
properties, and compiles a deterministic Query Capability Catalog from the
OWL/RDFS structure and R2RML bindings. The catalog normalizes terms, source
bindings, subject-template parameters, direct projections, and executable
`parentTriplesMap` join paths. It is persisted as `capabilities.json` in the
same immutable artifact version, and the registry records its counts and hash.

```sh
curl -X POST http://127.0.0.1:8080/ontologies/ingest \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  --data-binary @ontology-ingest.json

curl -s 'http://127.0.0.1:8080/ontologies?namespace=default' \
  -H 'X-API-Key: dev-api-key'

curl -s 'http://127.0.0.1:8080/ontologies/<ontology_id>/capabilities?namespace=default&version=1' \
  -H 'X-API-Key: dev-api-key'
```

The ingest request contains `namespace`, `ontology_id`, `version`, `title`,
`ontology`, and `mapping`; each artifact uses `file_name`, `media_type`,
`content`, and optional `sha256`. Local development stores the registry,
named graphs, trusted artifacts, and vectors under `/tmp`. Setting
`ONTOLOGY_GRAPH_STORE_ENDPOINT`, `ONTOLOGY_OPENSEARCH_ENDPOINT`, and
`ONTOLOGY_EMBEDDING_ENDPOINT` switches the pipeline to the Neptune Graph Store
protocol, an OpenSearch HNSW index, and an OpenAI-compatible embedding service.
IAM-protected AWS endpoints should be exposed through a SigV4-signing proxy.
Ontology versions published before the capability compiler was introduced are
not mutated in place; import them as a new version to create the compiled
catalog.

**重要文档**：

- 本体推理实现边界和扩展指南：[`docs/ontology-reasoning.md`](docs/ontology-reasoning.md)
  - 说明当前仅支持 RDFS `subClassOf` 传递闭包推理
  - 定义推理边界、性能考量和未来扩展路径
  - 必读：实现或扩展能力编译器推理逻辑前
- 本体推理实现编码指南：[`docs/ontology-reasoning-implementation.md`](docs/ontology-reasoning-implementation.md)
  - **面向工程师的实现指南**：代码模式、测试要求、常见陷阱
  - 包含完整的代码示例和测试模板
  - 必读：开始编码前
- 本体标准支持边界：[`docs/ontology-standards.md`](docs/ontology-standards.md)
  - **核心定位**：OWL 2 QL 作为查询基线，RDFS/OWL 2 RL 确定性子集用于能力推导
  - 明确支持的 RDFS/OWL 2 QL/OWL 2 RL 特性范围
  - 说明为什么不实现完整 OWL 2 RL 推理器
  - 必读：理解系统语义边界和标准对齐策略

Execution trace:

```sh
curl -s http://127.0.0.1:8080/runs/<run_id>/trace \
  -H 'X-API-Key: dev-api-key'
```

Run logs and call-chain detail:

```sh
curl -s 'http://127.0.0.1:8080/logs/runs?agent_id=default-data-query-agent&status=completed&page=1&page_size=20' \
  -H 'X-API-Key: dev-api-key'

curl -s http://127.0.0.1:8080/logs/runs/<run_id> \
  -H 'X-API-Key: dev-api-key'
```

The landing page exposes **Search logs**. Trace search remains available inside that workbench, and both views use persisted backend events; the UI does not manufacture local history. See [`docs/development/observability.md`](docs/development/observability.md) for aggregation, filter, compatibility, and sensitive-data rules.

## Configuration

`cmd/api` loads an optional root `.env`, then reads `configs/app.json`. Process-level environment variables take precedence. Supported variables include:

- `ONTOAGENT_ADDR`
- `ONTOAGENT_API_KEY`
- `ONTOAGENT_AGENT_DSL_PATH`
- `ONTOAGENT_DEFINITION_STORE_PATH`
- `ONTOAGENT_SESSION_STORE_PATH`
- `ONTOAGENT_TRACE_STORE_PATH`
- `ONTOAGENT_SNAPSHOT_STORE_PATH`
- `ONTOAGENT_MODEL_PROVIDER_PATH`
- `ONTOAGENT_UI_CATALOG_PATH`
- `ONTOAGENT_POSTGRES_DSN`
- `ONTOAGENT_DEMO_MODE` (defaults to `false`; enables explicit local simulation only for development demos)
- `DEEPSEEK_API_KEY`
- `DEEPSEEK_BASE_URL` (defaults to `https://api.deepseek.com`)
- `DEEPSEEK_MODEL`
- `LLM_PROVIDER`, `LLM_API_KEY`, `LLM_BASE_URL`, `LLM_MODEL` (used only by the provider selected in `LLM_PROVIDER`)
- `ONTOAGENT_DOTENV_PATH` (loads a shared external dotenv without copying secrets)
- `ONTOAGENT_ENTITY_MATCH_BASE_URL`, `ONTOAGENT_ENTITY_MATCH_PATH`, `ENTITY_MATCH_API_KEY`
- `ONTOP_BASE_URL`, `ONTOP_QUERY_PATH`, `ONTOP_TOKEN`, `ONTOP_USERNAME`, `ONTOP_PASSWORD`, `ONTOP_TIMEOUT_SECONDS`
- `ONTOLOGY_REGISTRY_STORE_PATH`, `ONTOLOGY_ARTIFACT_STORE_PATH`, `ONTOLOGY_GRAPH_STORE_PATH`, `ONTOLOGY_VECTOR_STORE_PATH`
- `ONTOLOGY_GRAPH_BASE_URI`, `ONTOLOGY_GRAPH_STORE_ENDPOINT`, `ONTOLOGY_GRAPH_STORE_TOKEN`, `ONTOLOGY_GRAPH_STORE_USERNAME`, `ONTOLOGY_GRAPH_STORE_PASSWORD`
- `ONTOLOGY_OPENSEARCH_ENDPOINT`, `ONTOLOGY_OPENSEARCH_TOKEN`, `ONTOLOGY_OPENSEARCH_USERNAME`, `ONTOLOGY_OPENSEARCH_PASSWORD`, `ONTOLOGY_VECTOR_INDEX`
- `ONTOLOGY_EMBEDDING_ENDPOINT`, `ONTOLOGY_EMBEDDING_API_KEY`, `ONTOLOGY_EMBEDDING_MODEL`, `ONTOLOGY_IS_MAPPED_URI`

Provider metadata is loaded from `configs/model_providers/*.yaml`. These manifests are the only source for model IDs, defaults, capabilities, parameter ranges, environment variable names, and discovery filters. The Web editor consumes `GET /model-providers` and does not maintain a second model catalog.

Localized application type, node, Skill, MCP server, and MCP tool presentation metadata is loaded from `configs/ui_catalog.json`. The Web editor consumes `GET /ui-catalog`; fixed interface copy remains in `web/i18n.js`. See `docs/development/internationalization.md` for the source-of-truth boundary and locale rules.

DeepSeek is the only enabled Provider and uses streaming Chat Completions by default. Model text fragments are forwarded as transient `text_delta` workflow SSE events, while the completed node event remains the durable full-output record. The OpenAI Responses and Anthropic Messages adapter packages remain available as inactive extension code, but without Provider manifests they are not registered, returned by `/model-providers`, or shown in the Web editor. Providers never silently fall back to mock responses.

Session memory defaults to a local JSONL file at `/tmp/ontofly-session-messages.jsonl` for development. Set `ONTOAGENT_POSTGRES_DSN` or `postgres_dsn` in `configs/app.json` to use Postgres; the API starts by creating the `session_messages` table if needed.

## Implemented Milestones

- M1: HTTP run API, API key auth, static DSL loading, single-node debug, SSE node events.
- M2: session memory with full-history replay, session messages API, file fallback, and Postgres repository.
- M3: parallel DAG scheduling with fan-out/fan-in, `max_parallel_nodes`, `fail_fast`, and `best_effort`.
- M4: Skill bundles inject reusable instructions and expose owned tools with bound-skill enforcement. The production bundle is `ontology_query` (`resolve_entity`, `inspect_ontology`, `query_ontology`).
- M5: MCP client-pool infrastructure remains available for real integrations, but no mock MCP server is registered or seeded.
- M6: HITL suspend/resume infrastructure remains available to real handlers; no mock handoff Skill is registered.
- M7: local draft/publish/archive/rollback store and HTTP APIs. Production runtime reads the published DSL; dedicated draft debug routes read the current draft, including after HITL resume.
- M8: node-level trace persistence and `GET /runs/{run_id}/trace`, backed by the same events streamed over SSE (including `waiting_human` and ordered Agent LLM/Skill/MCP invocation details).
- M9: run-scoped structured variables and typed Code / If-Else / For nodes. Selectors are shared across node types, branch edges use deterministic `source_handle` routing, and For bodies aggregate isolated per-item outputs in input order.
- M10: run-level log aggregation and query APIs, application/status/time/node filters, and a bilingual PortAI-inspired Result / Details / Trace workbench backed by persisted node events.
- M11: two-stage ontology publication with registry/version lifecycle, caller `isMapped` stripping, server-derived R2RML markers, versioned named graphs, class/property embeddings, local development stores, and Neptune/OpenSearch-compatible HTTP adapters. Agent DSLs can bind `ontology_ref` and prefer the published trusted artifacts at runtime.

## Web

Serve the ES-module frontend:

```sh
make web
```

Then open `http://127.0.0.1:5173`. It calls `http://127.0.0.1:8080` by default. The editor supports simplified Chinese and English and stores the selected locale in the browser. Draft edits auto-save after an 800ms debounce with hash deduplication and serialized writes; debugging and publishing wait for backend synchronization. The model configuration panel and localized capability descriptions require their backend catalogs. Debug runs expose backend errors instead of silently simulating success. See [`docs/development/draft-lifecycle.md`](docs/development/draft-lifecycle.md) for the complete lifecycle contract.

Creating an Agent requires two Turtle inputs: an ontology TBox and an R2RML mapping containing `rr:TriplesMap`. The Web editor reads the pair before creation and stores it as `ontology_file` and `mapping_file` in the Agent DSL. Each embedded file includes its original file name, `text/turtle` media type, content, and SHA-256 digest; each file is limited to 20 MiB.

For an explicit UI-only demo fallback, set `localStorage.setItem("ontoagent.demo.mode", "true")`. Simulated runs are labeled as local, never count as a successful debug run, and cannot unlock publishing. Remove the key or set it to `"false"` for normal development.

## Verify

```sh
make check
```
