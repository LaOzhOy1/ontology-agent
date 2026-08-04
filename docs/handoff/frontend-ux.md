# OntoAgent 前端 UX 设计稿 — 交接文档(改用 OpenPencil)

## 背景

延续 `figma-history.md` 里的 OntoAgent 架构合并背景(OntoBiz 合并进 OntoAgent,
Go 原生编排引擎 + Python OntoBiz 能力服务的混合架构)。后端架构图/时序图已经在
Figma FigJam 里完成(见下方"已完成部分")。

本文档交接的是**前端 UX 设计稿**这部分工作——4 个页面级、可用于前端开发对齐的高保真设计图。

## 切换工具的原因

原计划用 Figma MCP(`use_figma` + `figma-generate-design` skill)搭建设计系统并画 4 个页面。
过程中发现团队的 Figma 是 **Starter 计划**,MCP 的**只读类工具**(`search_design_system`、
`get_libraries`、`get_screenshot`、`get_metadata` 等)有**每月仅 6 次调用**的硬限额,
已经在探测设计系统组件阶段耗尽。写入类工具(`use_figma`、`create_new_file` 等)不受此限额,
但没有只读工具就没法在过程中做视觉校验(`get_screenshot`)和组件/变量检索
(`search_design_system`),继续手搭风险很高(可能出现裁切、错位却发现不了)。

用户决定改用 **OpenPencil** 完成这部分设计工作,不再使用 Figma MCP。本文档把已经确认的
需求、设计假设和 4 个页面的详细内容规格整理出来,供新会话直接使用。

## 已完成部分(供参考,不需要在 OpenPencil 里重做)

后端架构图/时序图已经用 `figma-generate-diagram` skill 生成在 FigJam 里:

- 文件:https://www.figma.com/board/SYbH7Bx6YDgjRz554D2En3
- 图 A:「OntoAgent目标架构-Go原生编排」(架构 flowchart)
- 图 B:「KYB核验时序-Go原生编排」(时序图,与图 A 同一文件)

上面这两张图**保留在 Figma**,和本次前端 UX 工作(在 OpenPencil 里做)是分开的两块产出,
互不影响。

## 待完成:前端 UX 设计任务(改到 OpenPencil 里做)

### 需求(用户已确认)

4 个页面,对应 OntoAgent 前端的 4 类使用场景:

1. **首页(Agent 列表)**:登录后看到自己创建过的 Agent,能区分"草稿"和"已发布"状态,
   能点击"新建 Agent"。
2. **工作流画布(编排 + 调试)**:新建 Agent 后进入的可视化编排页,能拼装和 OntoBiz
   相关的工作流节点(Classifier/If-Else 分流、Agent 节点、gRPC 调用 OntoBiz 能力服务等),
   支持调试并像通用 Agent 工作流编排器(n8n/Dify/LangFlow 类)一样看到调试执行过程,
   调试无异常后点击"发布 Agent"。
3. **已发布 Agent 详情**:首页点进已发布的 Agent,可以选择"对话测试"或"查看 API
   调用方式",展示对话流程(包括中间工具调用步骤)。
4. **调用日志与监控**:查看 Agent 的调用日志和使用监控,日志详情能看到节点级执行
   过程回放(视觉语言与 Page 2 的调试面板呼应)。

### 已确认的设计前提

- **没有 PortAI 实际界面参考图或 Figma 文件**。所有"和 PortAI 一样"的诉求按**通用
  Agent 工作流编排器**(n8n/Dify/LangFlow 类)的通用交互范式来设计,不追求和 PortAI
  像素级还原。
- **4 个页面作为一套完整流程**,方便按顺序浏览完整链路(在 OpenPencil 里如果有类似
  Figma Page 的分区/多画板概念,可以对应用一个分区/一套画板对应一个流程;如果没有,
  用 4 个独立的顶层画板并排/顺序排列即可)。
- **字体**:默认 Inter(项目目录里没有前端代码库可参考产品字体,Inter 是开发者工具类
  产品的合理默认选择)。
- **视觉风格**:现代开发者工具风格——浅色背景为主,中性灰阶 + 一个品牌蓝作强调色,
  状态色沿用通用语义(灰=草稿、绿=成功/已发布、红=失败、蓝=进行中/信息)。
- **画布尺寸**:桌面端设计,主容器宽度 1440px。
- **数据样例**:Agent 名称/日志内容取自 OntoBiz 业务语义(如"企业KYB核验助手""SME
  获客助手"),不用通用占位内容("Agent A/B/C")。

### 4 个页面的详细内容规格

**Page 1 —— 首页(Agent 列表)**
- 顶部导航栏:Logo「OntoAgent」+ 导航项(我的 Agent / 模板 / 文档)+ 用户头像
- 页面标题「我的 Agent」+ 右上角主按钮「+ 新建 Agent」
- 筛选行:全部 / 已发布 / 草稿 三个 Tab + 搜索框
- Agent 卡片网格(6 张左右),每卡:名称、简介、状态徽标(草稿=灰 / 已发布=绿)、
  最近编辑时间、hover 出现「编辑」/「打开」操作
- 样例 Agent 覆盖已发布和草稿两种状态,名称贴合 KYB/SME 业务

**Page 2 —— 工作流画布(编排 + 调试)**
- 顶部工具条:返回箭头 + 可编辑 Agent 名称 + 自动保存状态 + 「运行调试」按钮 +
  右上角主按钮「发布 Agent」(调试未通过前置灰)
- 左侧节点面板:分类的可拖拽节点——触发器、Classifier/If-Else、Agent 节点、
  OntoBiz 能力工具(SPARQL 生成校验、kyb_verify、SME 获客状态机等)
- 中间画布:已编排好的一条 KYB 核验工作流(开始 → Classifier/IfElse 分流 → Agent
  节点 → gRPC 调用能力服务 → 结束),节点按类型着色,连接线带方向箭头
- 右侧可收起调试面板:Tab(输入 / 执行轨迹 / 输出),执行轨迹用时间线展示每个节点
  的状态(成功勾 / 失败叉 / 运行中 loading)+ 耗时,可展开看输入输出 JSON —— 这是
  "和 PortAI 一样看调试过程"的核心还原点
- 顶部或面板内一条"调试通过,可以发布"的成功态提示,呼应发布按钮解锁的逻辑

**Page 3 —— 已发布 Agent 详情(对话 / API)**
放两个并排的画板/Frame,分别代表同一个详情页的两个 Tab 状态:
- **对话模式**:顶部返回+名称+「已发布」徽标+ Tab 切换;左侧历史会话列表;中间
  对话窗口(用户消息右侧气泡,Agent 消息左侧气泡,含"正在调用 kyb_verify 工具…"
  这类中间步骤提示,还原调用流程);底部输入框
- **API 模式**:同一 Tab 栏切到 API;展示 Endpoint、鉴权方式(API Key)、请求示例
  代码块(curl)、响应示例代码块,带复制按钮

**Page 4 —— 调用日志与监控**
- 页面标题 + 时间范围选择器 + Agent 筛选下拉
- 顶部 4 张 KPI 卡:总调用次数、成功率、平均耗时、Token 消耗
- 主体左右分栏:左侧日志表格(时间/Agent/状态/耗时/触发方式,多行样例,一行高亮
  选中);右侧该次调用的**只读执行轨迹面板**(节点级 timeline,状态+耗时+可展开
  JSON)—— 复用 Page 2 调试面板的视觉语言,呼应"和 PortAI 一样能看执行过程"

### 组件复用建议(风格统一)

4 个页面会反复用到下面这组基础元素,建议在 OpenPencil 里先建好再复用(如果
OpenPencil 支持组件/符号功能),保证 4 张图风格统一:

Button(primary/secondary/ghost)、Badge(草稿/已发布/成功/失败/运行中)、
Input、Tabs、Avatar、IconButton、TopNavBar、Table Row、Card、KPI 统计卡、
Chat Bubble(user/agent)、Workflow Node Card(按类型区分图标+色条)、
Timeline Step(执行轨迹条目,带状态图标+耗时)。

### 构建与校验建议

- 建议按页面逐个完成,每完成一个区块就预览检查一次(有无文字裁切、元素重叠、
  占位文本未替换等问题),不要等 4 个页面全部画完再统一检查。
- 全部完成后建议 4 个页面整体过一遍,确认风格统一(同一套颜色/字体/组件尺寸)。

## 待确认/开放项(非本次设计任务范围,供参考)

延续 `figma-history.md` 里的开放项(内部调用协议 gRPC vs MCP、迁移顺序、
会话机制跨轮变量支持),与前端 UX 设计无直接关联,不影响这次画图工作。
