# Ontofly 接入 Fundary 数据管道实施指南

> 目标：让 Ontofly Agent 根据 `pipeline_id` 从 Fundary 获取预编译的
> `CapabilityCatalog`，沿用现有本体 Skill 和 Ontop 查询链路，实现基于数据管道的
> AI 问数。
>
> 文档基线：2026-08-24。

## 1. 给 Ontofly 团队的核心结论

这是一次运行时数据源接入，不是本体能力重构。

最小改动量约 100 行：

1. 复制 `fundary.proto` 并生成 Python gRPC stub。
2. 新建 `fundary_client.py`，约 80 行，封装 gRPC 调用和 JWT 透传。
3. 给 `AgentDefinition` 增加 `fundary_pipeline` 字段。
4. 在工具运行时解析逻辑中增加约 10 行，从 Fundary 读取并反序列化 Catalog。
5. Settings 增加一项 `FUNDARY_GRPC_ADDRESS`。

以下模块不需要修改：

- 所有 Skill handler，包括 `inspect_ontology`、`query_ontology`、
  `get_semantic_context` 等。
- `CapabilityCatalog` 编译器。Fundary 返回已经编译好的 Catalog。
- Ontop 查询执行逻辑。
- 规则引擎。调用 `GetCapabilityCatalog` 时传入 `apply_rules=true`。

最终验证路径：

```text
Fundary 创建管道
  -> 选择本体和数据源
  -> 完成表/属性对齐
  -> 生成映射
  -> Ontofly Agent 配置 fundary_pipeline.pipeline_id
  -> 用户提问“查一下 XX 企业信息”
  -> Agent 使用 Fundary CapabilityCatalog 生成 SPARQL
  -> 现有 Ontop 执行逻辑查询数据
  -> 返回结果
```

## 2. 接入边界

Fundary 负责：

- 管道、本体和数据源绑定。
- 对齐和 R2RML 映射。
- 编译 `CapabilityCatalog`。
- 在返回 Catalog 前应用业务规则。

Ontofly 负责：

- 在 Agent 定义中保存 `pipeline_id`。
- 调用 Fundary gRPC。
- 将 `catalog_json` 反序列化为现有 `CapabilityCatalog`。
- 把 Catalog 注入现有工具运行时。
- 沿用现有 Skill、SPARQL 校验和 Ontop 执行流程。

关键契约是：

```text
Fundary GetCapabilityCatalogResponse.catalog_json
  == Ontofly runtime.Capabilities 所需的 CapabilityCatalog JSON
```

Fundary 和 Ontofly 当前的 `CapabilityCatalog` Go 数据结构一致；除包名外，模型文件
没有结构差异。

## 3. gRPC 契约

Proto 源文件：

```text
/Users/zhuzi/GolandProjects/alita-fundary/api/proto/alitasense/fundary/v1/fundary.proto
```

服务：

```protobuf
package alitasense.fundary.pipeline.v1;

service FundaryPipelineService {
  rpc ListPipelines(ListPipelinesRequest) returns (ListPipelinesResponse);
  rpc GetPipeline(GetPipelineRequest) returns (Pipeline);
  rpc GetOntologyClasses(GetOntologyClassesRequest)
      returns (GetOntologyClassesResponse);
  rpc DownloadOntologyTTL(DownloadOntologyTTLRequest)
      returns (stream DownloadTTLChunk);
  rpc GetPipelineRML(GetPipelineRMLRequest)
      returns (GetPipelineRMLResponse);
  rpc GetCapabilityCatalog(GetCapabilityCatalogRequest)
      returns (GetCapabilityCatalogResponse);
}
```

本次运行时接入只依赖：

```protobuf
message GetCapabilityCatalogRequest {
  string pipeline_id = 1;
  bool apply_rules = 2;
}

message GetCapabilityCatalogResponse {
  string pipeline_id = 1;
  string schema_id = 2;
  bytes catalog_json = 3;
  string compiler_version = 4;
  string ontology_sha256 = 5;
  string mapping_sha256 = 6;
  int32 capability_count = 7;
  int32 term_count = 8;
  int32 query_path_count = 9;
}
```

服务注册信息：

| 项目 | 值 |
|---|---|
| Proto package | `alitasense.fundary.pipeline.v1` |
| Proto service | `FundaryPipelineService` |
| Consul service | `fundary-service` |
| Audience | `fundary-service` |
| Contract version | `1` |
| Fundary gRPC 端口 | `18643` |
| Manager gRPC 代理端口 | `8543` |

生产环境应通过 Manager gRPC 代理并配置 RPC Grant。集群内直连只适用于明确允许的
开发环境。

## 4. 最小实施步骤

### 4.1 复制 Proto 并生成 Python Stub

建议放置位置：

```text
backend/contracts/alitasense-fundary/v1/fundary.proto
```

生成命令按 Ontofly Python 工程现有 proto 规则调整，例如：

```bash
python -m grpc_tools.protoc \
  -I backend/contracts \
  --python_out=backend/django_api/generated \
  --grpc_python_out=backend/django_api/generated \
  alitasense-fundary/v1/fundary.proto
```

预期产物：

```text
backend/django_api/generated/alitasense/fundary/pipeline/v1/fundary_pb2.py
backend/django_api/generated/alitasense/fundary/pipeline/v1/fundary_pb2_grpc.py
```

不要手工编辑生成文件。Proto 变更后重新生成。

### 4.2 新建 `fundary_client.py`

客户端只需要承担四件事：

1. 创建和复用 gRPC channel。
2. 从当前请求提取 Bearer JWT 并写入 gRPC metadata。
3. 调用 `GetCapabilityCatalog`。
4. 将 `catalog_json` 解码为 Python dict，并把 gRPC 状态映射为稳定的应用错误。

参考实现：

```python
"""Fundary Pipeline gRPC client."""

import json

import grpc
from django.conf import settings
from rest_framework.authentication import get_authorization_header

from django_api.generated.alitasense.fundary.pipeline.v1 import (
    fundary_pb2,
    fundary_pb2_grpc,
)


class FundaryClientError(RuntimeError):
    def __init__(self, code, status_code=502):
        super().__init__(code)
        self.code = code
        self.status_code = status_code


def bearer_metadata(request):
    parts = get_authorization_header(request).split()
    if len(parts) != 2 or parts[0].lower() != b"bearer":
        raise FundaryClientError("fundary_unauthorized", 401)
    return (("authorization", f"Bearer {parts[1].decode('ascii')}"),)


class FundaryPipelineClient:
    def __init__(self):
        self._channel = grpc.insecure_channel(settings.FUNDARY_GRPC_ADDRESS)
        self._stub = fundary_pb2_grpc.FundaryPipelineServiceStub(
            self._channel
        )

    def get_capability_catalog(
        self, request, pipeline_id, apply_rules=True
    ):
        if not pipeline_id:
            raise FundaryClientError("fundary_pipeline_id_required", 400)

        try:
            response = self._stub.GetCapabilityCatalog(
                fundary_pb2.GetCapabilityCatalogRequest(
                    pipeline_id=pipeline_id,
                    apply_rules=apply_rules,
                ),
                metadata=bearer_metadata(request),
                timeout=30,
            )
        except grpc.RpcError as exc:
            if exc.code() == grpc.StatusCode.NOT_FOUND:
                raise FundaryClientError(
                    "fundary_pipeline_not_found", 404
                ) from exc
            if exc.code() == grpc.StatusCode.UNAUTHENTICATED:
                raise FundaryClientError(
                    "fundary_unauthorized", 401
                ) from exc
            if exc.code() == grpc.StatusCode.PERMISSION_DENIED:
                raise FundaryClientError(
                    "fundary_forbidden", 403
                ) from exc
            raise FundaryClientError(
                "fundary_catalog_unavailable"
            ) from exc

        try:
            catalog = json.loads(response.catalog_json)
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            raise FundaryClientError(
                "fundary_catalog_invalid"
            ) from exc

        return {
            "catalog": catalog,
            "pipeline_id": response.pipeline_id,
            "schema_id": response.schema_id,
            "compiler_version": response.compiler_version,
            "ontology_sha256": response.ontology_sha256,
            "mapping_sha256": response.mapping_sha256,
            "capability_count": response.capability_count,
            "term_count": response.term_count,
            "query_path_count": response.query_path_count,
        }
```

生产环境通过 Manager `8543` 调用时应使用项目现有 TLS channel 工厂，不能沿用上例的
明文 `insecure_channel`。JWT 必须是当前用户的 `application_access` token，不能使用
固定服务 token 代替。

### 4.3 扩展 Agent 定义

新增绑定类型：

```go
type FundaryPipelineBinding struct {
    PipelineID string `json:"pipeline_id"`
    SchemaID   string `json:"schema_id,omitempty"`
}
```

在持久化模型和 DTO 的 `AgentDefinition` 中增加：

```go
FundaryPipeline *FundaryPipelineBinding `json:"fundary_pipeline,omitempty"`
```

Agent JSON 示例：

```json
{
  "id": "enterprise-query-agent",
  "fundary_pipeline": {
    "pipeline_id": "20260824-xxxxxxxx"
  },
  "nodes": [],
  "edges": []
}
```

`pipeline_id` 是运行时唯一必填项。`schema_id` 可用于 UI 展示或一致性检查，但不能
代替 `pipeline_id`。

需要同步覆盖：

- 持久化 model。
- API/运行时 DTO。
- JSON round-trip 测试。
- 创建、更新、发布 Agent 时的字段保留逻辑。

### 4.4 在工具运行时加载 Catalog

伪代码：

```go
if definition.FundaryPipeline != nil {
    result, err := fundaryClient.GetCapabilityCatalog(
        ctx,
        definition.FundaryPipeline.PipelineID,
        true,
    )
    if err != nil {
        return runtime, fmt.Errorf(
            "load fundary pipeline %q catalog: %w",
            definition.FundaryPipeline.PipelineID,
            err,
        )
    }

    var catalog ontologymodel.CapabilityCatalog
    if err := json.Unmarshal(result.CatalogJSON, &catalog); err != nil {
        return runtime, fmt.Errorf("decode fundary catalog: %w", err)
    }
    runtime.Capabilities = &catalog
}
```

加载优先级必须明确。建议：

1. 配置了 `fundary_pipeline` 时使用 Fundary Catalog。
2. 否则保持当前 `ontology_binding` / `ontology_ref` 路径。
3. Fundary 调用失败时直接失败并返回可观测错误，不静默降级到另一个本体。

静默降级会让 Agent 在错误的语义模型上生成 SPARQL，结果比显式失败更难排查。

### 4.5 增加配置

```python
FUNDARY_GRPC_ADDRESS = env(
    "FUNDARY_GRPC_ADDRESS",
    default="grpcs+insecure://alitasense-manager.dev-109.svc:8543",
)
```

环境变量示例：

```bash
# 统一通过 Manager 8543；Manager 再从 Consul passing-only Catalog 发现 Fundary。
# 8543 使用临时自签名证书，按平台应用 RPC 契约启用加密但不校验证书。
FUNDARY_GRPC_ADDRESS=grpcs+insecure://alitasense-manager.dev-109.svc:8543
```

建议同时复用现有 gRPC 超时、TLS CA、连接复用和关闭机制，不再增加一套独立生命周期。

## 5. 为什么现有模块不用改

现有 Skill handler 消费的是工具运行时中的 `Capabilities`，并不关心 Catalog 来自
本地 ArtifactStore 还是 Fundary。

因此只要 Fundary 返回的 JSON 能正确反序列化为现有 `CapabilityCatalog`：

- `inspect_ontology` 继续搜索类、属性和查询能力。
- `get_query_context` / `get_semantic_context` 继续构造模型上下文和规则提示。
- `query_ontology` 继续校验 SPARQL。
- Ontop client 继续执行查询。
- 规则引擎不需要在 Ontofly 再执行一次。

不要做以下改动：

- 不要让每个 Skill 自己调用 Fundary。
- 不要复制一套 Fundary 专用 Skill。
- 不要把 Catalog 转成新的中间模型。
- 不要在 Ontofly 再编译一次 Fundary 已返回的 Catalog。
- 不要绕过现有 SPARQL 校验或 Ontop 执行层。

## 6. 认证与 RPC Grant

通过 Manager 代理调用前，需要管理员创建 Ontofly 到 Fundary 的 RPC Grant：

```json
{
  "caller_application_code": "ontofly",
  "audience": "fundary-service",
  "target_application_code": "alita-fundary",
  "service": "alitasense.fundary.pipeline.v1.FundaryPipelineService",
  "contract_version": 1,
  "operations": [
    "ListPipelines",
    "GetPipeline",
    "GetOntologyClasses",
    "DownloadOntologyTTL",
    "GetPipelineRML",
    "GetCapabilityCatalog"
  ]
}
```

最小运行时授权只需 `GetCapabilityCatalog`。如果 Ontofly UI 还要展示管道和本体类，
再开放 `ListPipelines`、`GetPipeline` 和 `GetOntologyClasses`。

## 7. 测试要求

### 7.1 单元测试

至少覆盖：

- `AgentDefinition.fundary_pipeline` JSON round-trip。
- 未配置 `fundary_pipeline` 时保持原路径。
- 配置后调用 `GetCapabilityCatalog`，且 `apply_rules=true`。
- `catalog_json` 正确反序列化并注入 `runtime.Capabilities`。
- 空 `pipeline_id` 被拒绝。
- `NotFound`、`Unauthenticated`、`PermissionDenied`、超时和非法 JSON 的错误映射。
- Fundary 错误不会静默降级。

### 7.2 契约测试

对一个真实响应检查：

```text
response.pipeline_id == Agent 配置的 pipeline_id
catalog.schema_version 非空
catalog.compiler_version 非空
response.term_count == len(catalog.terms)
response.capability_count == len(catalog.capabilities)
response.query_path_count == len(catalog.query_paths)
response.capability_count > 0
```

最后一项是问数链路可用的关键门槛。只有 terms、没有 capabilities 的 Catalog 只能
提供词汇信息，不能证明映射查询已经就绪。

### 7.3 端到端验收

1. 在 Fundary 创建管道。
2. 选择本体和数据源。
3. 完成表对齐、字段对齐和映射生成。
4. 调用 `GetCapabilityCatalog`，确认 `capability_count > 0` 且
   `query_path_count > 0`。
5. 在 Ontofly Agent 中配置该 `pipeline_id`。
6. 发布或运行 Agent。
7. 提问：“查一下 XX 企业信息”。
8. 确认运行日志显示 Catalog 来自目标 Fundary pipeline。
9. 确认模型生成的 SPARQL 通过现有校验。
10. 确认 Ontop 返回真实数据且 Agent 正确组织答案。

## 8. 可观测性

建议在加载 Catalog 时记录以下结构化字段，不记录 JWT 和完整 Catalog：

```text
fundary.pipeline_id
fundary.schema_id
fundary.compiler_version
fundary.ontology_sha256
fundary.mapping_sha256
fundary.capability_count
fundary.term_count
fundary.query_path_count
fundary.grpc_code
fundary.duration_ms
```

这样可以区分连接、授权、管道不存在、Catalog 无能力和下游 Ontop 查询失败。

## 9. 当前仓库适配说明

当前目录中的 Ontofly checkout 是 Go 服务，不包含上文示例中的
`backend/django_api` 或 Django settings。对应落点是：

| 目标 | 当前 Go 仓库位置 |
|---|---|
| 持久化 AgentDefinition | `internal/agentdsl/model/definition.go` |
| AgentDefinition DTO | `internal/agentdsl/dto/definition.go` |
| 工具运行时解析 | `internal/workflow/service/executor.go` 中的 `ontologyToolRuntime` |
| Runtime Capabilities | `internal/agentrun/dto/agent.go` |
| 进程配置 | `cmd/api/main.go` 的 `Config` 和 `loadConfig` |
| 环境变量示例 | `.env.example` |

如果直接在当前 Go 仓库实施，应生成 Go stub，并实现 Go
`FundaryPipelineClient`；整体边界和改动点不变，但“Python stub +
`fundary_client.py` + Django Settings”需要替换为 Go 等价实现。

当前 Go 版还需要把 client 注入 `workflow.Service`。因此在本 checkout 中，真实改动量
会略高于 100 行，不能按 Python 版文件数机械估算。

## 10. 已知风险和上线门槛

截至 2026-08-24，Fundary 的 `GetCapabilityCatalog` 服务实现中，RML 原文读取仍有
TODO；当前代码可能使用空 mapping 编译，从而返回 `term_count > 0` 但
`capability_count == 0` 的 Catalog。

所以接入完成不等于链路可验收。上线前必须确认 Fundary 已满足以下条件：

- `GetPipelineRML` 返回完整 R2RML，而不是空字符串。
- `GetCapabilityCatalog` 实际使用该 R2RML 编译。
- 已完成映射的测试管道返回 `capability_count > 0`。
- Catalog JSON 与 Ontofly 模型的契约测试通过。
- Pod 重启后测试管道仍存在，或明确接受当前环境的临时存储限制。

如果这些条件未满足，Ontofly 侧不应通过本地重编译或修改 Skill handler 来掩盖
Fundary 的 Catalog 产出问题；应在 Fundary 服务端修复契约实现。

## 11. 实施 Checklist

- [ ] 复制 `fundary.proto`。
- [ ] 生成并提交语言对应的 gRPC stub。
- [ ] 实现 Fundary client 和 JWT metadata 透传。
- [ ] 配置生产 TLS channel 和 RPC Grant。
- [ ] `AgentDefinition` 增加 `fundary_pipeline`。
- [ ] 创建、更新、发布和持久化流程保留该字段。
- [ ] 工具运行时加载并反序列化 Fundary Catalog。
- [ ] 保持现有 Skill、编译器、Ontop 和规则引擎不变。
- [ ] 增加单元测试和 Catalog 契约测试。
- [ ] 确认真实管道 `capability_count > 0`。
- [ ] 完成 Agent 问数端到端验收。
