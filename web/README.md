# OntoAgent Web Skeleton

This is the first-stage static web application skeleton for the OntoAgent workflow editor.

## Run

Serve the ES modules through HTTP:

```sh
make web
```

Open `http://127.0.0.1:5173`. No install or build step is required.

## Structure

Runtime modules:

- `app.js`: view composition and DOM events;
- `api.js`: JSON/SSE API transport;
- `model-providers.js`: manifest-backed model form fields;
- `run-events.js`: trace event normalization;
- `run-policy.js`: explicit Demo mode and successful-backend-run policy;
- `workflow-debug-chat.js`: End-node reply selection and settled-node counting for Workflow Chat;
- `observability.js`: run query parameters, summary normalization, and trace event pairing;
- `run-logs-view.js`: run log table and Result / Details / Trace workbench lifecycle;
- `auto-save.js`: debounced revision tracking and serialized draft writes;
- `workflow-state.js`: DSL, layout, compatibility normalization, and content hashing.
- `rule-config.js`: ontology management view tabs plus business rule list, dynamic editor form, and preview panel.
- `canvas-viewport.js`: workflow/screen coordinates, zoom anchoring, and fit-view geometry.
- `workflow-connections.js`: ports, edge geometry, and connection validation.
- `workflow-validation.js`: node configuration, graph topology, and preflight validation.
- `variable-selectors.js`: shared selector parsing, upstream visibility, and typed suggestions.
- `variable-picker.js`: searchable visual variable picker and inspector variable pool.
- `if-else-config.js`: typed condition operators, literal parsing, and defaults.
- `if-else-editor.js`: visual If/Else branches, conditions, and edge-route editing.

See [`docs/development/frontend-architecture.md`](../docs/development/frontend-architecture.md) for module rules.

Three views, no left sidebar (minimal dark B2B tool theme with a restrained blue brand accent):

1. **Space view** (landing): a filterable three-column application grid with status filtering, sorting, loading skeletons, and a contextual create dialog. Before starting from a template, a minimal blank workflow, or an imported JSON DSL file, creation requires an ontology TBox `.ttl` and an R2RML mapping `.ttl`. The browser reads and validates both files, and persists their names, contents, media types, and SHA-256 digests in the Agent DSL. Each card shows the agent name and id, structure/status pills, node counts, and publish time. Cards are loaded from `GET /agents`. Clicking a card opens it in the editor.
2. **Editor view** (workflow canvas): a compact top bar, a dedicated run-context strip, the node palette, a dotted DOM canvas with SVG edges, and the right inspector (Config / Debug). The canvas supports cursor-anchored wheel zoom, blank-area/Space/middle-button panning, node dragging, discrete zoom controls, and fit view. Opening an agent loads its DSL via `GET /agents/{id}/draft`; node positions and the viewport are persisted in the DSL, while legacy definitions without positions use graph-depth layout.
3. **Logs view** (observability): a PortAI-inspired filterable run table and split detail panel. The landing page exposes one **Search logs** entry point; trace search remains an internal mode in the workbench. Runs come from `GET /logs/runs`; selecting one loads `GET /logs/runs/{run_id}` and displays Result, Details, and an expandable node Trace with inputs, outputs, errors, durations, and backend call-process data.

Agent drafts preserve an optional `ontology_ref` (`namespace`, `ontology_id`, `version`). At runtime the backend prefers the trusted artifacts produced by `POST /ontologies/ingest`; embedded TTL/R2RML remains a migration fallback for older drafts.

## Scope

- Supports `Trigger`, `Agent`, `Code`, `If / Else`, and `End` nodes. Node configs are stored in typed DSL fields (`trigger_config`, `agent_config`, `code_config`, and `if_else_config`).
- Trigger stores the user message in `#query` by default (runtime aliases: `sys.input` and `sys.query`). Code and If/Else share structured variable selectors, which suggest only system input and transitively upstream outputs. Code output schemas keep map/list/string/number/boolean/null values intact.
- An If/Else node can be marked as a bounded loop exit condition. Its configured continue branch is the only branch allowed to connect back upstream; every other branch exits the loop. The editor and backend both enforce a maximum of 100 iterations.
- The inspector exposes a Variable Pool for the selected node; the same grouped, searchable picker is used by Code and If/Else selector fields.
- If/Else uses a visual variable/operator/value editor. Operators are filtered by variable type, values can be typed constants or upstream `value_selector` references, and renaming branch IDs updates connected edge handles.
- Connections can be dragged between input/output ports in either direction. If/Else exposes one output port per branch. Edges have a wide hit target, selected/delete states, inspector actions, and keyboard deletion; duplicate, self, invalid-direction, and unbounded cyclic links are rejected before draft mutation.
- Incomplete drafts can still be saved. Workflow debug and publish run a frontend preflight first; invalid node configuration, missing paths, unreachable nodes, unbounded cycles, branch errors, and Provider/model errors are shown in the issue panel and block the action before an API request is sent.
- Agent config editing covers `provider`, `model_id`, `system_prompt`, and model-supported parameters. Provider/model metadata comes only from `GET /model-providers`; `model-providers.js` converts the backend Schema into generic fields.
- Agent Skill binding uses the `ontology_query` bundle. It injects the ontology-query workflow and exposes entity resolution, bound-vocabulary inspection, and guarded Ontop query tools.
- The toolbar exposes Agent ID, Session ID, and Debug Input so the default ontology-backed query Agent and session memory can be tested directly.
- Drafts auto-save 800ms after editing with hash deduplication and serialized writes. The toolbar keeps a manual save action, and workflow/node debugging plus publishing wait for the latest draft to reach the backend. A locally saved but unsynced draft stays dirty and blocks those actions until retry succeeds.
- Workflow and node debugging consume `POST /agents/{id}/draft/run` and `POST /agents/{id}/draft/nodes/{node_id}/run`. Backend errors remain visible and do not become simulated successes.
- The toolbar debug action opens a PortAI-style Workflow Chat panel. Opening the panel never runs the graph; sending a message performs validation, flushes the draft, streams node progress, and renders the End-node output as the assistant reply. The panel supports multi-turn messages, a fresh-session action, maximize/restore, and a link to the run trace.
- DeepSeek text fragments arrive as transient `text_delta` SSE events. The canonical Trigger-to-Agent-to-End chatflow appends them with a typing caret; `text_reset` clears a tool-selection round before the final model round. Every richer topology waits for the authoritative End output instead of presenting a misleading partial result.
- Single-node debugging remains a separate dialog and writes only to that node's **Last Run** record. Starting a new Workflow Chat conversation creates a new Session ID so earlier model context is not reused.
- Local simulated events require the explicit `ontoagent.demo.mode=true` browser flag. They remain labeled as simulations and never unlock publishing.
- After a debug run, clicking a node opens its **Last Run** panel with status, duration, input/output, metadata, and the ordered LLM/Skill/MCP invocation process captured by the backend trace.

The normative save state machine, validation boundary, lifecycle flush behavior, and required tests are defined in [`docs/development/draft-lifecycle.md`](../docs/development/draft-lifecycle.md).

Optional local overrides:

```js
localStorage.setItem("ontoagent.api.base", "http://127.0.0.1:8080");
localStorage.setItem("ontoagent.api.key", "dev-api-key");
localStorage.setItem("ontoagent.demo.mode", "true"); // Optional explicit UI demo mode only.
```
