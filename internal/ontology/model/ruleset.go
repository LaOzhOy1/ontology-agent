// Package model defines ontology registry and ingest records.
package model

// RuleSet 是一组业务约束规则，在编译后应用到 CapabilityCatalog 上（方案 C）
// 或在 SPARQL 执行前进行 SQL 改写（方案 B）。
type RuleSet struct {
	SchemaVersion string         `json:"schema_version"`
	Rules         []BusinessRule `json:"rules"`
}

// BusinessRule 定义一条业务约束规则。
type BusinessRule struct {
	ID         string            `json:"id"`
	Type       string            `json:"type"` // 规则类型，见下方常量
	TargetIRIs []string          `json:"target_iris,omitempty"`
	Reason     string            `json:"reason"`
	Params     map[string]string `json:"params,omitempty"`
	Priority   int               `json:"priority,omitempty"` // 优先级，数字越大越先应用
}

// 方案 C：编译后过滤规则（修改 CapabilityCatalog 内容）
const (
	// RuleTypeDisablePath 禁用某条 QueryPath，即使结构上合法
	RuleTypeDisablePath = "disable_path"

	// RuleTypeForbidProjectionFilter 禁止某个投影属性用作 WHERE 过滤
	RuleTypeForbidProjectionFilter = "forbid_projection_filter"

	// RuleTypeRequireEntityFilter 要求查询某个类时必须带特定过滤条件
	RuleTypeRequireEntityFilter = "require_entity_filter"

	// RuleTypeDeprecateCapability 标记某个 capability 为不推荐使用
	RuleTypeDeprecateCapability = "deprecate_capability"
)

// 方案 B：SQL 改写规则（在 SPARQL 转 SQL 后注入约束）
const (
	// RuleTypeSQLInjectWhere 在 SQL WHERE 子句注入强制条件（如多租户隔离）
	RuleTypeSQLInjectWhere = "sql_inject_where"

	// RuleTypeSQLInjectJoinHint 在 SQL JOIN 时注入优化器提示
	RuleTypeSQLInjectJoinHint = "sql_inject_join_hint"

	// RuleTypeSQLColumnMask 在 SQL SELECT 时对敏感列脱敏
	RuleTypeSQLColumnMask = "sql_column_mask"
)

// SQLRewriteHint 携带 SQL 改写规则的运行时元数据。
type SQLRewriteHint struct {
	RuleID    string `json:"rule_id"`
	Type      string `json:"type"`
	Clause    string `json:"clause,omitempty"`    // 注入的 SQL 片段
	Column    string `json:"column,omitempty"`    // 目标列名
	MaskFunc  string `json:"mask_func,omitempty"` // 脱敏函数
	TableHint string `json:"table_hint,omitempty"`
}
