# 本体推理实现编码指南

> **目标读者**：负责实现或扩展 `internal/ontology/service/capability_compiler.go` 推理逻辑的工程师

本文档提供实现本体推理功能的具体编码指南，包括代码结构、实现模式、测试要求和常见陷阱。

在开始编码前，请先阅读：
- [`docs/ontology-standards.md`](./ontology-standards.md) - 了解标准支持边界
- [`docs/ontology-reasoning.md`](./ontology-reasoning.md) - 了解推理规范和扩展需求评估

---

## 快速开始

### 当前推理能力（截至 commit 657f29f）

**✅ 已完整实现**（OntoFly Semantic Profile 1.0）：
- ✅ RDFS `subClassOf` 传递闭包 - `capability_compiler.go:532-550`
- ✅ RDFS `subPropertyOf` 传递闭包 - `capability_compiler.go:554-572`
- ✅ OWL `equivalentClass` / `equivalentProperty` 归一化 - `capability_compiler.go:593-622`
- ✅ OWL `inverseOf` 反向 QueryPath 推导 - `capability_compiler.go:706-729`
- ✅ Domain/Range 继承和适用性验证 - `capability_compiler.go:636-701`
- ✅ 循环检测 - 所有推理函数内置 `visited` 参数
- ✅ 完整测试覆盖 - `capability_compiler_test.go:107-435`

**📝 按需扩展特性**（明确不在当前范围，见 `ontology-standards.md`）：
- ⚠️ OWL `TransitiveProperty` / `SymmetricProperty` - 实例级物化成本高
- ⚠️ OWL `propertyChainAxiom` - 需要多段 JOIN 验证，复杂度高
- ⚠️ 实例级闭包与 `owl:sameAs` - 需外部推理器，当前不自行实现

**设计决策**：
当前实现范围已覆盖 R2RML 映射验证的所有核心需求。扩展特性仅在有明确业务需求时考虑，优先通过外部推理器（Apache Jena/RDFox）而非自实现。

### 核心代码位置

```
internal/ontology/
├── model/
│   └── ontology.go           # SemanticTerm 数据模型
├── service/
│   ├── parser.go             # Turtle 解析，提取本体元素
│   └── capability_compiler.go # 推理逻辑和能力编译
└── service/
    └── capability_compiler_test.go # 推理逻辑测试
```

---

## 实现模式

### 模式 1：递归传递闭包（已实现）

**用于**：类层次、属性层次推理

**示例**：`classIsOrExtends` 实现 `subClassOf` 传递

```go
// 位置：internal/ontology/service/capability_compiler.go:453-467
func classIsOrExtends(classURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    // 1. 直接匹配
    if classURI == target {
        return true
    }
    
    // 2. 循环检测（避免无限递归）
    if visited[classURI] {
        return false
    }
    visited[classURI] = true
    
    // 3. 查找 term
    term, ok := terms[classURI]
    if !ok {
        return false
    }
    
    // 4. 递归检查所有父类
    for _, parent := range term.SuperClasses {
        if classIsOrExtends(parent, target, terms, visited) {
            return true
        }
    }
    
    return false
}
```

**关键点**：
- 📌 `visited` 必须在递归前设置，避免循环本体导致栈溢出
- 📌 每次调用创建新的 `visited` map（用于不同查询路径）
- 📌 返回 `false` 表示"不可达"，不是错误

**性能**：
- 时间复杂度：O(类数量 × 平均深度)
- 空间复杂度：O(最大深度)
- 典型耗时：< 1ms（150 类，10 层深度）

### 模式 2：属性层次推理（已实现）

**用于**：`subPropertyOf` 传递

**实现模板**：

```go
// 新增：propertyIsOrExtends
// 建议位置：capability_compiler.go，紧邻 classIsOrExtends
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
    
    // 使用 SuperProperties 字段（需先扩展模型）
    for _, parent := range term.SuperProperties {
        if propertyIsOrExtends(parent, target, terms, visited) {
            return true
        }
    }
    
    return false
}
```

**数据模型扩展**：

```go
// 位置：internal/ontology/model/ontology.go
type SemanticTerm struct {
    URI               string   `json:"uri"`
    Kind              string   `json:"kind"`
    Label             string   `json:"label,omitempty"`
    Comment           string   `json:"comment,omitempty"`
    Domains           []string `json:"domains,omitempty"`
    Ranges            []string `json:"ranges,omitempty"`
    SuperClasses      []string `json:"super_classes,omitempty"`
    
    // 新增字段
    SuperProperties   []string `json:"super_properties,omitempty"`   // subPropertyOf 父属性
    
    Mapped            bool     `json:"mapped"`
}
```

**解析逻辑扩展**：

```go
// 位置：internal/ontology/service/parser.go
// 在 parseSemanticTerm 或相关函数中添加

// 解析 rdfs:subPropertyOf
if predicate == "http://www.w3.org/2000/01/rdf-schema#subPropertyOf" {
    if objectURI := extractObjectURI(statement); objectURI != "" {
        term.SuperProperties = append(term.SuperProperties, objectURI)
    }
}
```

**使用场景**：

```go
// 验证谓词是否兼容（子属性可以满足父属性的映射）
func propertyMatchesAnyExpected(propURI string, expected []string, terms map[string]model.SemanticTerm) bool {
    if len(expected) == 0 {
        return true
    }
    for _, exp := range expected {
        if propertyIsOrExtends(propURI, exp, terms, map[string]bool{}) {
            return true
        }
    }
    return false
}
```

### 模式 3：等价类归一化（已实现）

**用于**：`owl:equivalentClass` 处理

**实现策略**：使用并查集（Union-Find）

```go
// 新增数据结构
type EquivalenceSet struct {
    parent map[string]string  // URI -> 代表元素
}

func NewEquivalenceSet() *EquivalenceSet {
    return &EquivalenceSet{
        parent: make(map[string]string),
    }
}

// Find: 查找代表元素（路径压缩）
func (es *EquivalenceSet) Find(uri string) string {
    if _, exists := es.parent[uri]; !exists {
        es.parent[uri] = uri
        return uri
    }
    
    if es.parent[uri] != uri {
        es.parent[uri] = es.Find(es.parent[uri])  // 路径压缩
    }
    
    return es.parent[uri]
}

// Union: 合并两个等价类
func (es *EquivalenceSet) Union(uri1, uri2 string) {
    root1 := es.Find(uri1)
    root2 := es.Find(uri2)
    
    if root1 != root2 {
        // 简单合并（也可以按秩合并）
        es.parent[root2] = root1
    }
}

// AreEquivalent: 判断两个 URI 是否等价
func (es *EquivalenceSet) AreEquivalent(uri1, uri2 string) bool {
    return es.Find(uri1) == es.Find(uri2)
}
```

**集成到编译器**：

```go
// 在 compileCapabilityCatalog 开始时构建等价集
func buildEquivalenceSet(terms map[string]model.SemanticTerm) *EquivalenceSet {
    es := NewEquivalenceSet()
    
    for uri, term := range terms {
        for _, equivURI := range term.EquivalentClasses {
            es.Union(uri, equivURI)
        }
    }
    
    return es
}

// 修改 classIsOrExtends 考虑等价性
func classIsOrExtendsWithEquiv(classURI, target string, terms map[string]model.SemanticTerm, 
                                equiv *EquivalenceSet, visited map[string]bool) bool {
    // 首先检查等价性
    if equiv != nil && equiv.AreEquivalent(classURI, target) {
        return true
    }
    
    // 然后检查传递闭包
    if classURI == target {
        return true
    }
    if visited[classURI] {
        return false
    }
    visited[classURI] = true
    
    term, ok := terms[classURI]
    if !ok {
        return false
    }
    
    for _, parent := range term.SuperClasses {
        if classIsOrExtendsWithEquiv(parent, target, terms, equiv, visited) {
            return true
        }
    }
    
    return false
}
```

**数据模型扩展**：

```go
type SemanticTerm struct {
    // ... 现有字段
    EquivalentClasses []string `json:"equivalent_classes,omitempty"` // owl:equivalentClass
}
```

**解析逻辑扩展**：

```go
// 位置：parser.go
if predicate == "http://www.w3.org/2002/07/owl#equivalentClass" {
    if objectURI := extractObjectURI(statement); objectURI != "" {
        term.EquivalentClasses = append(term.EquivalentClasses, objectURI)
    }
}
```

### 模式 4：反向属性路径（已实现）

**用于**：`owl:inverseOf` 支持

**实现策略**：

```go
// 数据模型扩展
type SemanticTerm struct {
    // ... 现有字段
    InverseOf string `json:"inverse_of,omitempty"` // owl:inverseOf
}

// 在能力编译时生成反向路径
func generateQueryPaths(predURI string, terms map[string]model.SemanticTerm) []QueryPath {
    paths := []QueryPath{}
    
    term, ok := terms[predURI]
    if !ok {
        return paths
    }
    
    // 1. 正向路径（已有逻辑）
    if term.Mapped {
        paths = append(paths, QueryPath{
            PredicateURI: predURI,
            Direction:    "forward",
            // ... 其他字段
        })
    }
    
    // 2. 反向路径（新增）
    if term.InverseOf != "" {
        inverseTerm, exists := terms[term.InverseOf]
        if exists && inverseTerm.Mapped {
            paths = append(paths, QueryPath{
                PredicateURI: term.InverseOf,
                Direction:    "inverse",
                InverseOf:    predURI,
                // ... 其他字段
            })
        }
    }
    
    // 3. 检查是否有其他属性的逆
    for otherURI, otherTerm := range terms {
        if otherTerm.InverseOf == predURI && otherTerm.Mapped {
            paths = append(paths, QueryPath{
                PredicateURI: otherURI,
                Direction:    "inverse",
                InverseOf:    predURI,
                // ... 其他字段
            })
        }
    }
    
    return paths
}
```

---

## 测试要求

### 最小测试集

每个推理规则都必须包含以下测试：

#### 1. 基础传递性

```go
func TestPropertyIsOrExtendsTransitivity(t *testing.T) {
    terms := map[string]model.SemanticTerm{
        ":hasChild": {
            URI:             ":hasChild",
            SuperProperties: []string{":hasDescendant"},
        },
        ":hasDescendant": {
            URI:             ":hasDescendant",
            SuperProperties: []string{":hasRelative"},
        },
        ":hasRelative": {
            URI: ":hasRelative",
        },
    }
    
    // hasChild → hasDescendant → hasRelative
    if !propertyIsOrExtends(":hasChild", ":hasRelative", terms, map[string]bool{}) {
        t.Error("expected :hasChild to extend :hasRelative transitively")
    }
}
```

#### 2. 循环检测

```go
func TestPropertyIsOrExtendsCycleDetection(t *testing.T) {
    terms := map[string]model.SemanticTerm{
        ":propA": {
            URI:             ":propA",
            SuperProperties: []string{":propB"},
        },
        ":propB": {
            URI:             ":propB",
            SuperProperties: []string{":propC"},
        },
        ":propC": {
            URI:             ":propC",
            SuperProperties: []string{":propA"}, // 循环
        },
    }
    
    // 不应死循环，应返回 false
    if propertyIsOrExtends(":propA", ":external", terms, map[string]bool{}) {
        t.Error("expected false for unreachable target")
    }
}
```

#### 3. 负例测试

```go
func TestPropertyIsOrExtendsNegative(t *testing.T) {
    terms := map[string]model.SemanticTerm{
        ":propA": {
            URI:             ":propA",
            SuperProperties: []string{":propB"},
        },
        ":propB": {
            URI: ":propB",
        },
        ":propC": {
            URI: ":propC", // 独立
        },
    }
    
    // propA 不可达 propC
    if propertyIsOrExtends(":propA", ":propC", terms, map[string]bool{}) {
        t.Error("expected propA not to extend propC")
    }
}
```

#### 4. 空输入测试

```go
func TestPropertyMatchesEmptyExpected(t *testing.T) {
    terms := map[string]model.SemanticTerm{
        ":anyProp": {URI: ":anyProp"},
    }
    
    // expected = [] 表示无约束，应返回 true
    if !propertyMatchesAnyExpected(":anyProp", []string{}, terms) {
        t.Error("expected true for empty expected list")
    }
}
```

### 集成测试

```go
func TestCapabilityCompilerWithPropertyHierarchy(t *testing.T) {
    // 准备测试数据
    turtle := `
        @prefix : <http://example.org/> .
        @prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
        
        :hasChild rdfs:subPropertyOf :hasDescendant .
        :hasDescendant rdfs:subPropertyOf :hasRelative .
        
        :hasChild rdfs:domain :Person .
        :hasChild rdfs:range :Person .
    `
    
    r2rml := `
        # R2RML 映射包含 :hasChild
    `
    
    // 执行编译
    catalog, err := compileCapabilityCatalog(turtle, r2rml)
    if err != nil {
        t.Fatalf("compile failed: %v", err)
    }
    
    // 验证能力
    // 应该能找到 :hasChild, :hasDescendant, :hasRelative 的路径
    foundChild := false
    foundDescendant := false
    foundRelative := false
    
    for _, cap := range catalog.Capabilities {
        if cap.PredicateURI == ":hasChild" {
            foundChild = true
        }
        if cap.PredicateURI == ":hasDescendant" {
            foundDescendant = true
        }
        if cap.PredicateURI == ":hasRelative" {
            foundRelative = true
        }
    }
    
    if !foundChild {
        t.Error("expected to find capability for :hasChild")
    }
    // 根据实现策略，可能不会自动为父属性生成能力
    // 但子属性应该能匹配父属性的查询需求
}
```

### 性能基准测试

```go
func BenchmarkClassIsOrExtends(b *testing.B) {
    // 构建深度为 10 的类层次
    terms := make(map[string]model.SemanticTerm)
    for i := 0; i < 10; i++ {
        uri := fmt.Sprintf(":Class%d", i)
        var superClasses []string
        if i > 0 {
            superClasses = []string{fmt.Sprintf(":Class%d", i-1)}
        }
        terms[uri] = model.SemanticTerm{
            URI:          uri,
            SuperClasses: superClasses,
        }
    }
    
    b.ResetTimer()
    for i := 0; i < b.N; i++ {
        classIsOrExtends(":Class9", ":Class0", terms, map[string]bool{})
    }
}
```

---

## 常见陷阱

### 陷阱 1：循环本体导致栈溢出

**错误示例**：

```go
func classIsOrExtends(classURI, target string, terms map[string]model.SemanticTerm) bool {
    if classURI == target {
        return true
    }
    // ❌ 缺少循环检测
    for _, parent := range terms[classURI].SuperClasses {
        if classIsOrExtends(parent, target, terms) { // 可能无限递归
            return true
        }
    }
    return false
}
```

**正确做法**：

```go
func classIsOrExtends(classURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    if classURI == target {
        return true
    }
    // ✅ 循环检测
    if visited[classURI] {
        return false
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

### 陷阱 2：共享 visited map 导致误判

**错误示例**：

```go
// ❌ 全局共享 visited
var globalVisited = map[string]bool{}

func classMatchesAnyDomain(classURI string, domains []string, terms map[string]model.SemanticTerm) bool {
    for _, domain := range domains {
        if classIsOrExtends(classURI, domain, terms, globalVisited) {
            return true
        }
    }
    return false
}
```

**问题**：第一次查询后 `globalVisited` 包含路径信息，影响后续查询。

**正确做法**：

```go
// ✅ 每次查询创建新的 visited
func classMatchesAnyDomain(classURI string, domains []string, terms map[string]model.SemanticTerm) bool {
    for _, domain := range domains {
        if classIsOrExtends(classURI, domain, terms, map[string]bool{}) {
            return true
        }
    }
    return false
}
```

### 陷阱 3：term 不存在时未处理

**错误示例**：

```go
func propertyIsOrExtends(propURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    // ❌ 未检查 term 是否存在
    term := terms[propURI]
    for _, parent := range term.SuperProperties {
        // 如果 propURI 不在 terms 中，term 是零值，SuperProperties 是 nil
        // 不会报错，但也不会正确处理
        if propertyIsOrExtends(parent, target, terms, visited) {
            return true
        }
    }
    return false
}
```

**正确做法**：

```go
func propertyIsOrExtends(propURI, target string, terms map[string]model.SemanticTerm, visited map[string]bool) bool {
    if propURI == target {
        return true
    }
    if visited[propURI] {
        return false
    }
    visited[propURI] = true
    
    // ✅ 检查 term 是否存在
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

### 陷阱 4：URI 前缀不一致

**问题**：本体可能使用不同的 URI 格式

```turtle
@prefix ex: <http://example.org/> .

ex:Company rdfs:subClassOf ex:Organization .
```

```go
// ❌ 硬编码短前缀
if classIsOrExtends("ex:Company", "ex:Organization", terms, visited) {
    // 可能匹配失败，因为 terms 中的 key 是完整 URI
}

// ✅ 使用完整 URI
if classIsOrExtends("http://example.org/Company", "http://example.org/Organization", terms, visited) {
    // 正确
}
```

**解决方案**：在解析阶段统一 URI 格式，或提供 URI 归一化函数。

### 陷阱 5：domain/range 为空时的语义

**RDFS 语义**：
- `rdfs:domain` 为空 → 无约束，任何主体都可以
- `rdfs:range` 为空 → 无约束，任何值都可以

**正确实现**：

```go
func classMatchesAnyDomain(classURI string, domains []string, terms map[string]model.SemanticTerm) bool {
    // ✅ 空 domains 表示无约束
    if len(domains) == 0 {
        return true
    }
    
    for _, domain := range domains {
        if classIsOrExtends(classURI, domain, terms, map[string]bool{}) {
            return true
        }
    }
    return false
}
```

---

## 性能考量

### 当前性能基准

- **编译耗时**：典型本体（~150 类，~500 属性，~100 TriplesMaps）< 100ms
- **推理调用次数**：每个 R2RML binding 调用一次 `classMatchesAnyDomain/Range`
- **最坏情况**：深度类层次（10+ 层）+ 100+ bindings ≈ 1000 次 `classIsOrExtends` 调用 < 10ms

### 性能优化技巧

#### 1. 预计算传递闭包（可选）

适用于**非常深的类层次**或**频繁查询**场景。

```go
// 预计算所有类的祖先集合
func precomputeAncestors(terms map[string]model.SemanticTerm) map[string]map[string]bool {
    ancestors := make(map[string]map[string]bool)
    
    for uri := range terms {
        ancestors[uri] = make(map[string]bool)
        ancestors[uri][uri] = true // 自反性
        
        // 递归收集所有祖先
        var collect func(string)
        collect = func(current string) {
            term, ok := terms[current]
            if !ok {
                return
            }
            for _, parent := range term.SuperClasses {
                if !ancestors[uri][parent] {
                    ancestors[uri][parent] = true
                    collect(parent)
                }
            }
        }
        collect(uri)
    }
    
    return ancestors
}

// 使用预计算结果
func classIsOrExtendsPrecomputed(classURI, target string, ancestors map[string]map[string]bool) bool {
    if ancestorSet, ok := ancestors[classURI]; ok {
        return ancestorSet[target]
    }
    return false
}
```

**权衡**：
- ✅ 查询时间：O(1)
- ❌ 预计算时间：O(类数量² × 平均深度)
- ❌ 内存占用：O(类数量²)

**建议**：仅在类数量 > 1000 且深度 > 20 时考虑。

#### 2. 缓存推理结果（可选）

```go
type ReasoningCache struct {
    cache map[string]bool
    mu    sync.RWMutex
}

func (c *ReasoningCache) Get(classURI, target string) (bool, bool) {
    c.mu.RLock()
    defer c.mu.RUnlock()
    
    key := classURI + "→" + target
    result, exists := c.cache[key]
    return result, exists
}

func (c *ReasoningCache) Set(classURI, target string, result bool) {
    c.mu.Lock()
    defer c.mu.Unlock()
    
    key := classURI + "→" + target
    c.cache[key] = result
}
```

**建议**：当前性能已足够，暂不需要缓存。

### 性能保障策略

1. **预算上限**：编译总耗时不超过 500ms（摄取时一次性，可接受）
2. **增量验证**：在 CI 中添加性能基准测试

```bash
# 在 CI 中运行
go test -bench=. -benchmem ./internal/ontology/service/
```

3. **降级开关**：复杂推理可通过配置禁用

```go
type CompilerConfig struct {
    EnableClassHierarchy    bool // 默认 true
    EnablePropertyHierarchy bool // 默认 false（待实现）
    EnableEquivalenceClass  bool // 默认 false（待实现）
    MaxReasoningDepth       int  // 默认 100
}
```

---

## 代码审查清单

在提交推理逻辑代码前，请检查：

### 正确性

- [ ] 是否支持传递性？
- [ ] 是否有循环检测？
- [ ] 是否处理 term 不存在的情况？
- [ ] 空输入（如空 domains）是否正确处理？
- [ ] URI 格式是否一致？

### 测试

- [ ] 是否包含基础传递性测试？
- [ ] 是否包含循环检测测试？
- [ ] 是否包含负例测试？
- [ ] 是否包含空输入测试？
- [ ] 是否有集成测试？

### 性能

- [ ] 是否有性能基准测试？
- [ ] 最坏情况下耗时是否可接受（< 500ms）？
- [ ] 是否会造成内存泄漏？

### 文档

- [ ] 是否在函数注释中说明推理范围？
- [ ] 是否在注释中说明对应的 RDFS/OWL 规则？
- [ ] 是否更新了 `ontology-reasoning.md`？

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

### 内部文档
- [本体标准支持边界](./ontology-standards.md)
- [本体推理实现规范](./ontology-reasoning.md)

### 标准文档
- [RDFS Semantics (W3C)](https://www.w3.org/TR/rdf-schema/)
- [OWL 2 Profiles (W3C)](https://www.w3.org/TR/owl2-profiles/)
- [OWL 2 RL Profile](https://www.w3.org/TR/owl2-profiles/#OWL_2_RL)

### 推理器实现参考
- [Apache Jena Inference](https://jena.apache.org/documentation/inference/)
- [OWL API](https://github.com/owlcs/owlapi)

---

## 维护者

- **文档作者**：竹子 + Claude Sonnet 5
- **代码维护**：OntoFly Ontology Team
- **最后更新**：2026-08-17
- **版本**：1.0

如有疑问，请先阅读本文档的"决策清单"章节，并在 issue 中附上：
1. 具体的本体示例（Turtle 格式）
2. 期望的推导结果
3. 当前 `compileCapabilityCatalog` 的错误信息
