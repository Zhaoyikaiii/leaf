# TheForest

可复用的个人知识库与项目管理模板，适合在多台物理隔离电脑间通过 Git 同步纯文本 Markdown，并在每台本机通过 Go + Ent + 纯 Go SQLite（零 CGO、秒级编译）完成增量索引、强类型图关系检索、Agent 任务交接与双向看板同步。

## 特性

- **图谱节点与本地文件一一对应**：所有文档统一索引为 Ent `Note` 节点，节点通过唯一 `rel_path` 记录对应的本地 Markdown 相对路径；节点分类（`note`、`rule`、`project`、`kanban`、`sprint`、`task`、`evidence`、`handoff`、`approval`）与边关系（`links_to`、`belongs_to`、`governed_by`、`evidenced_by`、`depends_on`、`handed_off_by`、`reviewed_by`）均由 Ent Enum 约束。
- **不绑定目录组织与字段命名**：所有 Frontmatter 字段键名与看板列定义均配置在 [.forest/config.toml](.forest/config.toml) 中；用户可自由调整目录层级与看板列。
- **完整层级与规则治理**：支持 `project ← kanban ← sprint ← task` 层级归属、`task → evidence / handoff / approval` 证据交接与审批链路，以及按 `scope`（`global`、`project`、`sprint`、`task`）或显式 `rules` 字段自动建立的 `governed_by` 规则关联边。
- **双向 Obsidian Kanban 跟踪**：`leaf kanban sync` 将任务、证据、交接与审批状态渲染至 [kanban.md](kanban.md)；在 Obsidian 看板中拖动卡片后，执行 `leaf kanban apply` 可将对应列的目标状态写回任务 Frontmatter 并刷新索引。
- **Git 上游同步与增量索引**：纯文本源文件入 Git，本地 SQLite 索引（`.forest/index.db`）自动忽略；`leaf sync` 拉取配置的上游分支后按文件 SHA-256 增量刷新 Ent 图节点、关系边与 FTS5 全文索引。
- **任务审批**默认由人工处理。每次申请都需要至少一条有效证据，审批单会关联适用规则。启用自动审批后，审批单还会记录放行原因与通过的证据。

## 快速上手

### 1. 克隆并绑定你自己的 GitHub 上游

```bash
git clone <this-template-url> TheForest
cd TheForest
just setup
leaf init --upstream https://github.com/<you>/<your-vault>.git --branch main --install-hook
```

### 2. 在 Obsidian 中打开

在 Obsidian 选择 **Open folder as vault**，选中本仓库根目录。按需在社区插件中启用 `Kanban`（查看 `kanban.md`）与 `Obsidian Git`。

### 3. 日常同步与检索

```bash
# 拉取上游、按 SHA-256 增量更新本机 SQLite 索引并刷新看板
leaf sync

# 仅更新本机索引（不执行 git pull）
leaf sync --no-pull

# 将 Obsidian 看板中拖动后的卡片状态写回各任务文件并刷新索引
leaf kanban apply

# 按关键词检索。安装本地向量模型后，同一命令也能命中字面不同的相关章节。
leaf search --query "图谱"

# 列出所有前置任务均已完成的待办任务，未解析的依赖会阻止任务入队
leaf task list --ready

# 查看任务的受控上下文包（项目、看板、Sprint、适用规则、最新交接、证据、审批与关联知识）
leaf task context DEMO-01

# 查看 Ent 图谱多跳关联关系
leaf graph DEMO-01 --depth 2

# 直接执行只读 SQLite SQL 查询
leaf query "SELECT note_id, kind, status, rel_path FROM notes ORDER BY kind, note_id"
```

### 4. 接入 AI Agent（MCP）

```bash
# 打印可直接粘贴到 Codex / Claude Code / Zed / Cursor 的 MCP 配置
leaf mcp config

# 启动标准 stdio MCP Server（暴露 12 个工具，供客户端拉起）
leaf mcp serve
```

### 可选的本地向量检索

将模型的 ONNX 导出目录填入 `[embedding].model_dir`，其中应包含 `tokenizer.json` 和 `model.onnx` 或 `onnx/model.onnx`。相对路径以 vault 根目录为准。留空时优先读取 `LEAF_MODEL_DIR` 指定的模型目录，再使用 `$XDG_CACHE_HOME/leaf/models/<model>` 或 `~/.cache/leaf/models/<model>`。默认模型为 `BAAI/bge-small-zh-v1.5`。

模型就位后运行 `leaf sync --no-pull` 即可补建已有文档的章节向量。搜索会融合 FTS5 与章节余弦排名，`leaf task context` 可显示匹配章节，同步结果可提示尚未链接的相似笔记。MCP 默认空闲 300 秒后释放推理会话，`idle_timeout_seconds = 0` 可关闭定时回收。模型文件缺失或 `enabled = false` 时使用原有全文检索和图谱。

如果同步提示 `index committed`，文本索引已提交，章节向量仍待补齐。写入证据或审批时，错误信息中的 `saved to` 会标出已保存的文件。修复推理错误后运行 `leaf sync --no-pull` 或调用 MCP 的 `vault_sync`，即可补齐缺失的向量。显式同步会计算相似笔记链接建议，MCP 读取前的自动刷新会跳过这项计算。

## 自定义配置

编辑 [.forest/config.toml](.forest/config.toml) 可自由修改：
- `[sync]`：上游 remote 名称、分支、是否自动 pull 与自动刷新看板；
- `[index]`：本机 SQLite 数据库路径与忽略目录列表；
- `[schema]` 与 `[schema.frontmatter]` 设置新建文档的默认目录和 Frontmatter 字段名，包括工作流时间戳、证据结果和审核人。
- `[kanban]`：看板默认列、审批流转目标状态以及有序 `[[kanban.lanes]]`（列名、规范状态、别名与完成标记）。
- `[workflow.auto_approve]` 默认关闭。启用后，审批会先刷新 Markdown 文本和图关系，再检查任务标签和证据。任务须命中 `allowed_tags` 且避开 `denied_tags`。当 `require_passed_evidence = true` 时，本次审批关联的证据须至少有一条 `passed`，其中出现 `failed`、`fail` 或 `error` 都会转入人工审批。章节向量在审批写入后补齐。
