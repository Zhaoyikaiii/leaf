# Leaf

Leaf 是本地 Markdown 索引服务。给它一个目录，它从 Markdown 语法树中提取标题和链接，在 SQLite 保存可重建的索引，对本机客户端提供 JSON API。笔记以仓库相对路径标识，标题取正文第一个一级标题，缺省使用文件名。用户可以沿用自己的目录、文件名和 frontmatter。

## 启动

在仓库根目录运行（Go 版本见 `go.mod`）。

```powershell
$env:CGO_ENABLED = '0'
go build -o bin/leaf.exe .
.\bin\leaf.exe -root 'D:\notes'
```

服务监听 `http://127.0.0.1:4317`。`-root` 可省略，之后用 `POST /api/library` 选择本机绝对路径。`-data` 指定源目录以外的缓存目录，缺省位于用户缓存中。每个源目录有独立数据库。可选的 `-viewer-origin http://127.0.0.1:5173` 允许该本机来源的独立浏览器客户端访问 API。

## 接入 API

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/api/library` | 传 `{"root":"D:/notes"}` 打开目录并开始索引。成功返回 202 |
| GET | `/api/status` | 查看当前目录、索引状态、错误、修订号和向量覆盖数。`watchError` 记录文件监听错误 |
| POST | `/api/reindex` | 扫描当前目录的新增、修改和删除。成功返回 202 |
| GET | `/api/graph` | 返回全部节点（含 `path`、`title`、`node_type`）和去重的有向边（含 `source`、`target`、`relation` 和 `is_hierarchy`，有树作用域时附 `tree_scope`） |
| GET | `/api/graph?center=...&hops=2&limit=500` | 沿出链和入链广度优先遍历，返回选中节点之间的边。跳数范围 0–6，节点上限 1–5000，含中心笔记 |
| GET | `/api/neighbors?path=...&offset=0&limit=50` | 分页返回一跳邻居。方向为 `in`、`out` 或 `both`，`total` 为邻居文件数 |
| GET | `/api/ancestors?path=...&scope=...` | 沿标记为 `is_hierarchy` 的边向上最多六层，返回 `items` 中的路径、标题、最短深度，由远及近排列。省略作用域时跨树查询 |
| GET | `/api/parent-cycle?path=...&scope=...` | 返回指定树中一条首尾相同的环路路径 `cycle`，无环时返回空数组。省略路径检查整棵树，省略作用域检查未指定 `tree_scope` 的关系 |
| GET | `/api/note?path=...` | 取正文、标题位置与逐处链接。可区分路径歧义、目标缺失、标题片段状态和目标行号 |
| POST | `/api/query` | 统一查询。请求体指定召回模式、拓扑范围、过滤条件和关联上下文 |
| POST | `/api/vectors` | 使用本机模型异步建立缺失的分块向量；可在中断后续建 |

所有 POST 携带 `X-Leaf-Request: 1`。客户端应按 URL 查询参数规则编码路径或搜索词。打开目录或重新扫描后，等待 `indexing=false` 并检查 `error`。每轮扫描以同一事务提交。语义检索可在部分分块完成后使用，当前覆盖见 `vectors.indexed/total`，尚无向量时返回 409。

```powershell
$api = 'http://127.0.0.1:4317/api'
$headers = @{'X-Leaf-Request' = '1'}
Invoke-RestMethod -Method Post "$api/library" -Headers $headers -ContentType 'application/json' -Body '{"root":"D:/workspace/TheForest"}'
Invoke-RestMethod "$api/status"
Invoke-RestMethod -Method Post "$api/query" -Headers $headers -ContentType 'application/json; charset=utf-8' -Body '{"q":"索引","mode":"hybrid"}'
```

## 索引行为

- 递归读取 UTF-8 Markdown。识别普通 Markdown 链接、引用式链接、Wiki 链接和 Markdown 嵌入。代码示例中的链接不会生成图边。文件名或标题有多个候选时保留歧义状态。反链从实际解析成功的有向链接取得。
- 文档、链接、分块和向量保存在同一个 SQLite 缓存库中。切换到此格式时先停服、清空旧的派生缓存，下次打开库会从 Markdown 重建，模型向量可通过 `POST /api/vectors` 重新生成。全文检索使用 FTS5 trigram，短于三个字符的查询使用子串匹配。
- Linux 和 macOS 通过 fsnotify 监听目录。Windows 使用单个 `ReadDirectoryChangesW` 句柄递归监听笔记库，让编辑器可以重命名含有子目录的文件夹。各平台都会合并事件，普通编辑按路径核对内容哈希，目录结构变更和事件溢出触发全量核对。`POST /api/reindex` 可随时手动核对整个目录。
- SQLite 使用 WAL、单写连接及最多四个并发读连接。每个连接的页缓存目标约为 4 MiB。进程启动时从 SQLite 装入节点元数据和双向邻接表，后续在索引事务提交时发布图更新。大库可用带 `center` 的图接口限制返回范围。
- 如需保留已生成的向量，可在服务正常关闭、WAL 写回后复制对应的 `.sqlite` 文件。运行中备份请使用 SQLite 的在线备份接口。
- 向量模型通过 `-model`、`LEAF_MODEL_DIR` 或本机默认模型目录指定；已验证 BAAI/bge-small-zh-v1.5 的 ONNX 导出。仅在显式请求后生成向量。精确检索时间随已生成的分块数增长。

## 笔记库规则

在笔记库根目录放置可选的 `schema.yaml`。节点类型取第一条命中的规则，同一条规则中的条件须全部满足，未命中时为 `note`。文件名正则匹配含扩展名的文件名。路径使用相对于库根的正斜杠，标签取自顶层 `tags` 标量或列表。

```yaml
ignore:
  paths: ["templates/**", "**/.git/**"]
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

省略的配置段沿用内置设置。关系规则按键覆盖内置别名，其余显式列表替换对应列表。`hierarchies: []` 可关闭大纲提取和目录范围查询。属性值中的完整 Wiki 链接（如 `up: "[[Roadmap]]"`）使用配置的关系。未配置的键以自身的小写名称作为普通关系。可用顶层 `tree_scope` 指定属性边所属的树。[内置设置](internal/index/default.yaml)

对于启用大纲的笔记，每个列表项的首个笔记链接代表该项。嵌套项向最近有链接的上级项生成层级边。例如 `MOC.md` 的 `[[Parent]]` 下缩进一个 `[[Child]]`，即声明 `Child → Parent`，作用域为 `moc:MOC.md`。笔记详情按声明文件 `origin` 列出链接。任一端尚未建立时保留原始引用；两端都能解析后，边进入图。修改或删除 MOC 会清理相应声明。修改规则会重算类型、标签和边，字节未变的文件继续使用原分块和向量。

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
  "enrich": {"ancestors": true, "related": 2}
}
```

| 模式 | 召回来源 |
| --- | --- |
| `hybrid`（默认） | 融合全文和语义结果。本地模型或向量不可用时使用全文结果 |
| `keyword` | 在 SQLite 索引中搜索路径、标题、正文，支持 FTS5 和短词子串匹配 |
| `semantic` | 在允许的路径内按最佳分块的余弦相似度召回。模型或向量未就绪返回 409 |
| `grep` | 从磁盘逐行区分大小写匹配最新 UTF-8 Markdown。可传 `regex: true` 使用 Go 正则，每篇返回首个匹配的行号和片段 |
| `graph_only` | 直接返回满足范围和过滤条件的节点。可省略 `q` |

- 省略 `scope` 时查询全库。`direction` 支持 `self`、`ancestors`、`descendants`、`siblings` 和 `neighbors`。后四种默认只返回可达的其他节点，可用 `include_self: true` 加入锚点。`max_depth` 限制跳数；邻居默认一跳，兄弟通过共同父节点计算为两跳。层级遍历会去重并识别已访问节点。
- 多个锚点默认取并集，`combine: "intersect"` 取交集。`tree_scope` 选择某棵逻辑树。`folder: "projects"` 可叠加目录裁剪；启用 `filesystem_path` 时，也可指定 `tree_scope: "folder_tree"`，以目录为锚点按 `descendants` 遍历。
- `include_types` 匹配任一列出的类型，`exclude_types` 排除指定类型。`tags` 要求全部匹配。默认排除 `supersedes` 边的目标，`include_superseded: true` 可纳入这些笔记。限定范围、标签和类型时使用当前已索引路径；不限范围的 `grep` 也能命中尚未建立索引的新文件。
- 响应为 `{mode, items}`。每项包含路径、标题、得分、锚点距离及命中摘要。文本召回按名次使用 RRF（常数 60），限定范围时按最短距离乘以 `1 + 1/(1+depth)`。`limit` 默认 25，可取 1–100，同分时按路径排序。
- `enrich.ancestors` 附最多六层逻辑面包屑；`enrich.related` 可取 0、1、2，返回最多 50 个上下文节点。关联项的 `via` 是实际经过的笔记，`evidence` 给出边的方向、声明文件、关系、作用域及原文片段。上下文从命中的笔记向外扩展。

## 后端开发

数据库基线在 `internal/dbsql/sql/migrations/001_base.sql`，FTS5 定义在 `internal/dbsql/sql/search.sql`，查询在 `internal/dbsql/sql/queries`。修改 SQL 后，用 sqlc v1.30.0 运行 `go generate ./internal/dbsql`，并提交生成的 Go 文件。常规构建只需 Go。设置 `CGO_ENABLED=0` 以及目标 `GOOS`、`GOARCH`，即可交叉构建对应平台的可执行文件。

`go test ./...` 运行后端测试。已安装本地模型时，设置 `LEAF_TEST_BGE_DIR` 后运行 `go test -count=1 ./internal/semantic` 可执行真实推理测试。
