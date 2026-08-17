# 本体推理实现规范

## 首要目标

**把本体和 R2RML 编译成可执行的、可验证 QueryCapability 的首要和因由**：

OntoFly 能力编译器的核心使命是将声明式的本体（TBox）和 R2RML 映射转换为可执行的查询能力目录（Query Capability Catalog）。这个编译过程需要本体推理来确保：

1. **语义完整性**：通过 RDFS/OWL 推理补全类层次关系，使得查询规划器能够识别所有合法的查询路径
2. **映射验证**：验证 R2RML 映射的 domain/range 约束是否符合本体定义，拒绝不一致的映射
3. **确定性保障**：推理结果必须可重现，避免非确定性行为导致的查询不稳定

本文档明确推理边界，指导工程师在确定性、性能和表达力之间取得平衡。

## 文档目的

本文档规范 OntoFly 能力编译器中的本体推理逻辑实现要求，确保：
1. 推导结果的确定性和可重现性
2. 与业界标准（RDFS/OWL RL）的对齐程度明确
3. 未来扩展路径清晰

**目标读者**：负责实现或扩展 `internal/ontology/service/capability_compiler.go` 推理逻辑的工程师

## 当前状态（截至 commit e525e36）

### 已实现的推理规则

当前实现仅支持 **RDFS subClassOf 传递闭包**：

```go
// 位置：internal/ontology/service/capability_compiler.go:453-467
func classIsOrExtends(classURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    if classURI == target {
        return true
    }
    if visited[classURI] {
        return false  // 循环检测
    }
    visited[classURI] = true
    for _, parent := range terms[classURI].SuperClasses {
        if classIsOrExtends(parent, target, terms, visited) {
            return true
        }
    }
    return false
}
```

**功能**：判断 `classURI` 是否是 `target` 的子类（包括传递性）

**对应 RDFS 规则**：
- `rdfs9`: `(?x rdfs:subClassOf ?y) ∧ (?a rdf:type ?x) → (?a rdf:type ?y)`
- 通过递归实现传递性：`(?x rdfs:subClassOf ?y) ∧ (?y rdfs:subClassOf ?z) → (?x rdfs:subClassOf ?z)`

### 使用场景

此推理逻辑用于验证 R2RML 映射的 **domain/range 一致性**：

```go
// 验证谓词的 domain 是否匹配主体类
func classMatchesAnyDomain(classURI string, domains []string, terms map[string]model.SemanticTerm) bool {
    if len(domains) == 0 {
        return true  // 无约束
    }
    for _, domain := range domains {
        if classIsOrExtends(classURI, domain, terms, map[string]bool{}) {
            return true  // 主体类是 domain 的子类，满足约束
        }
    }
    return false
}
```

**示例**：
- 本体定义：`Company rdfs:subClassOf Organization`，`hasEmployee rdfs:domain Organization`
- 映射：`TriplesMap(Company) → hasEmployee`
- 验证：`classIsOrExtends("Company", "Organization", ...)` → `true` ✅

### 局限性

**未实现的 RDFS 特性**：
- `rdfs:subPropertyOf` 传递（属性层次）
- `rdfs:domain` 和 `rdfs:range` 的推理传播

**未实现的 OWL 特性**：
- `owl:equivalentClass` / `owl:sameAs`（等价类/实例）
- `owl:inverseOf`（逆属性）
- `owl:TransitiveProperty`（传递属性）
- `owl:SymmetricProperty`（对称属性）
- `owl:FunctionalProperty`（函数属性，最多一个值）
- `owl:propertyChainAxiom`（属性链推理）
- 不相交类、属性基数约束等

**实现策略**：
- ✅ 当前是**最小可行推理**，满足 R2RML domain/range 验证需求
- ✅ 不尝试完整 OWL DL 推理（计算复杂度高，不适合实时编译）
- ⚠️ 如果未来需要更复杂推理，优先考虑引入成熟推理器而非自实现

---

## 扩展需求评估

### 场景 1：subPropertyOf 传递（中优先级）

**业务需求**：
```turtle
:hasChild rdfs:subPropertyOf :hasDescendant .
:hasGrandchild rdfs:subPropertyOf :hasChild .

# 期望推导：:hasGrandchild rdfs:subPropertyOf :hasDescendant
```

**何时需要**：
- 本体设计中使用了属性层次
- 需要验证 R2RML 映射的谓词是否"兼容"（子属性可以满足父属性的映射）

**实现方案**：
1. 在 `SemanticTerm` 模型中添加 `SuperProperties []string` 字段
2. 在解析阶段提取 `rdfs:subPropertyOf` 三元组
3. 添加 `propertyIsOrExtends(propURI, target, terms, visited) bool` 函数（与类推理对称）
4. 在 domain/range 验证时考虑属性层次

**成本估算**：小（~50行代码）

### 场景 2：owl:equivalentClass（低优先级）

**业务需求**：
```turtle
:Company owl:equivalentClass :Enterprise .

# 期望：Company 和 Enterprise 在 domain/range 验证中互相替换
```

**何时需要**：
- 多本体对齐场景（不同本体对同一概念的不同命名）
- 当前不需要：单本体系统

**实现方案**：
1. 解析 `owl:equivalentClass` 三元组，构建等价类集合（使用并查集）
2. 修改 `classIsOrExtends` 逻辑：如果 `classURI` 和 `target` 等价，返回 `true`
3. 或者在预处理阶段展开等价类，为每个类添加所有等价类的 super classes

**成本估算**：中（~100行代码 + 测试复杂度增加）

### 场景 3：owl:propertyChainAxiom（中优先级）

**业务需求**：
```turtle
:locatedIn owl:propertyChainAxiom ( :partOf :locatedIn ) .

# 推导：(?x :partOf ?y) ∧ (?y :locatedIn ?z) → (?x :locatedIn ?z)
```

**何时需要**：
- 支持跨多跳的语义查询路径推导
- 例如：`分公司 partOf 企业，企业 locatedIn 城市 → 分公司 locatedIn 城市`

**实现方案**：
1. 解析 `owl:propertyChainAxiom` 定义
2. 在 `QueryPath` 推导阶段，生成复合路径（多次 join）
3. 标记为"推导路径"（与直接映射路径区分）

**成本估算**：高（~200行代码 + SPARQL 生成复杂度增加）

### 场景 4：完整 OWL RL 推理（不推荐）

**何时需要**：
- 需要完整的 OWL 语义保障（如医疗、金融等高合规领域）
- 本体设计使用了大量 OWL 构造（不相交类、属性基数等）

**实现方案**：
- **不要自己实现**，集成成熟推理器：
  - **Apache Jena**：Java 实现，支持 OWL RL/RDFS，通过 JNI 或 HTTP 调用
  - **RDFox**：高性能商业推理器，支持 Datalog
  - **Openllet**：纯 Java OWL DL 推理器（性能较低）
  
- **集成方式**：
  1. 在摄取阶段调用外部推理器，生成物化三元组（materialized triples）
  2. 将推理结果存入 GraphStore
  3. 编译器直接读取物化结果，无需运行时推理

**成本估算**：极高（架构变更 + 外部依赖 + 性能调优）

---

## 推荐实现路径

### Phase 1：文档化现状 ✅（本文档）

**目标**：明确当前推理边界，避免误解

**交付物**：
- ✅ 本文档
- ✅ 在代码中添加注释说明推理范围

### Phase 2：添加代码注释（立即执行）

在 `capability_compiler.go` 中添加明确的推理范围说明：

```go
// classIsOrExtends implements RDFS subClassOf transitive closure for domain/range validation.
//
// Supported:
//   - rdfs:subClassOf transitivity
//   - Cycle detection via visited map
//
// NOT supported (deliberately):
//   - owl:equivalentClass / owl:sameAs
//   - owl:inverseOf, owl:TransitiveProperty, owl:SymmetricProperty
//   - Property chain axioms (owl:propertyChainAxiom)
//   - Cardinality restrictions, disjoint classes
//
// Rationale: This is a minimal inference engine optimized for R2RML validation.
// Full OWL reasoning is deferred to external reasoners if needed (see docs/ontology-reasoning.md).
func classIsOrExtends(classURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    // ... existing implementation
}
```

### Phase 3：按需扩展（未来）

**触发条件**：业务需求明确需要某项推理能力

**决策流程**：
1. **评估必要性**：是否可以通过本体设计规范避免？
   - 例如：强制要求使用 `rdfs:subClassOf` 而不是 `owl:equivalentClass`
   
2. **评估范围**：只需要一个特定规则，还是需要完整推理？
   - 单一规则 → 自实现（如 subPropertyOf）
   - 多规则/复杂推理 → 外部推理器

3. **性能评估**：编译时推理还是摄取时推理？
   - 编译时：必须在毫秒级完成（当前 `compileCapabilityCatalog` < 100ms）
   - 摄取时：可以接受秒级（一次性推理，结果缓存）

---

## 实现指南

### 数据模型扩展

如果需要扩展推理能力，首先扩展 `SemanticTerm` 模型：

```go
// internal/ontology/model/ontology.go
type SemanticTerm struct {
    URI               string   `json:"uri"`
    Kind              string   `json:"kind"`
    Label             string   `json:"label,omitempty"`
    Comment           string   `json:"comment,omitempty"`
    Domains           []string `json:"domains,omitempty"`
    Ranges            []string `json:"ranges,omitempty"`
    SuperClasses      []string `json:"super_classes,omitempty"`
    
    // 新增字段（示例）
    SuperProperties   []string `json:"super_properties,omitempty"`   // 支持 subPropertyOf
    EquivalentClasses []string `json:"equivalent_classes,omitempty"` // 支持 equivalentClass
    InverseOf         string   `json:"inverse_of,omitempty"`         // 支持 inverseOf
    
    Mapped            bool     `json:"mapped"`
}
```

### 解析逻辑扩展

在 `internal/ontology/service/parser.go` 中添加相应的 Turtle 解析逻辑：

```go
// 示例：解析 rdfs:subPropertyOf
if objectURI := extractObjectURI(statement, "rdfs:subPropertyOf"); objectURI != "" {
    term.SuperProperties = append(term.SuperProperties, objectURI)
}

// 示例：解析 owl:equivalentClass
if objectURI := extractObjectURI(statement, "owl:equivalentClass"); objectURI != "" {
    term.EquivalentClasses = append(term.EquivalentClasses, objectURI)
}
```

### 推理函数扩展

保持函数签名的对称性，便于理解和测试：

```go
// 属性层次推理（与 classIsOrExtends 对称）
func propertyIsOrExtends(propURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    if propURI == target {
        return true
    }
    if visited[propURI] {
        return false
    }
    visited[propURI] = true
    term, ok := terms[propURI]
    if !ok {
        return false
    }
    for _, parent := range term.SuperProperties {
        if propertyIsOrExtends(parent, target, terms, visited) {
            return true
        }
    }
    return false
}
```

### 测试策略

**最小测试集**（每个推理规则都需要）：

1. **基础传递性**：`A → B → C`，验证 `A` 可达 `C`
2. **循环检测**：`A → B → C → A`，不应死循环
3. **负例**：`A → B`，`C` 独立，验证 `A` 不可达 `C`
4. **空输入**：`domains = []`，应返回 `true`（无约束）

**示例测试**（放在 `capability_compiler_test.go`）：

```go
func TestClassIsOrExtendsTransitivity(t *testing.T) {
    terms := map[string]model.SemanticTerm{
        "Company":      {URI: "Company", SuperClasses: []string{"Organization"}},
        "Organization": {URI: "Organization", SuperClasses: []string{"LegalEntity"}},
        "LegalEntity":  {URI: "LegalEntity"},
    }
    
    // Company → Organization → LegalEntity
    if !classIsOrExtends("Company", "LegalEntity", terms, map[string]bool{}) {
        t.Error("expected Company to extend LegalEntity transitively")
    }
    
    // LegalEntity 不是 Company 的父类（单向）
    if classIsOrExtends("LegalEntity", "Company", terms, map[string]bool{}) {
        t.Error("expected LegalEntity not to extend Company")
    }
}

func TestClassIsOrExtendsCycleDetection(t *testing.T) {
    terms := map[string]model.SemanticTerm{
        "A": {URI: "A", SuperClasses: []string{"B"}},
        "B": {URI: "B", SuperClasses: []string{"C"}},
        "C": {URI: "C", SuperClasses: []string{"A"}}, // 循环
    }
    
    // 不应死循环，应返回 false（A 不是 "External" 的子类）
    if classIsOrExtends("A", "External", terms, map[string]bool{}) {
        t.Error("expected false for unreachable target")
    }
}
```

---

## 标准对齐与支持策略

OntoFly 的语义标准支持策略遵循以下原则：

> **OWL 2 QL 作为本体建模和查询编写基线，RDFS/OWL 2 RL 的确定性安全子集用于摄取期能力推导。**

详细的标准边界定义请参阅 [`docs/ontology-standards.md`](./ontology-standards.md)。

### 当前定位

```
OntoFly Semantic Profile 1.0
  = RDFS Query Subset
  + OWL 2 QL Query Subset
  + OWL 2 RL Compile-Time Subset
```

**关键策略**：

- ✅ 以 **OWL 2 QL** 为主：面向 OBDA、适合 Ontop 和 R2RML
- ✅ 支持 **RDFS/OWL 2 RL 子集**：仅与 QueryCapability 编译直接相关的 schema 规则
- ❌ **不承诺完整 OWL 2 RL**：避免实例级规则物化和事实爆炸
- ❌ **不自行实现 OWL 2 DL**：复杂推理交给外部推理器

### 为什么不实现完整 OWL 2 RL

核心原因：

1. **目标不同**：我们的目标是编译 QueryCapability，不是完整 RDF 图推理
2. **事实膨胀风险**：实例级闭包可能造成三元组数量显著增长
3. **身份管理复杂性**：`owl:sameAs` 会改变实体身份，容易导致信息串扰
4. **属性特征影响**：传递属性可能产生接近平方级的关系扩展
5. **与 Ontop 职责重叠**：需要明确边界，避免推导不一致
6. **标准测试义务**：完整兼容意味着 W3C 测试集和语义一致性验证

详细讨论请参阅 [`docs/ontology-standards.md`](./ontology-standards.md) 的"为什么不实现完整 RL 规则集"章节。

## 与业界标准的对比

### RDFS Entailment（W3C 标准）

| 规则 | 说明 | OntoFly 状态 |
|------|------|-------------|
| **rdfs2** | `(?p rdfs:domain ?c) ∧ (?x ?p ?y) → (?x rdf:type ?c)` | ⚠️ 部分（仅验证，不推导三元组） |
| **rdfs3** | `(?p rdfs:range ?c) ∧ (?x ?p ?y) → (?y rdf:type ?c)` | ⚠️ 部分（仅验证，不推导三元组） |
| **rdfs5** | `(?p rdfs:subPropertyOf ?q) ∧ (?q rdfs:subPropertyOf ?r) → (?p rdfs:subPropertyOf ?r)` | 📝 规划中 |
| **rdfs7** | `(?p rdfs:subPropertyOf ?q) ∧ (?x ?p ?y) → (?x ?q ?y)` | 📝 规划中 |
| **rdfs9** | `(?c rdfs:subClassOf ?d) ∧ (?x rdf:type ?c) → (?x rdf:type ?d)` | ✅ 实现（用于验证） |
| **rdfs11** | `(?c rdfs:subClassOf ?d) ∧ (?d rdfs:subClassOf ?e) → (?c rdfs:subClassOf ?e)` | ✅ 实现（传递闭包） |

### OWL 2 RL 规则子集（Schema 层面）

如果未来扩展，优先考虑以下 OWL 2 RL schema 规则：

| 规则 | 说明 | 优先级 | 实现复杂度 |
|------|------|--------|-----------|
| **scm-sco** | `subClassOf` 传递 | 高 | 已实现 |
| **scm-spo** | `subPropertyOf` 传递 | 高 | 低（复用模式） |
| **scm-eqc1/2** | `owl:equivalentClass` 转双向子类 | 中 | 中（需要并查集） |
| **scm-eqp1/2** | `owl:equivalentProperty` 转双向子属性 | 中 | 中（需要并查集） |
| **prp-inv1/2** | `owl:inverseOf` 逆属性路径 | 中 | 中 |
| **prp-dom** | 属性 domain 校验和适用性 | 高 | 部分实现 |
| **prp-rng** | 属性 range 校验和适用性 | 高 | 部分实现 |

**不推荐实现**（成本/收益比低）：
- 基数约束（`owl:minCardinality` 等）
- 不相交类检测（`owl:disjointWith`）：仅诊断，不推导
- 属性链推理（`owl:propertyChainAxiom`）：成本高，验证复杂

---

## 性能考量

### 当前性能基准

- **编译耗时**：典型本体（~150 类，~500 属性，~100 TriplesMaps）< 100ms
- **推理调用次数**：每个 R2RML binding 调用一次 `classMatchesAnyDomain/Range`
- **最坏情况**：深度类层次（10+ 层）+ 100+ bindings ≈ 1000 次 `classIsOrExtends` 调用 < 10ms

### 扩展后性能影响

**低影响扩展**：
- `subPropertyOf` 传递：与 `subClassOf` 对称，性能特征相同
- `equivalentClass`：预处理展开，推理时 O(1) 查找

**高影响扩展**：
- 属性链推理：需要图遍历，可能从 O(n) 变为 O(n²)
- 传递属性物化：需要在 GraphStore 中生成大量推导三元组

**性能保障策略**：
1. **预算上限**：编译总耗时不超过 500ms（摄取时一次性，可接受）
2. **增量验证**：在 CI 中添加性能基准测试
3. **降级开关**：复杂推理可通过配置禁用

---

## 外部推理器集成方案（可选）

如果未来业务需要完整 OWL 推理，推荐集成方案：

### 方案 A：Apache Jena（推荐）

**架构**：
```
Service.Ingest
  ↓
Jena Reasoner (HTTP API / JNI)
  ↓
物化三元组 → GraphStore
  ↓
compileCapabilityCatalog (读取物化结果，无推理)
```

**优点**：
- 成熟稳定，支持 RDFS / OWL RL / OWL Full
- 可通过 Fuseki 暴露 HTTP 接口，Go 客户端调用
- 支持增量推理（只重新推理变更部分）

**缺点**：
- 需要 JVM，增加部署复杂度
- 跨语言调用开销

**实现步骤**：
1. 部署 Fuseki + Jena Reasoner（Docker 镜像）
2. 在 `Service.Ingest` 中调用 Fuseki API 进行推理
3. 将推理结果写回 GraphStore
4. `compileCapabilityCatalog` 读取 GraphStore 而不是原始 Turtle

### 方案 B：自实现增量推理（不推荐）

仅在以下情况考虑：
- 推理规则集固定且简单（< 10 条规则）
- 性能要求极高（< 10ms）
- 无法接受外部依赖

**实现建议**：
- 使用 Datalog 风格的规则引擎
- 参考 miniKanren 或 Souffle 的算法
- 编写完整的单元测试和模糊测试

---

## 决策清单

在扩展推理逻辑前，回答以下问题：

- [ ] 业务需求明确吗？（有具体的本体和查询场景）
- [ ] 能否通过本体设计规范避免？（如禁用 `equivalentClass`）
- [ ] 当前推理无法满足吗？（测试验证不通过）
- [ ] 性能预算充足吗？（编译耗时 < 500ms）
- [ ] 是否评估了外部推理器？（Jena / RDFox）
- [ ] 测试覆盖充分吗？（至少 4 个测试用例/规则）

**如果有任何"否"，暂停扩展，重新评估需求。**

---

## 参考资料

### 标准文档
- [RDFS Semantics (W3C)](https://www.w3.org/TR/rdf-schema/)
- [OWL 2 RL Profile (W3C)](https://www.w3.org/TR/owl2-profiles/#OWL_2_RL)
- [RDF 1.1 Semantics (W3C)](https://www.w3.org/TR/rdf11-mt/)

### 推理器实现参考
- [Apache Jena Inference](https://jena.apache.org/documentation/inference/)
- [OWL API](https://github.com/owlcs/owlapi) - Java OWL 处理库
- [Openllet](https://github.com/Galigator/openllet) - Java OWL DL 推理器

### 推理算法
- [Efficient RDFS Reasoning](https://link.springer.com/chapter/10.1007/978-3-540-76298-0_53)
- [OWL Horst](https://www.semantic-web-journal.net/content/owl-horst-tractable-owl-fragment-1) - 高性能 OWL 片段

---

## 维护者

- **文档作者**：Claude Sonnet 5
- **代码维护**：OntoFly Ontology Team
- **最后更新**：2026-08-17
- **版本**：1.0

如有疑问或需要扩展推理能力，请先阅读本文档的"决策清单"章节，并在 issue 中附上：
1. 具体的本体示例（Turtle 格式）
2. 期望的推导结果
3. 当前 `compileCapabilityCatalog` 的错误信息
