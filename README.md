# Leaf

Leaf 是本地 Markdown 索引服务。给它一个目录，它从 Markdown 语法树中提取标题和链接，在 SQLite 保存可重建的索引，对本机客户端提供 HTTP JSON API 和 stdio MCP。笔记以仓库相对路径标识，标题取正文第一个一级标题，缺省使用文件名。用户可以沿用自己的目录、文件名和 frontmatter。

## 启动

在仓库根目录运行（Go 版本见 `go.mod`）。

```powershell
$env:CGO_ENABLED = '0'
go build -o bin/leaf.exe .
.\bin\leaf.exe -root 'D:\notes'
```

服务监听 `http://127.0.0.1:4317`。`-root` 可省略，之后用 `POST /api/library` 选择本机绝对路径。`-data` 指定源目录以外的缓存目录，缺省位于用户缓存中。每个源目录有独立数据库。可选的 `-viewer-origin http://127.0.0.1:5173` 允许该本机来源的独立浏览器客户端访问 API。加上 `-auto-vectors` 会在首次索引完成及后续分块发生变化后，使用可用的本地模型后台补齐向量。

Linux 和 macOS 上可用 `SIGTERM` 触发正常关闭。

## 接入 API

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/api/library` | 传 `{"root":"D:/notes"}` 打开目录并开始索引。成功返回 202 |
| GET | `/api/status` | 查看当前目录、索引状态、错误、修订号和向量覆盖数。`watchError` 记录文件监听错误 |
| GET | `/api/events` | SSE 订阅当前笔记库的索引完成与失败事件 |
| POST | `/api/reindex` | 扫描当前目录的新增、修改和删除。成功返回 202 |
| GET | `/api/graph` | 返回全部节点和符合筛选条件的有向边。大纲边包含层级规则名 `hierarchy`，有树作用域时附 `tree_scope` |
| GET | `/api/graph?center=...&hops=2&limit=500` | 沿出链和入链广度优先遍历，返回选中节点之间的边。跳数范围 0–6，节点上限 1–5000，含中心笔记 |
| GET | `/api/neighbors?path=...&offset=0&limit=50` | 分页返回一跳邻居。方向为 `in`、`out` 或 `both`，`total` 为邻居文件数 |
| GET | `/api/ancestors?path=...&scope=...` | 沿标记为 `is_hierarchy` 的边向上最多六层，返回 `items` 中的路径、标题、最短深度，由远及近排列。省略作用域时跨树查询 |
| GET | `/api/parent-cycle?path=...&scope=...` | 返回指定树中一条首尾相同的环路路径 `cycle`，无环时返回空数组。省略路径检查整棵树，省略作用域检查未指定 `tree_scope` 的关系 |
| GET | `/api/note?path=...` | 取已索引的正文、`content_hash`、标题位置与逐处链接 |
| POST | `/api/note` | 按 `expected_hash` 更新现有 Markdown 文件，支持全文或精确文本替换 |
| POST | `/api/note/create` | 在未占用的库内路径创建 Markdown，成功返回 201 |
| POST | `/api/note/archive` | 按 `expected_hash` 将现有笔记移到未占用的归档路径 |
| POST | `/api/query` | 统一查询。请求体指定召回模式、拓扑范围、过滤条件和关联上下文 |
| POST | `/api/context` | 按字符预算打包命中摘要、祖先和关联证据 |
| GET | `/api/diagnose?limit=100` | 查看当前索引快照的知识库巡检报告 |
| POST | `/api/vectors` | 使用本机模型异步建立缺失的分块向量；可在中断后续建 |

所有 POST 携带 `X-Leaf-Request: 1`。客户端应按 URL 查询参数规则编码路径或搜索词。打开目录或重新扫描后，等待 `indexing=false` 并检查 `error`。每轮扫描以同一事务提交。语义检索可在部分分块完成后使用，当前覆盖见 `vectors.indexed/total`，尚无向量时返回 409。

```powershell
$api = 'http://127.0.0.1:4317/api'
$headers = @{'X-Leaf-Request' = '1'}
Invoke-RestMethod -Method Post "$api/library" -Headers $headers -ContentType 'application/json' -Body '{"root":"D:/workspace/TheForest"}'
Invoke-RestMethod "$api/status"
Invoke-RestMethod -Method Post "$api/query" -Headers $headers -ContentType 'application/json; charset=utf-8' -Body '{"q":"索引","mode":"hybrid"}'
```

### 索引事件流

打开库后可用 `EventSource` 连接 `GET /api/events`。首次连接和重连收到 `status` 快照。每轮扫描提交 SQLite 并更新内存图后收到 `index`，重试失败时收到 `index_error`。切换库会关闭旧连接，重连后重新读取当前库状态。

事件提供 `root`、本次打开库以来的扫描修订号 `revision`、持久化修订号 `graph_revision`、是否还有扫描排队的 `indexing`，以及本轮已提交的路径列表 `paths`。节点增删、边变化或目录树开关变动时，`topology_changed` 为 true。一次列出最多 1024 个路径。超出上限或检测到另一进程已更新共享缓存时，`paths_incomplete: true` 提示客户端刷新完整视图。重连通过新快照恢复状态。

### 笔记写入

从笔记详情取得 `content_hash`，用作 `POST /api/note` 的 `expected_hash`。请求携带库内相对 `path`，并选择完整的 UTF-8 Markdown `content` 或一组 `old_text`、`new_text`。局部编辑逐字节查找，`old_text` 需恰好出现一次，`new_text` 可以为空字符串以删除匹配片段。成功返回 `path`、新 `content_hash` 和 `updated`。

Leaf 在准备临时文件前和替换前都读取磁盘并核对哈希。哈希冲突返回 `409` 和当前 `content_hash`。全文替换还返回 `current_content` 和从 `start_line` 开始的 `difference`。同一缓存的 Leaf 进程串行替换或归档，外部编辑器与最后一次磁盘校验之间仍有竞态窗口。

创建请求携带 `path` 和 `content`。归档请求携带源 `path`、`destination` 和 `expected_hash`，返回目标 `path`、原 `source_path` 及 `content_hash`。两者都会校验目标路径和忽略规则，创建缺失的父目录，目标已存在时返回 `409`。创建在文件系统明确拒绝硬链接时改用独占创建，其他程序可能看到尚未写完的文件。归档需要硬链接支持，先创建目标再移除源路径，操作中断时可能保留两条路径。成功写入后可通过 SSE 等待索引更新。

## MCP 接入

将以下配置加入支持 stdio 的 MCP 客户端，替换可执行文件和笔记库的路径。`leaf mcp` 也接受 `-data`、`-model` 和 `-auto-vectors`。

```json
{
  "mcpServers": {
    "leaf": {
      "command": "D:/workspace/leaf/bin/leaf.exe",
      "args": ["mcp", "-root", "D:/notes"]
    }
  }
}
```

| 工具 | 用途 |
| --- | --- |
| `query_vault` | 参数和 `POST /api/query` 一致 |
| `read_note` | 按 `path` 读取索引正文与 `content_hash` |
| `inspect_graph` | 输入 `center`，可选 `hops`、`limit` 和边筛选字段，查看局部图 |
| `create_note` | 参数和 `POST /api/note/create` 一致 |
| `edit_note` | 参数和 `POST /api/note` 一致，支持全文与局部编辑 |
| `archive_note` | 参数和 `POST /api/note/archive` 一致 |
| `pack_context` | 参数和 `POST /api/context` 一致 |
| `diagnose_vault` | 可选 `limit`，返回和 `GET /api/diagnose` 相同的报告 |

## 索引行为

- 递归读取 UTF-8 Markdown。识别普通 Markdown 链接、引用式链接、Wiki 链接和 Markdown 嵌入。代码示例中的链接不会生成图边。文件名或标题有多个候选时保留歧义状态。反链从实际解析成功的有向链接取得。
- 文档、链接、分块和向量保存在同一个 SQLite 缓存库中。缓存文件名带格式版本，首次打开会为新版格式从 Markdown 建立缓存。模型向量可通过 `POST /api/vectors` 重新生成。全文检索使用 FTS5 trigram，短于三个字符的查询使用子串匹配。
- Linux 和 macOS 通过 fsnotify 监听目录。Windows 使用单个 `ReadDirectoryChangesW` 句柄递归监听笔记库，让编辑器可以重命名含有子目录的文件夹。各平台都会合并事件，普通编辑按路径核对内容哈希，目录结构变更和事件溢出触发全量核对。`POST /api/reindex` 可随时手动核对整个目录。
- SQLite 使用 WAL、单写连接及最多四个并发读连接。每个连接的页缓存目标约为 4 MiB。进程启动时从 SQLite 装入节点元数据和双向邻接表，后续在索引事务提交时发布图更新。大库可用带 `center` 的图接口限制返回范围。
- 如需保留已生成的向量，可在服务正常关闭、WAL 写回后复制对应的 `.sqlite` 文件。运行中备份请使用 SQLite 的在线备份接口。
- 向量模型通过 `-model`、`LEAF_MODEL_DIR` 或本机默认模型目录指定。已验证 BAAI/bge-small-zh-v1.5 的 ONNX 导出。默认使用 `POST /api/vectors` 手动生成向量，也可用 `-auto-vectors` 自动补齐。精确检索时间随已生成的分块数增长。

## 笔记库规则

在笔记库根目录放置可选的 `schema.yaml`。节点类型取第一条命中的规则，同一条规则中的条件须全部满足，未命中时为 `note`。文件名正则匹配含扩展名的文件名。路径使用相对于库根的正斜杠，标签取自顶层 `tags` 标量或列表。Frontmatter 键名忽略大小写，属性值和标签保留原始大小写。

```yaml
ignore:
  paths: ["templates/**"]
node_types:
  - type: daily
    match: {filename_regex: '^\d{4}-\d{2}-\d{2}\.md$'}
  - type: moc
    match: {frontmatter: {key: type, equals: moc}}
  - type: project
    match: {path: "projects/**", tag_prefix: "work/"}
relations:
  - keys: [up, parent, belongs_to]
    relation: parent
    is_hierarchy: true
  - keys: [depends_on, blocked_by]
    relation: depends_on
  - keys: [supersedes, replaces]
    relation: supersedes
hierarchies:
  - name: moc_outline
    source: indented_list
    only_in_node_types: [moc, project]
  - name: folder_tree
    source: filesystem_path
    enabled: true
```

省略的配置段沿用内置设置。`ignore.paths` 追加到内置忽略规则，扫描、监听和实时 grep 都会跳过匹配路径。关系规则按键覆盖内置别名。显式的 `node_types` 和 `hierarchies` 列表各自替换默认列表，`hierarchies: []` 可关闭大纲提取和目录范围查询。属性值中的完整 Wiki 链接（如 `up: "[[Roadmap]]"`）使用配置的关系。未配置的键以自身的小写名称作为普通关系。可用顶层 `tree_scope` 指定属性边所属的树。[内置设置](internal/index/default.yaml)

对于启用大纲的笔记，每个列表项的首个笔记链接代表该项。嵌套项向最近有链接的上级项生成层级边。例如 `MOC.md` 的 `[[Parent]]` 下缩进一个 `[[Child]]`，即声明 `Child → Parent`，作用域为 `moc:MOC.md`。笔记详情按声明文件 `origin` 列出链接。任一端尚未建立时保留原始引用；两端都能解析后，边进入图。修改或删除 MOC 会清理相应声明。修改规则会重算类型、标签和边，字节未变的文件继续使用原分块和向量。

### 图筛选

每条 `hierarchies` 规则需要唯一的 `name`，`source` 可取 `indented_list` 或 `filesystem_path`。`indented_list` 生成的边以 `hierarchy` 标出规则名。一个大纲命中多条规则时，可以按各自的规则名选择。同一个规则生成的多棵 MOC 树可通过 `tree_scope` 区分，例如 `moc:导航.md`。

| 字段 | 含义 |
| --- | --- |
| `include_relations` / `exclude_relations` | 按归一化后的关系名称选择，例如 `parent`、`depends_on` 或 `links_to` |
| `include_hierarchies` / `exclude_hierarchies` | 按 `hierarchies[].name` 选择，例如 `moc_outline` 或自定义规则名 |
| `is_hierarchy` | 传 `true` 只使用层级边，传 `false` 只使用普通边。层级属性边也有此标记 |

同一包含列表中的名称满足任一即可，不同字段的条件同时成立，排除优先。省略字段或传空列表时沿用全部候选。HTTP 图、邻居、祖先和环路接口用重复的查询参数表示列表，例如 `GET /api/graph?center=Roadmap.md&include_relations=parent&exclude_hierarchies=moc_outline`。有中心节点时，遍历和输出都使用筛选条件。全库图保留节点目录，并按条件筛边。

`POST /api/query` 和 MCP `query_vault` 把同名字段放入 `scope`，MCP `inspect_graph` 放在参数顶层。以下查询沿 `moc_outline` 规则找后代。

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["Roadmap.md"],
    "direction": "descendants",
    "include_hierarchies": ["moc_outline"]
  }
}
```

目录层级以已启用的 `filesystem_path` 规则名作为 `scope.tree_scope`，配合目录锚点和 `direction: "descendants"`，例如 `tree_scope: "folder_tree"` 与 `anchors: ["projects"]`。用 `scope.folder` 可以给逻辑遍历叠加目录裁剪。

## 统一查询

`POST /api/query` 接受最多 64 KiB 的 JSON，沿用 `X-Leaf-Request: 1`。下例在 Roadmap 的后代中检索带指定标签的项目，并附上逻辑祖先和两跳关联笔记。

```json
{
  "q": "索引",
  "mode": "hybrid",
  "scope": {
    "anchors": ["Roadmap.md"],
    "direction": "descendants",
    "tree_scope": "moc:导航.md"
  },
  "include_types": ["project"],
  "tags": ["work/backend"],
  "limit": 10,
  "enrich": {"ancestors": true, "related": 2, "relations": ["depends_on", "parent"]}
}
```

| 模式 | 召回来源 |
| --- | --- |
| `hybrid`（默认） | 融合全文和语义结果。本地模型或向量不可用时使用全文结果 |
| `keyword` | 在 SQLite 索引中搜索路径、标题、正文，支持 FTS5 和短词子串匹配 |
| `semantic` | 在允许的路径内按最佳分块的余弦相似度召回。模型或向量未就绪返回 409 |
| `grep` | 从磁盘逐行区分大小写匹配最新 UTF-8 Markdown。可传 `regex: true` 使用 Go 正则，每篇返回首个匹配的行号和片段。跳过含无效 UTF-8 或单行超过 1 MiB 的文件。已索引笔记使用索引标题，新文件使用文件名去掉扩展名 |
| `graph_only` | 直接返回满足范围和过滤条件的节点。可省略 `q` |

- 省略 `scope` 时查询全库。`direction` 支持 `self`、`ancestors`、`descendants`、`siblings` 和 `neighbors`。后四种默认只返回可达的其他节点，可用 `include_self: true` 加入锚点。`max_depth` 限制跳数；邻居默认一跳，兄弟通过共同父节点计算为两跳。层级遍历会去重并识别已访问节点。
- 多个锚点默认取并集，`combine: "intersect"` 取交集。`tree_scope` 选择一棵树。边筛选字段作用于锚点遍历，也用于补充祖先与关联证据。
- `include_types` 匹配任一列出的类型，`exclude_types` 排除指定类型。`tags` 要求全部匹配。默认排除 `supersedes` 边的目标，`include_superseded: true` 可纳入这些笔记。限定范围、标签和类型时使用当前已索引路径；不限范围的 `grep` 也能命中尚未建立索引的新文件。
- 响应为 `{mode, items}`。每项包含路径、标题、得分、锚点距离及命中摘要。`semantic` 的基础分是最佳分块的余弦相似度，`hybrid` 按名次做 RRF 融合（常数 60），`keyword` 取全文检索名次的倒数（从 1 开始），`grep` 与 `graph_only` 的基础分为 1。限定拓扑或目录范围时，正分乘以 `1 + 1/(1+depth)`，负的语义分数除以同一系数，零分保持为零。限定范围后的语义正分可能超过 1。`limit` 默认 25，可取 1–100，同分时按路径排序。
- `enrich.ancestors` 附最多六层逻辑面包屑。`enrich.related` 可取 0、1、2，返回最多 50 个关联节点。每一跳都跳过已被替代的笔记，传 `include_superseded: true` 可纳入。`enrich.relations` 可以在边筛选的基础上进一步限定关联关系。关联项的 `via` 是到达该项的上一跳。每条 `evidence` 包含声明文件、关系、层级规则名、作用域和原文片段，`direction: "out"` 表示从 `via` 指向关联笔记，`"in"` 表示关联笔记指向 `via`。

### 上下文打包与巡检

`pack_context` 接受 `{"query":{"q":"索引","mode":"keyword"},"max_chars":4000}`。它自动补充祖先和关联证据，默认查询一跳，沿用 `query.enrich.related: 2` 查询两跳。返回的 Markdown `context` 按命中、祖先和关联证据排布，重复引文只出现一次。`max_chars` 默认 6000，可取 1–50000，按 Unicode 字符计量 `context`，响应附 `characters` 和 `truncated`。

`diagnose_vault` 返回 `link_issues`、`hierarchy_cycles`、`isolated_notes` 和 `stale_links`，以及检查所用的 `graph_revision`。链接问题包括缺失、歧义、越界或无效引用，以及缺失或歧义的标题锚点。环路按 `tree_scope` 分组，每项列出同一环路组中相互可达的路径。孤立笔记与其他已索引笔记之间没有已解析的有向边。过时链接指活跃笔记指向了已被 `supersedes` 替代的笔记。每组的 `total` 给出完整数量，`items` 至多返回 `limit` 条，默认 100，可取 1–1000。

## 后端开发

数据库基线在 `internal/dbsql/sql/migrations/001_base.sql`，FTS5 定义在 `internal/dbsql/sql/search.sql`，查询在 `internal/dbsql/sql/queries`。修改 SQL 后，用 sqlc v1.30.0 运行 `go generate ./internal/dbsql`，并提交生成的 Go 文件。常规构建只需 Go。设置 `CGO_ENABLED=0` 以及目标 `GOOS`、`GOARCH`，即可交叉构建对应平台的可执行文件。

`go test ./...` 运行后端测试。已安装本地模型时，设置 `LEAF_TEST_BGE_DIR` 后运行 `go test -count=1 ./internal/semantic` 可执行真实推理测试。
