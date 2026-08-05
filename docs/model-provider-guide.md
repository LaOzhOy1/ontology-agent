# 模型 Provider 接入与配置规范

本文档是 OntoFly 模型接入的强制规范。目标是让模型目录、参数能力、运行适配和前端表单保持单一来源，避免在 Go、JavaScript 和部署环境中重复维护模型元数据。

## 1. 配置边界

模型相关配置分为四类，禁止混放：

| 类型 | 存放位置 | 内容 |
|---|---|---|
| Provider 公共元数据 | `configs/model_providers/*.yaml` | 模型 ID、默认模型、参数规则、能力、环境变量名称、发现规则 |
| 凭据和部署覆盖 | 进程环境变量或根目录 `.env` | API Key、Base URL、部署默认模型 |
| Agent 实例配置 | Agent DSL 和定义存储 | `provider`、`model_id`、`system_prompt`、`temperature`、工具绑定 |
| 服务运行配置 | `configs/app.json` | HTTP、存储、并发、MCP、Provider 清单目录 |

Provider YAML 只能保存环境变量名称，禁止写入 API Key、Token 或其他凭据值。

## 2. 单一来源规则

以下内容只能在 Provider YAML 中声明：

- Provider ID、展示名称和排序；
- Adapter 协议类型；
- 参考模型目录和默认模型；
- 模型能力；
- `temperature` 等可编辑参数的范围和默认值；
- 厂商 `/models` 的包含、排除规则；
- 主环境变量及有条件的兼容变量。

禁止在以下位置新增模型 ID 数组或参数范围：

- `web/*.js`；
- Provider Adapter 的 Go 源码；
- `/model-providers` Handler；
- `configs/app.json`。

前端必须消费 `GET /model-providers`，不得自行推断厂商模型能力。

## 3. 目录与职责

```text
configs/model_providers/
  deepseek.yaml

internal/modelprovider/
  manifest.go            YAML 加载、校验、环境解析
  registry.go            Provider 注册、查找和 DSL 选择校验
  http.go                `/model-providers` 非敏感目录接口
  anthropic/messages.go  Anthropic Messages 协议
  openai/responses.go    OpenAI Responses 协议
  deepseek/chat.go       DeepSeek Chat Completions 协议

internal/agentrun/
  service/               会话、工具循环和调用过程编排
```

当前启用清单只有 `deepseek.yaml`。Anthropic 与 OpenAI Adapter 源码作为未启用的扩展实现保留；没有对应 Manifest 时不会进入运行注册表、`/model-providers` 或前端下拉框。

`agentrun` 不得包含厂商 HTTP 请求结构；厂商适配器不得负责工作流调度、会话持久化或工具执行。

启用流式能力的 Chat Provider 默认发起厂商流式请求，并通过 `InvokeRequest.OnTextDelta` 向运行时回传文本片段。Adapter 仍必须拼接并返回完整 `RunAgentResponse.Text`；增量回调只用于实时展示，不能代替节点最终输出、会话持久化或调用日志。工具调用分片必须在 Adapter 内按厂商协议组装完成后再交给工具循环；进入下一轮模型调用前，运行时通过 `OnTextReset` 丢弃工具选择轮的临时文本。推理过程字段不得作为回答文本透传。

厂商流只有收到 `[DONE]` 或受支持的完成原因（`stop`、`tool_calls`）才能成功。部分内容后直接 EOF、流内错误、`length`、内容过滤或未知完成原因都必须使节点失败，禁止把截断文本写入 Session、End 输出或调用日志。

## 4. Manifest 约束

每个清单至少包含：

```yaml
id: provider-id
label: Provider Label
order: 10
adapter: responses

endpoint:
  default_base_url: https://provider.example/v1
  api_key_env: PROVIDER_API_KEY
  base_url_env: PROVIDER_BASE_URL
  default_model_env: PROVIDER_MODEL

default_model: model-id

discovery:
  include_patterns: ['^model-']
  exclude_patterns: ['(?i)(audio|embedding)']

models:
  - id: model-id
    capabilities: { tools: true, reasoning: false, streaming: true }
    parameters:
      temperature: { supported: true, type: number, min: 0, max: 2, step: 0.1, default: 0.3 }
```

启动时会校验：

- Provider 和模型 ID 不为空且不重复；
- 默认模型必须存在于参考模型目录；
- Adapter、默认 Base URL 和 API Key 环境变量名称必须存在；
- 参数范围合法；
- 模型发现正则可以编译。

任一清单无效时 API 必须启动失败，不能静默跳过。

## 5. 模型发现与元数据合并

当 Provider 未配置凭据时，接口返回 YAML 参考模型，`model_source=reference_yaml`。

当 Provider 已配置时：

1. 调用厂商 `/models`；
2. 应用 Manifest 的发现过滤规则；
3. 已在 YAML 中声明的模型合并完整参数和能力；
4. 厂商返回的新模型标记为 `metadata_source=vendor_default`；
5. 未知模型只使用保守请求参数，禁止自动发送 `temperature` 等可选字段；
6. 发现失败时回退到 YAML，并返回 `discovery_error`。

## 6. 新增 Provider 流程

1. 在 `configs/model_providers` 新增清单并声明环境变量契约；
2. 在 `internal/modelprovider/<provider>` 实现 `modelprovider.Provider`；
3. 在 `cmd/api` 的组合根注册对应 Adapter 类型；
4. 增加请求序列化、响应解析、工具调用、模型发现测试；
5. 增加 Manifest 加载和 DSL 校验测试；
6. 执行 `go test ./...` 和 `node --check web/app.js`；
7. 具备测试凭据时执行一次不输出密钥的真实最小调用；
8. 更新 `.env.example` 和本规范中的 Provider 列表。

前端不需要为新 Provider 增加模型数组；接口加载成功后应自动出现新的 Provider 和模型字段。

## 7. 安全规则

- 不在源码、YAML、测试夹具、日志和错误响应中输出 API Key；
- `.env` 必须被 Git 忽略；
- 测试只使用占位密钥；
- 厂商错误可以返回状态和消息，但不得包含请求头；
- 外部 `.env` 使用 `ONTOAGENT_DOTENV_PATH` 引用，避免复制共享密钥；
- Provider 未配置时不得伪造成功响应；未提供 Manifest 的 Adapter 不得被组合根隐式注册。

## 8. API 契约

`GET /model-providers` 返回非敏感信息：

```json
{
  "providers": [
    {
      "id": "deepseek",
      "label": "DeepSeek",
      "adapter": "chat_completions",
      "api_key_env": "DEEPSEEK_API_KEY",
      "configured": false,
      "default_model": "deepseek-v4-flash",
      "model_source": "reference_yaml",
      "models": [
        {
          "id": "deepseek-v4-flash",
          "capabilities": { "tools": true, "reasoning": true, "streaming": true },
          "metadata_source": "manifest"
        }
      ]
    }
  ]
}
```

接口新增字段应保持向后兼容；删除或改变字段类型时必须同步更新 Web 和 Handler 测试。
