# Example Agents

This directory contains example Agent DSL definitions that demonstrate the OntoFly workflow system.

## default_data_query_agent.json

A production-ready semantic query agent that:
- Validates user input for safety
- Resolves entity names through human-in-the-loop disambiguation
- Generates verified SPARQL queries using compiled capability catalog
- Executes queries against Ontop endpoint
- Summarizes results in natural language

### Prerequisites

**IMPORTANT**: This agent requires ontology artifacts to be ingested and compiled before execution.

1. **Ingest the ontology and mapping**:
   ```bash
   # Using the ontology service ingest endpoint
   curl -X POST http://localhost:8080/api/ontology/ingest \
     -H "Content-Type: application/json" \
     -d '{
       "namespace": "default",
       "ontology_id": "ontobiz-enterprise",
       "version": "1",
       "ontology_ttl": "<your-ontology-turtle>",
       "mapping_ttl": "<your-r2rml-mapping>"
     }'
   ```

2. **Verify the artifacts are available**:
   ```bash
   # The agent's ontology_ref will resolve to the compiled capability catalog
   # stored at: default/ontobiz-enterprise@1/capabilities.json
   ```

### Why This Architecture?

Prior to commit `ef4f791`, agents could embed `ontology_file` and `mapping_file` directly in the JSON.
This was removed to enforce the **single compilation path** principle:

- **Before**: Two paths existed — agents with embedded files (text-based validation) and agents with refs (compiled validation). This created semantic drift risk and doubled test complexity.
- **After**: All agents must go through `Service.Ingest → compileCapabilityCatalog → ArtifactStore`, ensuring local and production environments use the same verified capabilities.

The `ontology_ref` field references the compiled artifacts produced by the ingest pipeline, not raw Turtle files.

### Running the Agent

Once artifacts are ingested:

```bash
# Execute via workflow service
curl -X POST http://localhost:8081/api/workflow/execute \
  -H "Content-Type: application/json" \
  -d '{
    "agent_id": "default-data-query-agent",
    "session_id": "test-session",
    "input": "查询腾讯的股东信息"
  }'
```

The executor will:
1. Load the agent definition from this JSON file
2. Resolve `ontology_ref` to fetch the compiled `CapabilityCatalog`
3. Bind the catalog to the runtime context
4. Execute nodes with full capability validation

## Rebuilding the Default Agent

The `builddefaultagent` command regenerates this JSON from scratch:

```bash
# Requires ontology.ttl and mapping.ttl (used only to verify paths exist)
go run ./cmd/builddefaultagent \
  -ontology /path/to/ontology.ttl \
  -mapping /path/to/mapping.ttl \
  -output examples/default_data_query_agent.json
```

Note: `builddefaultagent` only generates the DSL structure. The ontology artifacts must still be ingested separately.
