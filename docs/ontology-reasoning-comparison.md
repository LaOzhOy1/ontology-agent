# 推理方案对比：按需实现 vs. 完整 OWL

## TL;DR

| 维度 | 场景1-3（按需实现） | 完整 OWL（Jena等） |
|------|-------------------|-------------------|
| **推理范围** | 只推导需要的规则（3-5条） | 推导所有 OWL RL 规则（~100条） |
| **推理时机** | 编译时（100-500ms） | 摄取时（一次性，秒级） |
| **推理输出** | 内存中的数据结构 | 物化三元组（可持久化） |
| **适用场景** | **验证**映射正确性 | **扩充**本体知识 |
| **复杂度** | 线性/多项式 | 指数级（取决于本体） |
| **成本** | 低（200-350行代码） | 高（架构变更+外部依赖） |

---

## 方案A：场景1-3（按需实现）

### 推理范围：只推导**验证需要的规则**

```go
// 场景1：subPropertyOf 传递
// 用途：验证 R2RML 谓词映射是否符合本体约束
func propertyIsOrExtends(propURI, target string, ...) bool {
    // 只检查 A 是否是 B 的子属性（用于 domain/range 验证）
    // 不生成新三元组
}

// 场景2：equivalentClass
// 用途：验证等价类在映射中是否互相替换
func classesAreEquivalent(class1, class2 string, ...) bool {
    // 只检查两个类是否等价
    // 不物化所有等价关系
}

// 场景3：propertyChain（有限深度）
// 用途：推导多跳查询路径
func deriveChainPaths(chains []PropertyChain, maxDepth int) []QueryPath {
    // 只生成 depth <= maxDepth 的路径
    // 不递归生成所有可能路径
}
```

### 推理时机：**编译时**（实时）

```
用户调用 Service.Ingest
  ↓
parseOntology (解析 Turtle) ← 只提取需要的属性
  ↓
compileCapabilityCatalog ← 这里推理（内存中）
  ├─ classIsOrExtends (场景1)
  ├─ propertyIsOrExtends (新增)
  ├─ classesAreEquivalent (新增)
  └─ deriveChainPaths (新增)
  ↓
生成 CapabilityCatalog ← 推理结果内嵌在这里
  ↓
存储到 ArtifactStore
```

**特点**：
- ✅ 推理结果是**中间数据结构**（Go struct），不生成三元组
- ✅ 每次摄取都重新推理（无缓存依赖）
- ✅ 推理逻辑与编译器紧耦合（一个函数调用）
- ⚠️ 只能用于**验证映射**，不能用于**查询推理**

### 推理输出：**验证结果** + **派生路径**

```json
{
  "capabilities": [
    {
      "id": "capability:company",
      "subject_class_uri": "Company",
      "projections": [
        {"predicate_uri": "hasEmployee", ...}
      ],
      "query_paths": [
        {
          "id": "path:employee",
          "predicate_uri": "hasEmployee",
          "verified": true  // ← 这是推理的结果
        },
        {
          "id": "path:descendant",
          "predicate_uri": "hasDescendant",
          "derived_from_chain": ["hasChild", "hasChild"],  // ← 场景3
          "verified": true
        }
      ]
    }
  ]
}
```

**没有生成的东西**：
- ❌ 没有新的 `<Company> rdf:type <Organization>` 三元组
- ❌ 没有扩充的本体知识图谱
- ❌ 不能用于 SPARQL 查询（Ontop 看不到这些推理）

---

## 方案B：完整 OWL（Apache Jena）

### 推理范围：推导**所有 OWL RL 规则**

Jena 的 OWL RL 推理器会应用 ~100+ 条规则，包括：

```turtle
# 规则示例（Jena 自动应用）

# 1. 类层次传播
Company rdfs:subClassOf Organization .
Organization rdfs:subClassOf LegalEntity .
→ 推导：Company rdfs:subClassOf LegalEntity .

# 2. 实例类型继承
<tencent> rdf:type Company .
→ 推导：<tencent> rdf:type Organization .
→ 推导：<tencent> rdf:type LegalEntity .

# 3. 属性层次传播
hasEmployee rdfs:subPropertyOf hasMember .
<tencent> hasEmployee <pony> .
→ 推导：<tencent> hasMember <pony> .

# 4. 等价类推导
Company owl:equivalentClass Enterprise .
<tencent> rdf:type Company .
→ 推导：<tencent> rdf:type Enterprise .

# 5. 逆属性
hasParent owl:inverseOf hasChild .
<alice> hasParent <bob> .
→ 推导：<bob> hasChild <alice> .

# 6. 传递属性
locatedIn rdf:type owl:TransitiveProperty .
<office> locatedIn <city> .
<city> locatedIn <country> .
→ 推导：<office> locatedIn <country> .

# 7. 属性链
locatedIn owl:propertyChainAxiom ( partOf locatedIn ) .
<branch> partOf <company> .
<company> locatedIn <beijing> .
→ 推导：<branch> locatedIn <beijing> .

# 8. 对称属性
friendOf rdf:type owl:SymmetricProperty .
<alice> friendOf <bob> .
→ 推导：<bob> friendOf <alice> .

# 9. 函数属性（唯一值）
hasCEO rdf:type owl:FunctionalProperty .
<tencent> hasCEO <pony> .
<tencent> hasCEO <other> .
→ 推导：<pony> owl:sameAs <other> . （或报错）

# 10. 不相交类检测
Company owl:disjointWith Person .
<entity> rdf:type Company .
<entity> rdf:type Person .
→ 推导：矛盾（可选择报错或标记不一致）
```

**推导规模**：
- 如果本体有 100 个类、500 个属性、10 层继承
- Jena 可能生成 **10,000+ 条推导三元组**（取决于本体复杂度）

### 推理时机：**摄取时**（离线）

```
用户调用 Service.Ingest
  ↓
存储原始 Turtle 到临时文件
  ↓
调用 Jena Reasoner (HTTP API / JNI) ← 耗时：秒级
  ├─ 加载本体
  ├─ 应用 100+ 条 OWL RL 规则
  ├─ 生成物化三元组（可能 10,000+ 条）
  └─ 返回推理后的图谱
  ↓
存储到 GraphStore（完整图谱） ← **这一步是关键**
  ↓
compileCapabilityCatalog ← 这里**不推理**
  ├─ 直接读取 GraphStore
  └─ 所有 subClassOf/domain/range 都已物化
  ↓
生成 CapabilityCatalog
```

**特点**：
- ✅ 推理结果是**物化三元组**（N-Triples/Turtle 格式）
- ✅ 推理只做一次，结果持久化到 GraphStore
- ✅ 推理逻辑与编译器解耦（外部服务）
- ✅ 推理结果可用于 **SPARQL 查询**（Ontop 可直接访问）

### 推理输出：**扩充后的知识图谱**

#### 摄取前（原始本体）
```turtle
# ontology.ttl (100 行)
Company rdfs:subClassOf Organization .
Organization rdfs:subClassOf LegalEntity .
hasEmployee rdfs:domain Organization .
```

#### 摄取后（推理 + 物化）
```turtle
# GraphStore 存储（可能 1000+ 行）

# 原始三元组（保留）
Company rdfs:subClassOf Organization .
Organization rdfs:subClassOf LegalEntity .
hasEmployee rdfs:domain Organization .

# 推导三元组（新增）
Company rdfs:subClassOf LegalEntity .         # ← 传递性
hasEmployee rdfs:domain Company .             # ← domain 向下传播
hasEmployee rdfs:domain LegalEntity .         # ← domain 向上传播
LegalEntity rdfs:subClassOf owl:Thing .       # ← 顶层类
Company rdf:type owl:Class .                  # ← 元数据
hasEmployee rdf:type owl:ObjectProperty .     # ← 属性类型

# 如果有实例数据，还会推导实例类型
<tencent> rdf:type Company .                  # 原始
<tencent> rdf:type Organization .             # ← 推导
<tencent> rdf:type LegalEntity .              # ← 推导
<tencent> rdf:type owl:Thing .                # ← 推导
```

**编译器读取时**：
```go
// 在 compileCapabilityCatalog 中，不再需要 classIsOrExtends
// 因为 GraphStore 已经有：
//   Company rdfs:subClassOf Organization (原始)
//   Company rdfs:subClassOf LegalEntity (推导)

// 验证 domain/range 时，直接查询 GraphStore：
domainClasses := graphStore.Query("SELECT ?class WHERE { hasEmployee rdfs:domain ?class }")
// 返回：[Organization, Company, LegalEntity] ← 都是物化的
```

---

## 关键区别总结

### 1. **推理是否生成新知识**

| 方案 | 生成新知识？ | 示例 |
|------|-------------|------|
| 场景1-3 | ❌ 否（只验证） | `classIsOrExtends("Company", "LegalEntity")` → `true`（返回布尔值） |
| 完整 OWL | ✅ 是（物化） | 生成三元组：`Company rdfs:subClassOf LegalEntity .` |

### 2. **推理结果的可见性**

| 方案 | SPARQL 可见？ | compileCapabilityCatalog 可见？ | 外部工具可见？ |
|------|--------------|-------------------------------|--------------|
| 场景1-3 | ❌ 否 | ✅ 是（内存中） | ❌ 否 |
| 完整 OWL | ✅ 是（GraphStore） | ✅ 是（读取 GraphStore） | ✅ 是（标准 RDF） |

### 3. **推理范围的控制**

**场景1-3**：精准控制，只推导需要的规则

```go
// 示例：只实现 subPropertyOf，不实现 equivalentClass
func validateDomain(propURI, classURI string) bool {
    // 只检查属性层次，不检查类等价
    for _, domain := range terms[propURI].Domains {
        if propertyIsOrExtends(classURI, domain) { // ← 只用场景1
            return true
        }
    }
    return false
}
```

**完整 OWL**：全量推理，无法选择性关闭

```
Jena Reasoner 会推导：
✅ subPropertyOf
✅ equivalentClass
✅ inverseOf
✅ transitiveProperty
✅ propertyChain
✅ ... (所有 OWL RL 规则)

↓
如果你只需要 subPropertyOf，但 Jena 会推导所有规则
→ 性能开销更大
→ GraphStore 存储更多数据
→ 无法"关闭"不需要的规则（除非自己写规则集）
```

### 4. **性能特征**

#### 场景1-3（编译时推理）

```
摄取耗时：
  解析 Turtle: 50ms
  编译 + 推理: 100-500ms  ← 每次摄取都执行
  存储 artifacts: 50ms
  ─────────────────────
  总计: 200-600ms

运行时查询：
  从 ArtifactStore 加载 CapabilityCatalog: < 10ms
  验证 SPARQL: < 1ms (内存查找)
```

#### 完整 OWL（摄取时推理）

```
摄取耗时：
  解析 Turtle: 50ms
  调用 Jena 推理: 2-10秒  ← 一次性，但很慢
  物化三元组写入 GraphStore: 1-5秒
  编译 (无推理): 50ms
  ─────────────────────
  总计: 3-15秒

运行时查询：
  从 ArtifactStore 加载 CapabilityCatalog: < 10ms
  验证 SPARQL: < 1ms (读取物化结果)
  ─────────────────────
  首次摄取慢，运行时性能一致
```

**关键差异**：
- 场景1-3：摄取快（< 1秒），每次摄取都推理
- 完整 OWL：摄取慢（秒级），但推理结果可复用（GraphStore 持久化）

### 5. **适用场景**

#### 场景1-3 适合：

✅ **只需要验证 R2RML 映射**
- 检查 domain/range 是否匹配
- 推导有限深度的查询路径
- 不需要在 SPARQL 查询中使用推理结果

✅ **本体设计简单**
- 少量类层次（< 5 层）
- 少量属性链（< 10 条）
- 不使用复杂 OWL 构造（不相交类、基数约束等）

✅ **摄取频率高**
- 本体经常更新
- 需要快速摄取（< 1秒）

#### 完整 OWL 适合：

✅ **需要在查询中使用推理**
- 用户查询：`SELECT ?x WHERE { ?x rdf:type Organization }`
- 期望返回：所有 `Company` 实例（因为 `Company rdfs:subClassOf Organization`）
- **场景1-3 无法支持**：Ontop 看不到内存中的推理结果

✅ **本体设计复杂**
- 深层类层次（10+ 层）
- 大量等价类/属性
- 使用了属性链、传递属性、逆属性等

✅ **需要一致性检查**
- 检测不相交类冲突
- 验证函数属性唯一性
- OWL DL 完整性验证

✅ **摄取频率低**
- 本体很少更新（每月/每季度）
- 可以接受秒级摄取延迟

---

## 架构对比图

### 方案A：场景1-3（按需实现）

```
┌─────────────────────────────────────────────────┐
│ Service.Ingest                                  │
│  ↓                                              │
│ parseOntology (提取 SuperClasses/SuperProperties)│
│  ↓                                              │
│ compileCapabilityCatalog                        │
│  ├─ classIsOrExtends (场景1)                   │
│  ├─ propertyIsOrExtends (场景2)                │
│  └─ deriveChainPaths (场景3)                   │
│  ↓                                              │
│ CapabilityCatalog {                             │
│   terms: [...],                                 │
│   capabilities: [...],                          │
│   query_paths: [...] ← 推理结果在这里           │
│ }                                               │
│  ↓                                              │
│ ArtifactStore (capabilities.json)               │
└─────────────────────────────────────────────────┘
                    ↓
┌─────────────────────────────────────────────────┐
│ Runtime (Agent 查询)                            │
│  ↓                                              │
│ 加载 CapabilityCatalog                          │
│  ↓                                              │
│ validateCompiledCapabilityQuery                 │
│  ├─ 检查 capability_id                         │
│  ├─ 检查 query_paths ← 使用推理结果            │
│  └─ 验证 SPARQL                                │
└─────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────┐
│ Ontop (SPARQL 查询引擎)                         │
│  ↓                                              │
│ 只看到原始本体 ← **看不到推理结果**             │
└─────────────────────────────────────────────────┘
```

### 方案B：完整 OWL（Jena）

```
┌─────────────────────────────────────────────────┐
│ Service.Ingest                                  │
│  ↓                                              │
│ 调用 Jena Reasoner (HTTP/JNI)                   │
│  ├─ 应用 100+ OWL RL 规则                      │
│  └─ 生成物化三元组                              │
│  ↓                                              │
│ GraphStore (扩充后的图谱) ← **关键**            │
│  ├─ 原始三元组                                 │
│  └─ 推导三元组 (10,000+)                      │
│  ↓                                              │
│ compileCapabilityCatalog                        │
│  ├─ 直接读取 GraphStore (无推理)               │
│  └─ 所有关系都已物化                           │
│  ↓                                              │
│ CapabilityCatalog                               │
│  ↓                                              │
│ ArtifactStore                                   │
└─────────────────────────────────────────────────┘
                    ↓
┌─────────────────────────────────────────────────┐
│ Runtime (Agent 查询)                            │
│  ↓                                              │
│ 加载 CapabilityCatalog                          │
│  ↓                                              │
│ validateCompiledCapabilityQuery                 │
│  └─ 验证 SPARQL                                │
└─────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────┐
│ Ontop (SPARQL 查询引擎)                         │
│  ↓                                              │
│ 连接到 GraphStore ← **看到所有推理结果**        │
│  ↓                                              │
│ 用户查询: SELECT ?x WHERE { ?x rdf:type Org }   │
│  ↓                                              │
│ 返回: Company 实例 ← **推理让这成为可能**       │
└─────────────────────────────────────────────────┘
```

---

## 决策矩阵

### 何时选择场景1-3（按需实现）？

| 需求 | 优先级 |
|------|--------|
| ✅ 只需要验证 R2RML 映射 | **高** |
| ✅ 不需要 SPARQL 查询中的推理 | **高** |
| ✅ 摄取速度优先（< 1秒） | **中** |
| ✅ 避免外部依赖（JVM/Jena） | **中** |
| ✅ 本体设计简单 | **中** |
| ⚠️ 未来可能需要更多推理规则 | 低（可逐步扩展） |

### 何时选择完整 OWL（Jena）？

| 需求 | 优先级 |
|------|--------|
| ✅ 需要 SPARQL 查询中的推理 | **关键** |
| ✅ 本体使用了复杂 OWL 构造 | **高** |
| ✅ 需要一致性检查 | **高** |
| ✅ 需要推理实例数据 | **高** |
| ⚠️ 可以接受秒级摄取延迟 | 中 |
| ⚠️ 可以接受外部依赖 | 中 |

---

## 混合方案：渐进式演进

**推荐路径**：

### 阶段1（当前）：最小推理
- ✅ 只有 `classIsOrExtends`
- ✅ 验证 R2RML domain/range
- ✅ 摄取 < 100ms

### 阶段2（按需）：场景1-3
- ✅ 添加 `propertyIsOrExtends`（场景1）
- ✅ 添加 `equivalentClass` 支持（场景2）
- ✅ 添加有限深度 `propertyChain`（场景3）
- ✅ 摄取 < 500ms

### 阶段3（未来）：外部推理器
- ⚠️ 只有当**用户需要在 SPARQL 查询中使用推理**时才启动
- ⚠️ 集成 Jena Fuseki（Docker 部署）
- ⚠️ 摄取变慢（秒级），但解锁完整 OWL 能力

**关键判断标准**：
> "用户是否会写出 `SELECT ?x WHERE { ?x rdf:type Organization }` 并期望返回 `Company` 实例？"
> 
> - **否** → 场景1-3 足够
> - **是** → 必须用完整 OWL

---

## 总结

**场景1-3**：
- 推理是**编译器的内部逻辑**
- 用于**验证映射正确性**
- 推理结果是**布尔值 + 派生路径**
- 不扩充本体知识
- 快速、轻量、可控

**完整 OWL**：
- 推理是**独立的预处理步骤**
- 用于**扩充本体知识**
- 推理结果是**物化三元组**
- 可用于 SPARQL 查询
- 慢速、重量、全量

**类比**：
- 场景1-3 = 编译器的**类型检查器**（只验证，不生成代码）
- 完整 OWL = **预处理器**（生成新代码，持久化到文件）
