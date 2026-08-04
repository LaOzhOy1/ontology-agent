# OntoAgent Parallel Implementation Plan

This plan turns the handoff documents into implementation tracks that can run in parallel without creating conflicting ownership.

## Track 0: Shared Contracts

Owner: backend lead, reviewed by frontend lead.

Deliverables:
- Agent DSL JSON shape for `trigger`, `agent`, and `end` nodes.
- SSE run event shape shared by backend runtime and frontend debug panel.
- Model configuration schema shape exposed by each model adapter.

Rules:
- Contract changes happen before feature code that consumes them.
- The first implementation only supports `trigger`, `agent`, and `end`.
- Historical business-specific node types stay out of product code.

## Track 1: Backend Engine

Order:
1. M1 execution kernel: static DSL loading, linear DAG execution, single-node debug, SSE event stream, API key authentication.
2. M2 session memory: persisted message history and replay into model calls.
3. M3 parallel scheduling: fan-out/fan-in, branch isolation, fail-fast and best-effort policies.
4. M4 skill layer: registry, dispatcher, local handlers, proxy handler interface.
5. M5 MCP integration: client pool, tool discovery, whitelist filtering.
6. M6 HITL: waiting state, snapshot persistence, resume API, validation that blocks HITL inside parallel branches.
7. M7 draft/publish DSL: can start after M1 contracts are stable, but final validation should run after M6 fields exist.
8. M8 observability: persists the same runtime event stream used by SSE.

Parallel windows:
- M7 can be developed beside M4/M5/M6 after the M1 DSL contract exists.
- M8 DTO/API shape can be drafted during M3, but persistence should be wired after node events are stable.

## Track 2: Frontend App

Order:
1. F1 canvas skeleton: three node types, config panel, explicit draft save with hash dedupe.
2. F2 debug run: consume M1 SSE first, then enrich with M8 persisted trace.
3. F3 skill and MCP binding UI: starts after M4/M5 publish binding formats.
4. F4 HITL UI: starts after M6 resume API and waiting event format are stable.

Parallel windows:
- F1 can run beside backend M1 using the shared DSL draft.
- F2 visual states can be built with local simulated events while backend SSE is still stabilizing.
- F3 component shell can be built early, but field names must wait for M4/M5 contracts.

## Current Sprint

Scope:
- Backend M1 runnable skeleton.
- Frontend F1 plus basic F2 debug visualization.
- Shared DSL/SSE fields aligned by examples and README notes.

Out of scope:
- Real database persistence.
- Session memory.
- Parallel branches.
- Skill/MCP/HITL.
- Production authentication and deployment.

Acceptance:
- `go test ./...` passes.
- Backend starts locally and serves `GET /healthz`.
- `POST /agents/demo/run` streams structured node events.
- `POST /agents/demo/nodes/agent_1/run` executes one node.
- `web/index.html` opens without a build step.
- Frontend can save a draft only when content changes.
- Frontend debug timeline updates from backend SSE; local fallback events require an explicit Demo mode and never count as a successful debug run.
