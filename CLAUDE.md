# CLAUDE.md

This file provides guidance to Claude Code when working with this repository.

## Project Overview

OntoFly is an ontology-driven data query platform. Agents use compiled ontology capabilities (OWL/R2RML) to generate and execute structured SPARQL queries against relational databases via Ontop.

## Key Commands

```bash
make run          # Start API server (port 8080)
make web          # Start frontend (port 5173)
make test         # Run all tests
make build        # Build all packages
go vet ./...      # Lint
```

## Workflow Editing

**Before modifying any Agent workflow**, read:
- [`docs/workflow-editing-guide.md`](docs/workflow-editing-guide.md) — complete guide on node types, variable passing, and editing principles

**Core principle**: Solve problems through variable passing, new nodes, and workflow orchestration — NOT by modifying node internals.

### Quick Reference: Get Available Tools

```bash
curl -s http://localhost:8080/ui-catalog -H "X-API-Key: dev-api-key" | python3 -c "
import json, sys
for s in json.load(sys.stdin).get('skills', []):
    print(f\"  {s['id']:30s} → {[t['id'] for t in s.get('tools', [])]}\")
"
```

### Quick Reference: Update Workflow

```bash
# 1. Read current
curl -s "http://localhost:8080/agents/default-data-query-agent/draft" -H "X-API-Key: dev-api-key" > /tmp/agent.json

# 2. Edit (use Python for JSON safety)
python3 -c "import json; ..."

# 3. Save draft
curl -s -X PUT "http://localhost:8080/agents/default-data-query-agent/draft" -H "X-API-Key: dev-api-key" -H "Content-Type: application/json" -d @/tmp/agent.json

# 4. Publish
curl -s -X POST "http://localhost:8080/agents/default-data-query-agent/publish" -H "X-API-Key: dev-api-key"
```

## Architecture

```
cmd/api/main.go                    # Entry point
internal/agentdsl/                 # Agent definition CRUD
internal/workflow/service/         # Workflow execution engine
internal/skill/service/ontology.go # All ontology skills (tools)
internal/ontology/service/         # Ontology ingestion & capability compilation
internal/rule/                     # Business rule engine (runtime overlay)
examples/default_data_query_agent.json  # Seed agent definition
configs/ui_catalog.json            # Skill registry for UI
web/                               # Frontend (static files, served via python3)
```

## Key Documentation

- [`docs/workflow-editing-guide.md`](docs/workflow-editing-guide.md) — Workflow editing guide
- [`docs/rule-engine-implementation-spec.md`](docs/rule-engine-implementation-spec.md) — Rule engine spec
- [`docs/ontology-reasoning.md`](docs/ontology-reasoning.md) — Ontology reasoning scope
- [`docs/ontology-standards.md`](docs/ontology-standards.md) — Standard support boundaries

## Conventions

- Go code: match existing style, use `go vet` before committing
- JSON: validate with `python3 -c "import json; json.load(open('file'))"` after editing
- Seed agent: update `examples/default_data_query_agent.json` when workflow changes; clear `/tmp/ontofly-agent-definitions.json` and restart to reload
- UI catalog: every new skill must have an entry in `configs/ui_catalog.json`
- Tests: `go test ./...` must pass before pushing
