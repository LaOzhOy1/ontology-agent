# 重构：Capability → QuerySurface 重命名清单

> **目标**：将 `Capability` 重命名为 `QuerySurface`，更准确表达"一张表的可查询投影面"的含义
>
> **性质**：纯机械性重命名，不改变任何逻辑
>
> **交付人**：同事
> **验收人**：竹子

---

## 一、重命名映射表

### Go 类型

| 旧名 | 新名 |
|------|------|
| `CapabilityCatalog` | `QuerySurfaceCatalog` |
| `QueryCapability` | `QuerySurface` |
| `CapabilityProjection` | `SurfaceProjection` |
| `CapabilityParameter` | `SurfaceParameter` |
| `CapabilityVerification` | `SurfaceVerification` |

### Go 结构体字段

| 所在结构体 | 旧字段名 | 新字段名 | JSON tag 变化 |
|-----------|---------|---------|--------------|
| `Record` | `CapabilityCount` | `QuerySurfaceCount` | `"capability_count"` → `"query_surface_count"` |
| `Record` | `CapabilitySHA256` | `QuerySurfaceSHA256` | `"capability_sha256"` → `"query_surface_sha256"` |
| `CapabilityCatalog` | `Capabilities` | `QuerySurfaces` | `"capabilities"` → `"query_surfaces"` |
| `QueryCapability` | — (整个类型重命名) | — | — |
| `ArtifactBundle` | `Capabilities` | `QuerySurfaces` | `"capabilities"` → `"query_surfaces"` |

### Go 函数/变量

| 旧名 | 新名 | 文件 |
|------|------|------|
| `compileCapabilityCatalog` | `compileQuerySurfaceCatalog` | `capability_compiler.go` |
| `CompileCapabilityCatalog` | `CompileQuerySurfaceCatalog` | `capability_compiler.go` |
| `searchCapabilityCatalog` | `searchQuerySurfaces` | `ontology.go` |
| `capabilityForClass` | `surfaceForClass` | `capability_compiler_test.go` |
| `capabilitySearchResult` | `surfaceSearchResult` | `ontology.go` |
| `capabilityPathAllowance` | `surfacePathAllowance` | `ontology.go` |
| `validateCompiledCapabilityQuery` | `validateCompiledSurfaceQuery` | `ontology.go` |
| `GetCapabilities` | `GetQuerySurfaces` | `handler/http.go`, `service.go` |
| `CapabilityLoader` (interface) | `QuerySurfaceLoader` | `rule/handler/http.go` |
| `capabilitySchemaVersion` | `surfaceSchemaVersion` | `capability_compiler.go` |
| `capabilityCompilerVersion` | `surfaceCompilerVersion` | `capability_compiler.go` |

### Go 文件重命名

| 旧文件名 | 新文件名 |
|---------|---------|
| `internal/ontology/service/capability_compiler.go` | `internal/ontology/service/surface_compiler.go` |
| `internal/ontology/service/capability_compiler_test.go` | `internal/ontology/service/surface_compiler_test.go` |

### JSON 字段（API 传输和存储）

| 上下文 | 旧 JSON key | 新 JSON key |
|--------|------------|------------|
| CapabilityCatalog | `"capabilities"` | `"query_surfaces"` |
| ArtifactBundle | `"capabilities"` | `"query_surfaces"` |
| Record | `"capability_count"` | `"query_surface_count"` |
| Record | `"capability_sha256"` | `"query_surface_sha256"` |
| Tool 参数 | `"capability_id"` | `"surface_id"` |
| searchResult | `"capability_id"` | `"surface_id"` |
| validate/execute 输出 | `"capability_id"` | `"surface_id"` |

### Seed Agent JSON (`examples/default_data_query_agent.json`)

| 位置 | 旧值 | 新值 |
|------|------|------|
| query_plan structured_output schema | `"capability_id"` | `"surface_id"` |
| validate_query inputs selector | `"capability_id"` | `"surface_id"` |
| execute inputs selector | `"capability_id"` | `"surface_id"` |
| query_plan system_prompt | 所有 `capability` 提及 | 改为 `query surface` / `surface_id` |

### 前端 JS

| 文件 | 变化 |
|------|------|
| `web/app.js` | `capability` 相关字段引用 |
| `web/rule-config.js` | `capability_id` → `surface_id`，`capabilities` → `query_surfaces` |
| `web/ontology-graph.js` | `capabilities` → `query_surfaces` |
| `web/i18n.js` | 翻译 key 中的 capability → surface |

### UI Catalog (`configs/ui_catalog.json`)

| 旧文本 | 新文本 |
|--------|--------|
| `"capability"` 出现在描述中 | 改为 `"query surface"` |
| tool 参数描述中的 `"capability_id"` | 改为 `"surface_id"` |

### 文档

| 文件 | 操作 |
|------|------|
| `docs/ontology-reasoning.md` | 全文替换 capability → query surface |
| `docs/ontology-reasoning-implementation.md` | 同上 |
| `docs/ontology-standards.md` | 同上 |
| `docs/rule-engine-implementation-spec.md` | 同上 |
| `docs/workflow-editing-guide.md` | 同上 |
| `docs/ontology-reasoning-code-review.md` | 同上 |
| `CLAUDE.md` | 同上 |
| `README.md` | 同上 |

---

## 二、执行步骤

### Step 1: Go 文件重命名

```bash
git mv internal/ontology/service/capability_compiler.go internal/ontology/service/surface_compiler.go
git mv internal/ontology/service/capability_compiler_test.go internal/ontology/service/surface_compiler_test.go
```

### Step 2: Go 类型和函数批量替换

```bash
# 在所有 .go 文件中执行（按依赖顺序）
find internal cmd -name "*.go" -exec sed -i '' \
  -e 's/CapabilityCatalog/QuerySurfaceCatalog/g' \
  -e 's/QueryCapability/QuerySurface/g' \
  -e 's/CapabilityProjection/SurfaceProjection/g' \
  -e 's/CapabilityParameter/SurfaceParameter/g' \
  -e 's/CapabilityVerification/SurfaceVerification/g' \
  -e 's/CapabilityCount/QuerySurfaceCount/g' \
  -e 's/CapabilitySHA256/QuerySurfaceSHA256/g' \
  -e 's/compileCapabilityCatalog/compileQuerySurfaceCatalog/g' \
  -e 's/CompileCapabilityCatalog/CompileQuerySurfaceCatalog/g' \
  -e 's/searchCapabilityCatalog/searchQuerySurfaces/g' \
  -e 's/capabilityForClass/surfaceForClass/g' \
  -e 's/capabilitySearchResult/surfaceSearchResult/g' \
  -e 's/capabilityPathAllowance/surfacePathAllowance/g' \
  -e 's/validateCompiledCapabilityQuery/validateCompiledSurfaceQuery/g' \
  -e 's/GetCapabilities/GetQuerySurfaces/g' \
  -e 's/CapabilityLoader/QuerySurfaceLoader/g' \
  -e 's/capabilitySchemaVersion/surfaceSchemaVersion/g' \
  -e 's/capabilityCompilerVersion/surfaceCompilerVersion/g' \
  {} \;
```

### Step 3: JSON tag 替换

```bash
find internal cmd -name "*.go" -exec sed -i '' \
  -e 's/"capabilities"/"query_surfaces"/g' \
  -e 's/"capability_count"/"query_surface_count"/g' \
  -e 's/"capability_sha256"/"query_surface_sha256"/g' \
  -e 's/"capability_id"/"surface_id"/g' \
  {} \;
```

⚠️ **注意**：这一步需要人工检查，确保不误改 `"compiled_capability_required"` 等字符串常量。

### Step 4: 前端和配置文件

```bash
# JS 文件
find web -name "*.js" -exec sed -i '' \
  -e 's/capability_id/surface_id/g' \
  -e 's/capabilities/query_surfaces/g' \
  -e 's/capability/surface/g' \
  {} \;

# JSON 配置
sed -i '' 's/capability_id/surface_id/g' configs/ui_catalog.json examples/default_data_query_agent.json

# 文档
find docs -name "*.md" -exec sed -i '' \
  -e 's/CapabilityCatalog/QuerySurfaceCatalog/g' \
  -e 's/QueryCapability/QuerySurface/g' \
  -e 's/capability_id/surface_id/g' \
  -e 's/compileCapabilityCatalog/compileQuerySurfaceCatalog/g' \
  {} \;
```

### Step 5: 手动检查

需要人工审查的地方：

1. **字符串常量**：`"compiled_capability_required"` 等约束字符串是否要改
2. **错误消息**：`"capability_id is required"` → `"surface_id is required"`
3. **system_prompt 文案**：中文 prompt 中的"查询能力" → "查询面"或保持中文不变
4. **注释**：函数注释中的 capability 描述

### Step 6: 构建和测试

```bash
go build ./...
go vet ./...
go test ./...
node --test web/*.test.mjs
```

---

## 三、特别注意事项

### 3.1 不要改的地方

| 内容 | 原因 |
|------|------|
| `"compiled_capability_required"` | 这是运行时约束标识符，改动影响兼容性 |
| `capability_compiler` 包名/目录名 | 文件已重命名，包名跟随 |
| `docs/ontology-reasoning-code-review.md` 中引用旧代码行号 | 历史审查记录，无需精确 |

### 3.2 需要确认的决策

| 问题 | 建议 |
|------|------|
| 中文 prompt 中"选择一个已编译查询能力" | 改为"选择一个查询面"或"选择一个 QuerySurface" |
| `"capability_error"` 错误状态码 | 改为 `"surface_error"` |
| 存储路径中 `capabilities.json` 文件名 | 改为 `surfaces.json` |
| API 路径 `/ontologies/{id}/capabilities` | 改为 `/ontologies/{id}/surfaces` |

### 3.3 兼容性

⚠️ 此重命名会破坏：
- 已存储的 ontology artifact JSON（`capabilities.json` 文件内容格式变化）
- 前端依赖的 API 字段名

**建议**：
- 重命名后清除 `/tmp/ontofly-*` 所有临时存储
- 重新摄取本体（重新生成 artifact）
- 或在存储层添加兼容读取（读到 `capabilities` key 时自动映射到 `query_surfaces`）

---

## 四、验收标准

### 编译和测试

- [ ] `go build ./...` 无错误
- [ ] `go vet ./...` 无警告
- [ ] `go test ./...` 全部通过
- [ ] `node --test web/*.test.mjs` 全部通过
- [ ] 项目中不再存在 `CapabilityCatalog`、`QueryCapability`、`CapabilityProjection` 等旧类型名
- [ ] JSON 序列化输出中不再出现 `"capabilities"` 字段（改为 `"query_surfaces"`）

### 运行时验证

- [ ] 摄取本体后，artifact 文件中字段为 `"query_surfaces"`
- [ ] `GET /ontologies` 返回 `"query_surface_count"` 字段
- [ ] Skill tool 参数名为 `"surface_id"`
- [ ] Agent 运行时 `validate_semantic_query` 接收 `surface_id` 参数
- [ ] 前端页面正常显示（capability tab 可改名为"查询面"或"Query Surfaces"）

### 代码搜索验证

```bash
# 确认无遗漏
grep -rn "CapabilityCatalog\|QueryCapability\|CapabilityProjection" --include="*.go" .
# 应该返回 0 结果

grep -rn "\"capabilities\"" --include="*.go" .
# 应该返回 0 结果（排除字符串常量）

grep -rn "capability_id" --include="*.go" --include="*.js" --include="*.json" .
# 应该返回 0 结果
```

---

## 五、预估工作量

| 步骤 | 时间 |
|------|------|
| Go 批量替换 + 手动修复 | 2 小时 |
| 前端 + JSON 替换 | 1 小时 |
| 文档替换 | 30 分钟 |
| 测试修复 | 1 小时 |
| 端到端验证 | 30 分钟 |
| **总计** | **~5 小时** |
