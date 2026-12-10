# AGENTS.md — TheForest

本仓库是通过 Git 多端同步的个人知识库与项目管理空间。所有持久化内容保存在纯文本 Markdown 中，本机内嵌 SQLite + Ent（`.forest/index.db`）将每个 Markdown 索引为图节点并记录其仓库相对路径 `rel_path`。

## 图结构与枚举类型

- 节点类型（Ent `NodeKind`）：`note`、`rule`、`project`、`kanban`、`sprint`、`task`、`evidence`、`handoff`、`approval`。
- 关系边（Ent `RelationKind`）：`links_to`、`belongs_to`、`governed_by`、`evidenced_by`、`depends_on`、`handed_off_by`、`reviewed_by`。
- 典型链路：`project ← kanban ← sprint ← task`，`task → evidence / handoff / approval`，以及 `governed_by → rule`。

## 基本原则

1. **优先通过 `leaf` CLI 或 MCP 控制上下文读取**
   - 接手任务、Sprint 或看板时，先调用 `task_context` / `leaf task context <id>` 获取所属项目、看板、Sprint、适用 `rule` 列表、最新交接、已有证据、审批状态和 1 跳关联条目。
   - 检索知识时先调用 `search_notes` 或 `query_graph` 浏览元数据与标题列表，再通过 `get_note`（配合 `section` 参数）按需读取具体章节。
2. **不假设固定目录与字段名**
   - 任何节点类型与字段键名均以 [.forest/config.toml](.forest/config.toml) 为准；创建新文件前先通过 `vault_config` 读取配置。
3. **结论必须有证据与规则支撑**
   - 禁止凭空宣称任务完成或验证通过。
   - 执行命令、测试、查询或产出修改后，通过 `record_evidence` / `leaf task evidence` 记录可复核的证据文件。
   - 请求人工审批时通过 `request_approval` / `leaf task request-approval` 生成审批单，强制校验已关联至少一条有效 `evidence` 并自动关联适用 `rule` 节点。
4. **规范交接与双向看板**
   - 暂停或切换 Agent 前调用 `create_handoff` / `leaf task handoff` 写明已完成项、证据引用、阻塞项与下一步文件列表。
   - 修改任务文件后执行 `leaf sync --no-pull`（或 MCP `vault_sync`）刷新索引与看板；若在 Obsidian 看板中拖动了卡片，执行 `leaf kanban apply`（或 MCP `kanban_apply`）将看板状态同步回各任务文件。
5. **保持 Git 清洁**
   - 禁止提交 `.forest/index.db` 等本地索引文件。
