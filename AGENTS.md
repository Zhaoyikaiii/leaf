# AGENTS.md — TheForest

本仓库是用户通过 Git 多端同步的个人知识库与项目管理空间。所有持久化内容保存在纯文本 Markdown 中，本机内嵌 SQLite + Ent（`.forest/index.db`）作为可重建的增量索引与图关系查询引擎。

## 基本原则

1. **优先通过 `leaf` CLI 或 MCP 控制上下文读取**
   - 接手任务或 Sprint 时，先调用 `task_context` / `leaf task context <id>` 获取范围、最新交接（handoff）、已有证据、审批状态和 1 跳关联条目。
   - 检索知识时先调用 `search_notes` 或 `query_graph` 浏览元数据与标题列表，再通过 `get_note`（配合 `section` 参数）按需读取具体章节，避免一次性拉入大量无关全文。
2. **不假设固定目录结构**
   - 任何实体类型（`project` / `sprint` / `task` / `evidence` / `handoff` / `approval` / `note`）均由 YAML Frontmatter 与链接定义，不依赖所在文件夹名称。
   - 创建新文件前先通过 `vault_config` 读取 `.forest/config.toml` 的默认路径与字段映射。
3. **结论必须有证据支撑**
   - 禁止凭空宣称任务完成或验证通过。
   - 执行命令、测试、查询或产出修改后，通过 `record_evidence` / `leaf task evidence` 记录可复核的证据文件（包含来源、命令、结果摘要和关联文件或提交）。
   - 请求人工审批时通过 `request_approval` / `leaf task request-approval` 生成或更新审批 Markdown，并关联全部已验证证据；缺少证据时不得跳过。
4. **规范交接（Handoff）**
   - 暂停任务或切换给其他 Agent 前，调用 `create_handoff` / `leaf task handoff` 写明已完成项、已记录证据 ID、当前阻塞项、下一步动作以及下一位 Agent 应优先阅读的文件列表。
5. **保持 Git 清洁**
   - 禁止提交 `.forest/index.db` 等本地索引文件。
   - 编辑或新增 Markdown 后执行 `leaf sync --no-pull`（或调用 MCP `vault_sync`）更新本机索引与看板。
