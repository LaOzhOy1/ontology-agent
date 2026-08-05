# OntoFly / OntoAgent

This repository contains the Go orchestration backend and the dark B2B workflow editor for OntoAgent.

Project standards and architecture documents are indexed in [`docs/README.md`](docs/README.md). Model providers must follow [`docs/model-provider-guide.md`](docs/model-provider-guide.md).

## Run

```sh
make run
```

The default API key is `dev-api-key`, configured in `configs/app.json`.

```sh
curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'
```

Session memory:

```sh
curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"session_id":"session-a","input":"remember that the release is Friday"}'

curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"session_id":"session-a","input":"what did I say?"}'
```

Published single-node execution:

```sh
curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/nodes/agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'
```

Draft workflow and single-node debugging use separate routes so editor changes
can be tested without publishing them first:

```sh
curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/draft/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'

curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/draft/nodes/agent/run \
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
curl -s http://127.0.0.1:8080/agents/demo-agent/draft \
  -H 'X-API-Key: dev-api-key'

curl -s -X POST http://127.0.0.1:8080/agents/demo-agent/publish \
  -H 'X-API-Key: dev-api-key'

curl -s http://127.0.0.1:8080/agents/demo-agent/versions \
  -H 'X-API-Key: dev-api-key'
```

Skill call through the explicit demo-only local tool loop:

```sh
ONTOAGENT_DEMO_MODE=true make run

curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"what time is it now?"}'

curl -N -X POST http://127.0.0.1:8080/agents/demo-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"calculate 2*3"}'
```

Parallel fan-out/fan-in example:

```sh
ONTOAGENT_AGENT_DSL_PATH=examples/agent_parallel.json make run

curl -N -X POST http://127.0.0.1:8080/agents/parallel-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"hello"}'
```

The parallel example uses `execution.failure_strategy` in the DSL. Supported values are `fail_fast` and `best_effort`.

Execution trace:

```sh
curl -s http://127.0.0.1:8080/runs/<run_id>/trace \
  -H 'X-API-Key: dev-api-key'
```

Run logs and call-chain detail:

```sh
curl -s 'http://127.0.0.1:8080/logs/runs?agent_id=demo-agent&status=completed&page=1&page_size=20' \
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

Provider metadata is loaded from `configs/model_providers/*.yaml`. These manifests are the only source for model IDs, defaults, capabilities, parameter ranges, environment variable names, and discovery filters. The Web editor consumes `GET /model-providers` and does not maintain a second model catalog.

Localized application type, node, Skill, MCP server, and MCP tool presentation metadata is loaded from `configs/ui_catalog.json`. The Web editor consumes `GET /ui-catalog`; fixed interface copy remains in `web/i18n.js`. See `docs/development/internationalization.md` for the source-of-truth boundary and locale rules.

DeepSeek is the only enabled Provider and uses streaming Chat Completions by default. Model text fragments are forwarded as transient `text_delta` workflow SSE events, while the completed node event remains the durable full-output record. The OpenAI Responses and Anthropic Messages adapter packages remain available as inactive extension code, but without Provider manifests they are not registered, returned by `/model-providers`, or shown in the Web editor. Providers never silently fall back to mock responses.

Session memory defaults to a local JSONL file at `/tmp/ontofly-session-messages.jsonl` for development. Set `ONTOAGENT_POSTGRES_DSN` or `postgres_dsn` in `configs/app.json` to use Postgres; the API starts by creating the `session_messages` table if needed.

## Implemented Milestones

- M1: HTTP run API, API key auth, static DSL loading, single-node debug, SSE node events.
- M2: session memory with full-history replay, session messages API, file fallback, and Postgres repository.
- M3: parallel DAG scheduling with fan-out/fan-in, `max_parallel_nodes`, `fail_fast`, and `best_effort`.
- M4: Skill registry/dispatcher, bound-skill enforcement, local `current_time` and `simple_calculator` handlers, proxy handler skeleton, and local tool loop.
- M5: MCP tool integration. A client pool starts one stdio JSON-RPC MCP server per configured id, merges its tools with Skills into one tool set for the model (with an optional per-agent tool whitelist), and routes each tool call back to its source.
- M6: HITL suspend/resume. The built-in `human_handoff` skill suspends the tool loop, the run snapshot (messages + pending tool + graph progress) is persisted to disk, and `POST /runs/{run_id}/resume` continues from the snapshot under the same `run_id`. HITL on a node that can run in a parallel branch is rejected at DSL validation time.
- M7: local draft/publish/archive/rollback store and HTTP APIs. Production runtime reads the published DSL; dedicated draft debug routes read the current draft, including after HITL resume.
- M8: node-level trace persistence and `GET /runs/{run_id}/trace`, backed by the same events streamed over SSE (including `waiting_human` and ordered Agent LLM/Skill/MCP invocation details).
- M9: run-scoped structured variables and typed Code / If-Else / For nodes. Selectors are shared across node types, branch edges use deterministic `source_handle` routing, and For bodies aggregate isolated per-item outputs in input order.
- M10: run-level log aggregation and query APIs, application/status/time/node filters, and a bilingual PortAI-inspired Result / Details / Trace workbench backed by persisted node events.

### MCP tools (M5)

`configs/app.json` ships a `demo` MCP server implemented in Go (`cmd/mcpdemo`, tools: `echo`, `system_time`) so the MCP path runs with no external dependencies. Bind it on an agent node via `mcp_server_ids` (see `examples/agent_mcp.json`):

```sh
ONTOAGENT_AGENT_DSL_PATH=examples/agent_mcp.json make run

curl -N -X POST http://127.0.0.1:8080/agents/mcp-agent/run \
  -H 'X-API-Key: dev-api-key' -H 'Content-Type: application/json' \
  -d '{"input":"echo hello from mcp"}'
```

### HITL suspend/resume (M6)

```sh
ONTOAGENT_AGENT_DSL_PATH=examples/agent_hitl.json make run

# 1) Trigger a suspend. The stream ends with a waiting_human event; note the run_id.
curl -N -X POST http://127.0.0.1:8080/agents/hitl-agent/run \
  -H 'X-API-Key: dev-api-key' -H 'Content-Type: application/json' \
  -d '{"input":"please approve the delete"}'

# 2) Resume with human input (works even after restarting the process,
#    because the snapshot is persisted to snapshot_store_path).
curl -N -X POST http://127.0.0.1:8080/runs/<run_id>/resume \
  -H 'X-API-Key: dev-api-key' -H 'Content-Type: application/json' \
  -d '{"human_input":"approved"}'
```

## Web

Serve the ES-module frontend:

```sh
make web
```

Then open `http://127.0.0.1:5173`. It calls `http://127.0.0.1:8080` by default. The editor supports simplified Chinese and English and stores the selected locale in the browser. Draft edits auto-save after an 800ms debounce with hash deduplication and serialized writes; debugging and publishing wait for backend synchronization. The model configuration panel and localized capability descriptions require their backend catalogs. Debug runs expose backend errors instead of silently simulating success. See [`docs/development/draft-lifecycle.md`](docs/development/draft-lifecycle.md) for the complete lifecycle contract.

For an explicit UI-only demo fallback, set `localStorage.setItem("ontoagent.demo.mode", "true")`. Simulated runs are labeled as local, never count as a successful debug run, and cannot unlock publishing. Remove the key or set it to `"false"` for normal development.

## Verify

```sh
make check
```
