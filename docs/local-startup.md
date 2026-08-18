# OntoFly 本地开发启动指南

## 环境概览

```
本地 Mac
├── Agent 服务     (localhost:8080) ─── JWT 认证连接 dev-109 AlitaSense Manager
├── 本体服务       (localhost:8081) ─── 作为 MCP 工具被 Agent 服务调用
├── 前端          (localhost:5173) ─── 开发模式直连 Agent 服务
└── port-forward  (localhost:8444) ─── 转发 Manager SSO/JWKS 端口

dev-109 集群 (10.12.0.9:6443)
├── alitasense-manager  (8080/8444/31000/8543) ─── SSO/JWT/Teiid/gRPC
├── Ontop endpoint      (10.99.9.234:8080)     ─── SPARQL 执行
└── Entity Match API    (125.122.155.169:8180)  ─── 企业消歧
```

## 前置条件

- Go 1.22+
- Python 3（用于前端静态服务）
- kubectl 已配置，kubeconfig：`/Users/zhuzi/Downloads/config`
- dev-109 集群网络可达

## 快速启动（真实认证模式）

```bash
# 终端 1：port-forward Manager SSO 端口（保持运行）
kubectl --kubeconfig /Users/zhuzi/Downloads/config \
  port-forward -n dev-109 svc/alitasense-manager 8444:8444

# 终端 2：本体服务
make run-ontology

# 终端 3：Agent 服务（带认证）
make run

# 终端 4：前端
make web
```

## 快速启动（免认证模式）

```bash
# 修改 .env: ALITASENSE_ENABLED=false
# 然后只需：
make run-ontology   # 终端 1
make run            # 终端 2
make web            # 终端 3
```

---

## 详细配置

### 1. 环境变量文件 `.env`

```bash
# 引用 OntoBiz 的 LLM 密钥
ONTOAGENT_DOTENV_PATH=/Users/zhuzi/GolandProjects/OntoBiz/.env

# 企业消歧 API
ONTOAGENT_ENTITY_MATCH_BASE_URL=http://125.122.155.169:8180
ONTOAGENT_ENTITY_MATCH_PATH=/api/open/data/macth_entity_list

# Ontop（dev-109 集群内服务）
ONTOP_BASE_URL=http://10.99.9.234:8080
ONTOP_QUERY_PATH=/sparql
ONTOP_TIMEOUT_SECONDS=120

# AlitaSense 认证（通过 port-forward 连接 dev-109 Manager）
ALITASENSE_ENABLED=true
ALITASENSE_SSO_ENDPOINT=https://localhost:8444/sso/applications
ALITASENSE_SSO_CA_FILE=/tmp/dev-109-manager-ca.crt
ALITASENSE_SSO_INSECURE=true
ALITASENSE_MANAGER_ORIGIN=https://localhost:8444
ALITASENSE_UPSTREAM_ORIGIN=http://localhost:8080
```

### 2. 首次准备：提取 Manager TLS 证书

port-forward 后，Manager 的自签证书需要保存到本地：

```bash
kubectl --kubeconfig /Users/zhuzi/Downloads/config \
  port-forward -n dev-109 svc/alitasense-manager 8444:8444 &
sleep 2

# 提取证书（只需执行一次）
echo | openssl s_client -connect localhost:8444 2>/dev/null \
  | openssl x509 -outform PEM > /tmp/dev-109-manager-ca.crt

# 验证 JWKS 可达
curl -sk "https://localhost:8444/sso/applications/keys" | python3 -m json.tool
```

### 2. Agent 服务配置 (`configs/app.json`)

已包含 MCP Server 配置，无需修改：

```json
{
  "mcp_servers": [
    {
      "id": "ontology-service",
      "transport": "http",
      "url": "http://localhost:8081/mcp",
      "api_key": "ontology-dev-key",
      "timeout_ms": 30000
    }
  ]
}
```

### 3. 本体服务配置 (`configs/ontology-service.json`)

已包含 Ontop 连接配置，通过环境变量覆盖：

```json
{
  "port": 8081,
  "api_key": "ontology-dev-key",
  "ontop": {
    "base_url": "${ONTOP_BASE_URL}",
    "query_path": "/sparql",
    "timeout_seconds": 120
  }
}
```

### 4. Kubeconfig（访问 dev-109 集群）

文件位置：`/Users/zhuzi/Downloads/config`

```bash
export KUBECONFIG=/Users/zhuzi/Downloads/config
kubectl get pods -n dev-109  # 验证连通性
```

---

## 启动步骤

### Step 1：启动本体服务

```bash
cd /Users/zhuzi/GolandProjects/ontofly
go run ./cmd/ontology
```

验证：
```bash
curl -s http://localhost:8081/health
# 期望：204 No Content

curl -s -X POST http://localhost:8081/mcp \
  -H "Content-Type: application/json" \
  -H "X-API-Key: ontology-dev-key" \
  -d '{"jsonrpc":"2.0","method":"tools/list","params":{},"id":1}' | python3 -m json.tool
# 期望：返回 3 个工具定义
```

### Step 2：启动 Agent 服务

```bash
cd /Users/zhuzi/GolandProjects/ontofly
go run ./cmd/api
```

验证：
```bash
curl -s http://localhost:8080/health
# 期望：{"status":"ok"}

curl -s http://localhost:8080/ui-catalog -H "X-API-Key: dev-api-key" | python3 -c "
import json, sys
data = json.load(sys.stdin)
for s in data.get('mcp_servers', []):
    print(f\"MCP: {s['id']} → {[t['id'] for t in s.get('tools', [])]}\")
"
# 期望：MCP: ontology-service → ['get_query_context', 'validate_sparql', 'execute_sparql']
```

### Step 3：启动前端

```bash
cd /Users/zhuzi/GolandProjects/ontofly/web
python3 -m http.server 5173
```

访问：http://localhost:5173

### Step 4：验证 AlitaSense 认证（可选）

如果 `ALITASENSE_ENABLED=true`，Agent 服务的业务路由需要有效的 JWT。
本地调试时可以通过 AlitaSense Manager 的同源页面访问，或临时关闭：

```bash
# 关闭认证（纯本地调试）
ALITASENSE_ENABLED=false go run ./cmd/api
```

---

## Makefile 新增目标

在 Makefile 中追加：

```makefile
run-ontology:
	go run ./cmd/ontology

run-all:
	@echo "启动本体服务..."
	@go run ./cmd/ontology &
	@sleep 2
	@echo "启动 Agent 服务..."
	@go run ./cmd/api &
	@sleep 2
	@echo "启动前端..."
	@cd web && python3 -m http.server 5173 &
	@echo "全部启动完成"
	@echo "  Agent:    http://localhost:8080"
	@echo "  本体服务: http://localhost:8081"
	@echo "  前端:     http://localhost:5173"
	@wait
```

---

## 认证模式说明

| 模式 | 环境变量 | 行为 |
|------|---------|------|
| 本地开发（无认证） | `ALITASENSE_ENABLED=false`（默认） | 所有请求直接通过，用 `X-API-Key: dev-api-key` |
| 连接 dev-109 认证 | `ALITASENSE_ENABLED=true` | 业务路由需要 Manager 注入的 EdDSA JWT |

连接 dev-109 认证时的访问路径：
```
浏览器 → https://alita-manager-dev-109.base.trustbe.cn (登录)
       → 首页看到 OntoFly 应用卡片
       → 新标签页打开 /apps/ontofly/
       → Manager 代理到你的 ALITASENSE_UPSTREAM_ORIGIN (localhost:8080)
       → 每个请求带 JWT
```

> **注意**：本地 `localhost:8080` 需要从 Manager 可达。如果 Manager 在集群内，
> 需要配置 `ALITASENSE_UPSTREAM_ORIGIN` 为你本机在集群网络中的可达地址，
> 或者通过 kubectl port-forward 反向暴露。

---

## 常见问题

### Q: 本体服务启动报 Ontop 连接失败？
本体服务启动时不主动连 Ontop，只有执行 `execute_sparql` 时才连。确保 Ontop 地址可达：
```bash
curl -s http://10.99.9.234:8080/sparql -d "query=SELECT 1" 2>&1 | head -5
```
如果不可达，通过 port-forward：
```bash
kubectl --kubeconfig /Users/zhuzi/Downloads/config port-forward -n dev-109 svc/ontop 8082:8080 &
# 然后改 ONTOP_BASE_URL=http://localhost:8082
```

### Q: Agent 服务报 MCP 连接失败？
确保本体服务先启动且健康：
```bash
curl -s http://localhost:8081/health  # 应返回 204
```

### Q: 前端调用 /api/ontologies 返回 401？
`ALITASENSE_ENABLED=true` 时所有业务路由需要 JWT。本地调试建议先关闭认证。

### Q: 工作流执行时 get_query_context 返回空？
确保已通过 `/ontologies` ingest 了本体文件。可用现有种子数据验证：
```bash
curl -s http://localhost:8081/ontologies -H "X-API-Key: ontology-dev-key" | python3 -m json.tool
```
