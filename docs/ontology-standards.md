# OntoFly 本体标准支持边界

## 概述

本文档定义 OntoFly 对 RDF/RDFS/OWL 语义标准的支持策略和实现边界。

**核心定位**：

> OntoFly 面向 OBDA 场景支持 **OWL 2 QL** 查询能力，并实现 **RDFS 1.1** 与 **OWL 2 RL** 的查询编译相关确定性子集。复杂 OWL 2 DL/EL 推理通过外部推理器扩展。

**关键设计原则**：

- OWL 2 QL 作为本体建模和查询编写基线
- RDFS/OWL 2 RL 的确定性安全子集用于摄取期能力推导
- 不承诺完整实现 OWL 2 RL 推理器
- 与 Ontop、R2RML、SPARQL 和关系型数据源的 OBDA 架构保持一致

---

## 为什么以 OWL 2 QL 为主

### OWL 2 QL 的核心特点

OWL 2 QL（Query Language）面向关系数据库上的本体查询，专为 OBDA（Ontology-Based Data Access）设计：

- ✅ **适合 OBDA**：查询可以重写为 SQL
- ✅ **适合 Ontop**：与我们的查询重写引擎天然配合
- ✅ **适合 R2RML**：与映射语言天然配合
- ✅ **推理复杂度可控**：查询重写是 AC⁰（常数时间）
- ✅ **不要求物化**：不需要把全部推导事实存入图数据库

### 与当前架构的完美匹配

OntoFly 的运行链路本质上是：

```
用户问题
  → QueryCapability
  → SPARQL
  → Ontop 查询重写
  → SQL
  → 关系型数据源
```

这个链路与 OWL 2 QL 的设计目标完全一致。因此 OWL 2 QL 应当决定：

- ✅ 本体允许使用哪些建模特性
- ✅ Capability Compiler 要理解哪些语义
- ✅ SPARQL 校验允许哪些查询形状
- ✅ Ontop reformulation 验证哪些能力确实可执行

---

## 为什么还要支持 RL 子集

### OWL 2 RL 的补充作用

OWL 2 QL 更偏"查询重写"，不适合作为内部编译器所有推导规则的直接执行模型。

摄取阶段需要提前计算：

- **类祖先闭包**：支持类层次查询
- **属性祖先闭包**：支持属性层次查询
- **等价类归一化**：统一别名
- **等价属性归一化**：统一别名
- **inverse path**：支持反向路径查询
- **domain/range 适用关系**：验证映射一致性
- **冲突和不一致提示**：早期诊断

这些更适合用 OWL 2 RL 风格的前向规则实现。

### 实现范围限制

**重要**：我们只实现与 QueryCapability 编译直接相关的规则，**不实现完整 RL 规则集**。

原因详见"为什么不实现完整 RL 规则集"章节。

---

## OntoFly Semantic Profile 定义

### 第一阶段：OntoFly Semantic Profile 1.0

```
OntoFly Semantic Profile 1.0
  = RDFS Query Subset
  + OWL 2 QL Query Subset
  + OWL 2 RL Compile-Time Subset
```

### RDFS 1.1 支持范围

**优先支持的词汇**：

| 词汇 | 用途 |
|------|------|
| `rdfs:subClassOf` | 类层次，查询路径推导 |
| `rdfs:subPropertyOf` | 属性层次，谓词匹配 |
| `rdfs:domain` | 属性主体类型约束 |
| `rdfs:range` | 属性值类型约束 |
| `rdf:type` | 实例类型声明 |
| `rdfs:Class` | 类声明 |
| `rdf:Property` | 属性声明 |
| `rdfs:label` | 展示名称 |
| `rdfs:comment` | 文档说明 |

**推导规则包括**：

- ✅ `subClassOf` 传递
- ✅ `subPropertyOf` 传递
- ✅ `owl:equivalentClass` / `owl:equivalentProperty` 归一化为双向 subClassOf / subPropertyOf
- ✅ `owl:inverseOf` 反向路径推导
- ✅ domain/range 的查询适用关系（含父属性继承）
- ✅ 属性语义沿父属性向上匹配

**注意**：domain/range 推导用于内部适用性和校验，不应擅自改写原本体。实例级类型推导（如 rdfs2/rdfs3）不在当前范围内。

### OWL 2 QL 支持范围

**第一阶段支持**：

| 特性 | 状态 | 说明 |
|------|------|------|
| `owl:Class` | ✅ 支持 | 类声明 |
| `owl:ObjectProperty` | ✅ 支持 | 对象属性声明 |
| `owl:DatatypeProperty` | ✅ 支持 | 数据属性声明 |
| `owl:equivalentClass` | ✅ 支持 | 命名类，归一化为双向 subClassOf |
| `owl:equivalentProperty` | ✅ 支持 | 命名属性，归一化为双向 subPropertyOf |
| `owl:inverseOf` | ✅ 支持 | 反向属性，推导反向 QueryPath |
| `owl:disjointWith` | ⚠️ 部分支持 | 冲突检测 |
| 简单命名类层次 | ✅ 支持 | |
| 简单对象属性 domain/range | ✅ 支持 | |
| 简单数据属性 domain/range | ✅ 支持 | |

**暂不支持（第一阶段）**：

- ❌ 复杂类表达式（union、intersection、complement）
- ❌ 存在性限制的完整推理（仅解析和保留）
- ❌ 自引用限制

第一阶段不自行执行复杂表达式推理，即使 Ontop 能处理，也要先作为"不参与 Capability 编译的本体结构"保存。

### OWL 2 RL 子集规则

**首批实现规则**（名称对齐 W3C OWL 2 RL/RDF Rules）：

| 规则类别 | 规则名 | 我们的用途 | 优先级 | 状态 |
|---------|--------|-----------|--------|------|
| **Schema** | `scm-sco` | subClassOf 传递 | 高 | 已实现 |
| **Schema** | `scm-spo` | subPropertyOf 传递 | 高 | 已实现 |
| **Schema** | `scm-eqc1/2` | 等价类转双向子类 | 中 | 已实现 |
| **Schema** | `scm-eqp1/2` | 等价属性转双向子属性 | 中 | 已实现 |
| **Property** | `prp-inv1/2` | inverse property 路径 | 中 | 已实现 |
| **Property** | `prp-dom` | 属性 domain 校验和适用性 | 高 | 已实现 |
| **Property** | `prp-rng` | 属性 range 校验和适用性 | 高 | 已实现 |
| **Class** | `cax-sco` | 实例类型沿类层次传递 | 低 | 未实现 |
| **Property** | `prp-spo1` | 子属性事实向父属性传递 | 低 | 未实现 |
| **Class** | `cax-dw` | disjoint class 冲突检测 | 低 | 未实现 |

**实现策略**：

```
Schema reasoning:
  默认启用（TBox 层面）

Instance reasoning:
  默认关闭（ABox 层面）
```

**不建议第一阶段实现实例事实物化**。当前更需要的是 TBox 和 Mapping 层面的能力推导。

---

## 明确暂不支持的部分

### 不自行实现完整 OWL 2 RL

**暂不实现**：

- ❌ `owl:sameAs` 全局闭包
- ❌ 大规模实例级规则物化
- ❌ `owl:hasKey`
- ❌ 完整属性链（`owl:propertyChainAxiom`）
- ❌ 复杂 class expression 的规则展开
- ❌ 负属性断言
- ❌ 完整 datatype reasoning
- ❌ 完整不一致性证明

**特别注意 `owl:sameAs`**：

它会造成实体合并和事实爆炸，不能简单当作别名处理。详见"为什么不实现完整 RL 规则集"章节。

### 不自行实现 OWL 2 DL

**不实现**：

- ❌ 任意 union、intersection、complement 推理
- ❌ 任意基数约束
- ❌ 完整 restriction 推理
- ❌ 开放世界否定
- ❌ 完整可满足性检查
- ❌ 一致模型构造

**需要这些能力时使用外部推理器**：

- **ELK**：OWL 2 EL（大规模分类本体）
- **HermiT**：OWL 2 DL（完整描述逻辑）
- **Pellet/Openllet**：OWL DL
- **RDFox**：高性能 RL
- **GraphDB/Stardog**：规则和推理存储
- **Ontop**：OWL 2 QL 查询重写（已集成）

---

## 预期支持层级

| 层级 | 定位 | 建议 |
|------|------|------|
| **RDF 1.1** | 基础数据模型 | ✅ 支持 |
| **RDFS 1.1** | 类、属性层次和 domain/range | ✅ 优先完整支持查询相关子集 |
| **OWL 2 QL** | 对外本体建模和 SPARQL 查询标准 | ✅ 作为主要标准 |
| **OWL 2 RL** | 摄取期确定性规则推导 | ⚠️ 支持受控子集 |
| **OWL 2 EL** | 大规模分类本体 | ❌ 暂不实现 |
| **OWL 2 DL** | 完整描述逻辑 | ❌ 不自行实现，交给外部推理器 |

---

## 与 Ontop 的职责边界

应把标准职责拆成两部分：

### OntoFly 摄取期

**负责**：

- ✅ 标准语法识别
- ✅ QL/RL profile 检查
- ✅ TBox 闭包
- ✅ Canonical URI
- ✅ Capability 编译
- ✅ R2RML 路径验证
- ✅ 证据链
- ✅ 不支持特性的诊断

### Ontop 运行期

**负责**：

- ✅ OWL 2 QL 查询重写
- ✅ SPARQL 到 SQL
- ✅ R2RML 映射展开
- ✅ SQL 下推
- ✅ 数据源执行

**重要**：不要在 OntoFly 内重新实现 Ontop 已经成熟处理的 FO-rewritable 查询重写。

---

## 特性状态标记机制

### 四种状态定义

建议对每个标准能力标记四种状态：

```json
{
  "feature": "owl:inverseOf",
  "syntax_status": "accepted",
  "reasoning_status": "compiled",
  "query_status": "verified",
  "execution_engine": "ontop"
}
```

**状态定义**：

| 状态 | 含义 |
|------|------|
| `accepted` | 能解析并保留 |
| `validated` | 能检查结构合法性 |
| `compiled` | 参与 QueryCapability 推导 |
| `executed` | 由 Ontop 验证可查询 |
| `unsupported` | 明确拒绝 |
| `external_reasoner_required` | 要求外部推理器 |

**避免误导**：这样不会出现"能解析 `owl:unionOf`"就宣称"支持 OWL 2 DL"的问题。

---

## Profile 检查机制

### Profile Report 格式

摄取时应生成 Profile Report：

```json
{
  "declared_profile": "ontofly-ql-rl-subset-1",
  "owl2_ql_compatible": true,
  "owl2_rl_compatible": false,
  "supported_feature_count": 628,
  "unsupported_features": [
    {
      "feature": "owl:propertyChainAxiom",
      "location": "_:restriction17",
      "severity": "warning",
      "effect": "excluded_from_capability_compilation",
      "required_engine": "external_reasoner"
    }
  ]
}
```

### 宽容处理策略

本体不符合完整 QL 时，**不必拒绝整个导入**。应该：

1. ✅ 保留原始本体
2. ✅ 标记超出 profile 的公理
3. ✅ 排除这些公理参与能力编译
4. ⚠️ 如果某个 QueryCapability 依赖这些公理，则该能力不能标为 Verified
5. ✅ 返回具体诊断

---

## 为什么不实现完整 RL 规则集

### 核心原因

不是因为完整 OWL 2 RL 做不到，而是因为它与当前系统的核心目标、数据规模和运行边界不完全一致。

**当前目标**：

> 将本体和 R2RML 编译成可执行、可验证的 QueryCapability，帮助 Agent 稳定生成 SPARQL。

**完整 OWL 2 RL 的目标**：

> 对 RDF 图执行标准规则闭包，推导所有符合规则的隐含三元组，并检测部分语义冲突。

两者有交集，但不是同一个产品能力。

### 具体原因

1. **很多 RL 规则对 QueryCapability 没有直接价值**
   - 实例级闭包不直接提高 SPARQL 生成准确率

2. **实例级闭包可能造成事实数量显著膨胀**
   - 实例数 × 属性数 × 属性祖先数
   - 当前数据在关系数据库中，通过 Ontop 虚拟化
   - 完整物化意味着变成"RDF 推理和物化平台"

3. **`owl:sameAs` 会改变实体身份**
   - 不是普通别名，表示完全相同
   - 错误声明会导致信息串扰和权限穿透
   - 业务系统通常分开管理"候选匹配""同一企业""别名"

4. **属性特征会改变查询行为**
   - 传递属性在大图上可能产生接近平方级的关系扩展
   - 函数属性可能结合值推导身份关系，容易错误合并

5. **属性链实现成本高**
   - 需要处理 RDF List、链顺序和多段匹配
   - 必须回答：每一段是否有映射？跨多少个 TriplesMap？生成的 SQL 是否会爆炸？

6. **Datatype 是最容易低估的部分**
   - 字面量合法性、类型成员关系、类型转换和比较
   - 必须确保结果与 SPARQL、Go、JSON、数据库字段类型、Ontop 保持一致

7. **完整兼容意味着标准测试义务**
   - 规则执行到不动点、Blank node、RDF List、W3C 官方测试集
   - Direct Semantics vs RDF-Based Semantics

8. **与 Ontop 的职责重叠**
   - 需要决定：哪些推导由 OntoFly 做？哪些由 Ontop 做？
   - 两边结果不一致时谁是准则？

### 什么情况下应该实现完整 RL

如果产品目标发生变化，下面条件**同时成立**时，可以考虑完整 RL：

- [ ] OntoFly 要成为独立 RDF 推理平台
- [ ] 实例数据主要存储在本地图数据库，而不是关系数据库虚拟化
- [ ] 业务明确依赖 sameAs、property chain、transitive property 或 hasKey
- [ ] 需要标准 RL 兼容性作为产品能力
- [ ] 团队愿意维护规则正确性、性能和标准测试
- [ ] 有增量推理和事实回收机制
- [ ] 能定义与 Ontop、图数据库之间的权威边界
- [ ] W3C 测试集是发布门禁

否则，实现完整 RL 的成本会高于对 Agent 查询质量的实际收益。

---

## 更务实的方案：分层支持

不是永远不支持完整 RL，而是分层支持：

| 层级 | 说明 | 当前状态 |
|------|------|---------|
| **L0** | 解析并保留 RL 公理 | ✅ 规划中 |
| **L1** | 检查是否符合 RL Profile | ✅ 规划中 |
| **L2** | 实现 QueryCapability 相关 schema 规则 | ⚠️ 优先实施 |
| **L3** | 接入外部 RL 推理器 | 📝 预留接口 |
| **L4** | 按需启用实例级物化 | ❌ 未来考虑 |

**当前建议**：做到 **L2**，并预留 **L3** 接口。

### 预留推理器接口

```go
type Reasoner interface {
    Infer(ctx context.Context, input ReasoningInput) (*ReasoningResult, error)
}

type ReasoningResult struct {
    Facts       []SemanticFact
    Diagnostics []Diagnostic
    Profile     ProfileReport
}
```

**实现**：

- `BuiltInSchemaReasoner`：内置 schema 规则
- `ExternalRLReasoner`：外部 RL 推理器适配器
- `NoopReasoner`：无推理（仅解析）

这样后续接 RDFox、GraphDB 或 Stardog 时，不需要推翻 Capability Compiler。

---

## 推荐路线图

### Profile 1：RDFS Query（近期）

**实现内容**：

- ✅ subClassOf
- ✅ subPropertyOf
- ✅ domain/range applicability
- ✅ 命名类和属性
- ✅ 循环与冲突检测
- ✅ 推导证据链

**价值**：这是当前最值得先完成的范围。

### Profile 2：OWL 2 QL Core（随后）

**实现内容**：

- ✅ 命名类 equivalentClass
- ✅ 命名属性 equivalentProperty
- ✅ inverseOf
- ✅ disjointWith
- ✅ QL profile 检查
- ✅ Ontop reformulation 验证

### Profile 3：OWL 2 RL Capability（按需）

**实现内容**：

- ⚠️ 有限的 schema-level RL 规则
- ⚠️ 外部规则配置
- ⚠️ 物化缓存
- ⚠️ 增量重编译
- ⚠️ 规则证据和版本管理

**注意**：不默认开启实例级 RL 物化。

### Profile 4：External Reasoner（未来）

**架构**：

```
Ontology
  ↓
External Reasoner
  ↓
导出命名类/属性推导结果
  ↓
OntoFly 重新校验
  ↓
Capability Compiler
```

**重要**：外部推理结果不能直接成为 Verified Capability，仍需经过 R2RML 和 Ontop reformulation 验证。

---

## 对外表述建议

### 推荐表述

> OntoFly 面向 OBDA 场景支持 **OWL 2 QL** 查询能力，并实现 **RDFS 1.1** 与 **OWL 2 RL** 的查询编译相关确定性子集。复杂 OWL 2 DL/EL 推理通过外部推理器扩展。

### 工程表述（第一阶段）

不要写：
- ❌ "OWL 2 QL compliant"
- ❌ "OWL 2 RL compliant"

应该写：
- ✅ "OWL 2 QL aligned"
- ✅ "RDFS query subset supported"
- ✅ "OWL 2 RL schema-rule subset supported"

**原因**：只有完成 W3C profile validation、官方测试用例和标准语义一致性验证后，才能宣称完整兼容某个 profile。

---

## 结论

### 核心定位

不实现完整 RL 不是降低标准，而是保持职责清晰：

| 组件 | 职责 |
|------|------|
| **内置推导器** | 查询能力编译所需的安全 schema 规则 |
| **Ontop** | OWL 2 QL 查询重写和关系数据执行 |
| **外部 RL 推理器** | 完整规则闭包 |
| **Capability Compiler** | 确认推导语义是否真的有 R2RML 映射和可执行路径 |

### 关键边界

这能避免"语义上推导成立，但运行时查询不到数据"的问题，也是当前架构最需要守住的边界。

---

## 维护者

- **文档作者**：竹子 + Claude Sonnet 5
- **最后更新**：2026-08-17
- **版本**：1.0

## 参考文档

- [本体推理实现规范](./ontology-reasoning.md)
- [OWL 2 Web Ontology Language Profiles](https://www.w3.org/TR/owl2-profiles/)
- [OWL 2 QL Profile](https://www.w3.org/TR/owl2-profiles/#OWL_2_QL)
- [OWL 2 RL Profile](https://www.w3.org/TR/owl2-profiles/#OWL_2_RL)
- [RDFS 1.1 Semantics](https://www.w3.org/TR/rdf-schema/)
