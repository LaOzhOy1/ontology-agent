# OntoFly 部署指南

本指南说明如何在生产环境中部署和启动 OntoFly 服务。

## 前置要求

### 1. 环境依赖

- Go 1.21+
- PostgreSQL 14+ (用于状态存储)
- Redis 6+ (可选，用于缓存)
- Ontop SPARQL 端点 (用于本体查询)

### 2. 配置文件

复制示例配置并填写环境相关的值：

```bash
cp configs/app.example.json configs/app.json
```

关键配置项：

```json
{
  "api_key": "生产环境请使用强随机密钥",
  "ontop_base_url": "http://ontop-server:8080",
  "ontop_query_path": "/sparql",
  "database_url": "postgres://user:pass@db:5432/ontofly",
  "entity_match_base_url": "http://entity-service:8080",
  "entity_match_api_key": "your-entity-service-key"
}
```

## 启动前必需步骤：摄取本体

⚠️ **关键要求**：在启动 OntoFly 服务之前，必须先完成本体和映射的摄取流程。

### 为什么需要摄取？

从 `ef4f791` 提交开始，OntoFly 强制要求所有 Agent 使用编译后的 `CapabilityCatalog`，不再支持运行时直接解析 Turtle 文件。这确保了：

1. **单一推导路径**：本地、测试、生产环境使用相同的推导逻辑
2. **结构化验证**：SPARQL 查询只能使用已验证的查询能力和路径
3. **可重现性**：相同的输入总是产生相同的编译结果

### 摄取流程

#### 步骤 1：启动本体服务（不含 Agent 工作流服务）

```bash
# 仅启动本体摄取服务和依赖项
make run-ontology-service
```

或手动启动：

```bash
go run ./cmd/ontologyserver -config configs/app.json
```

#### 步骤 2：摄取本体和映射

```bash
curl -X POST http://localhost:8082/api/ontology/ingest \
  -H "Content-Type: application/json" \
  -d @- <<'EOF'
{
  "namespace": "default",
  "ontology_id": "ontobiz-enterprise",
  "version": "1",
  "ontology_ttl": "$(cat /path/to/ontology.ttl)",
  "mapping_ttl": "$(cat /path/to/mapping.ttl)"
}
EOF
```

响应示例：

```json
{
  "status": "success",
  "artifacts": {
    "ontology_sha256": "abc123...",
    "mapping_sha256": "def456...",
    "capabilities_count": 142,
    "query_paths_count": 89,
    "verification_summary": {
      "valid_capabilities": 138,
      "invalid_capabilities": 4
    }
  }
}
```

#### 步骤 3：验证摄取结果

检查编译后的能力目录是否可访问：

```bash
curl http://localhost:8082/api/ontology/artifacts/default/ontobiz-enterprise/1
```

预期响应包含：

```json
{
  "ontology": { "file_name": "ontology.ttl", "sha256": "abc123...", ... },
  "mapping": { "file_name": "mapping.ttl", "sha256": "def456...", ... },
  "capabilities": {
    "schema_version": "1",
    "compiler_version": "1.0.0",
    "terms": [...],
    "mappings": [...],
    "query_paths": [...],
    "capabilities": [...]
  }
}
```

### 步骤 4：启动完整服务

现在可以启动包含 Agent 工作流的完整服务：

```bash
make run
```

或：

```bash
go run ./cmd/server -config configs/app.json
```

## 启动后验证

### 健康检查

```bash
# 基础健康检查
curl http://localhost:8080/health

# 本体服务健康检查（包括 artifact 可用性）
curl http://localhost:8082/health
```

预期响应：

```json
{
  "status": "healthy",
  "ontology_artifacts": {
    "default/ontobiz-enterprise@1": "available"
  }
}
```

### 运行示例 Agent

```bash
curl -N -X POST http://localhost:8080/agents/default-data-query-agent/run \
  -H 'X-API-Key: dev-api-key' \
  -H 'Content-Type: application/json' \
  -d '{"input":"查询腾讯的股东信息"}'
```

如果看到错误 `"resolve ontology_ref default/ontobiz-enterprise@1: not found"`，说明摄取步骤未完成或失败。

## 常见问题

### Q: 可以跳过摄取步骤，让 Agent 直接使用嵌入的 ontology_file 吗？

**A**: 不可以。从 `ef4f791` 提交开始，运行时不再处理 `ontology_file/mapping_file` 字段。所有 Agent 必须通过 `ontology_ref` 引用已摄取的 artifacts。

### Q: 为什么我的旧 Agent JSON（包含 ontology_file）无法运行？

**A**: 如果 Agent JSON 包含 `ontology_file/mapping_file` 但没有 `ontology_ref`，运行时会报错。请参考"版本迁移"章节。

### Q: 本体更新后需要重新摄取吗？

**A**: 是的。每次本体或映射文件变更后，需要：
1. 使用新的 `version` 值重新摄取（例如从 `"1"` 改为 `"2"`）
2. 更新 Agent 定义中的 `ontology_ref.version` 字段
3. 重新发布 Agent

### Q: 如何回滚到旧版本的本体？

**A**: 摄取产生的 artifacts 是不可变的（通过 namespace/ontology_id/version 三元组唯一标识）。回滚只需：
1. 将 Agent 的 `ontology_ref.version` 改回旧版本号
2. 重新发布 Agent

旧版本的 capabilities.json 会一直保留在 ArtifactStore 中。

## 版本迁移

如果你的 Agent JSON 文件包含旧的 `ontology_file/mapping_file` 字段，有两种迁移方案：

### 方案 1：手动编辑（推荐）

1. 确保 `ontology_ref` 字段存在且正确：
   ```json
   {
     "ontology_ref": {
       "namespace": "default",
       "ontology_id": "your-ontology-id",
       "version": "1"
     }
   }
   ```

2. 删除 `ontology_file` 和 `mapping_file` 字段

3. 确保对应的 artifacts 已通过 `/api/ontology/ingest` 摄取

### 方案 2：使用迁移脚本

```bash
# 批量迁移 examples/ 目录下的所有 Agent JSON
go run ./cmd/migrate-agents -dir examples/

# 迁移单个文件
go run ./cmd/migrate-agents -file path/to/agent.json
```

迁移脚本会：
- 检查 `ontology_ref` 是否存在，不存在则报错
- 移除 `ontology_file` 和 `mapping_file` 字段
- 验证引用的 artifacts 是否已摄取
- 备份原文件为 `*.json.bak`

## 监控和可观测性

### 关键指标

- `ontology_ingest_duration_seconds`：摄取耗时
- `capability_compilation_errors_total`：编译失败次数
- `ontology_artifact_cache_hits`：artifact 缓存命中率
- `agent_run_ontology_ref_resolution_errors`：运行时 ontology_ref 解析失败次数

### 日志

摄取和编译错误会记录详细日志：

```
level=error msg="capability compilation failed" 
  ontology_id=enterprise version=1 
  capability_id=capability:shareholder 
  error="domain/range validation failed: predicate has_shareholder domain Enterprise does not match subject class Branch"
```

## 下一步

- [Agent DSL 规范](../architecture/agent-node-dsl.html)
- [工作流编排引擎](../architecture/orchestration-engine.html)
- [示例 Agent 说明](../../examples/README.md)
