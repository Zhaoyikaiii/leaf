# TheForest

可复用的个人知识库与项目管理模板，适合在多台物理隔离电脑间通过 Git 同步纯文本 Markdown，并在每台本机通过 Go + Ent + 纯 Go SQLite（零 CGO、秒级编译）完成增量索引、图关系检索、Agent 任务交接与看板更新。

## 特性

- **不绑定目录组织方式**：`leaf` 通过 YAML Frontmatter、标题、标签与 Markdown/Wikilink 链接识别知识条目与任务关系。用户可自由调整目录层级，任意移动笔记文件。
- **开箱即可在 Obsidian 运行**：仓库自带精简 `.obsidian/` 配置与 `kanban.md`，克隆后在 Obsidian 中直接作为 Vault 打开即可使用。
- **Git 上游自动同步与增量索引**：纯文本源文件入 Git，本地内嵌 SQLite 索引文件（`.forest/index.db`）自动忽略；`leaf sync` 拉取配置的上游分支后按文件 SHA-256 增量刷新 Ent 图节点、关系边与 FTS5 全文索引。
- **可控上下文与 Agent 交接**：任务文档按职责划分为范围、证据、交接与审批等小文档；Agent 通过 CLI 或内置 MCP Server 按标题片段按需读取上下文，完成任务或交接给下一个 Agent。
- **有据可查的人工审批**：提交审批单前强制校验已关联至少一条 `evidence` 记录，人工在 Obsidian 中打开审批 Markdown 即可顺着链接核查所有命令、输出与产出。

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

# 按关键词/类型/状态检索（基于 FTS5 与元数据过滤，返回精简元数据与标题列表）
leaf search --query "图谱"

# 查看任务的受控上下文包（任务规格、最新交接、证据清单、审批状态、关联知识）
leaf task context DEMO-01

# 查看 Ent 图谱多跳关联关系
leaf graph DEMO-01 --depth 2

# 直接执行只读 SQLite SQL 查询
leaf query "SELECT note_id, kind, title, status FROM notes ORDER BY kind"
```

### 4. 接入 AI Agent（MCP）

```bash
# 打印可直接粘贴到 Codex / Claude Code / Zed / Cursor 的 MCP 配置
leaf mcp config

# 启动标准 stdio MCP Server（供客户端拉起）
leaf mcp serve
```

## 自定义组织方式

编辑 [.forest/config.toml](.forest/config.toml) 可自由修改：
- `[sync]`：上游 remote 名称、分支、是否自动 pull 与自动刷新看板；
- `[index]`：本机 SQLite 数据库路径与忽略目录列表；
- `[schema]`：新建文档的默认目录与 Frontmatter 字段映射名称。
