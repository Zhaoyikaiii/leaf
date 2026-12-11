# Leaf

Leaf 是本地 Markdown 索引服务。给它一个目录，它从 Markdown 语法树中提取标题和链接，在 SQLite 保存可重建的索引，对本机客户端提供 JSON API。笔记以仓库相对路径标识，标题取正文第一个一级标题，缺省使用文件名。用户可以沿用自己的目录、文件名和 frontmatter。

## 启动

在仓库根目录运行（Go 版本见 `go.mod`）。

```powershell
go build -o bin/leaf.exe .
.\bin\leaf.exe -root 'D:\workspace\TheForest' -data 'D:\workspace\leaf\.leaf\indexes'
```

服务监听 `http://127.0.0.1:4317`。`-root` 可省略，之后用 `POST /api/library` 选择本机绝对路径。`-data` 指定源目录以外的缓存目录，缺省位于用户缓存中。每个源目录有独立数据库。可选的 `-viewer-origin http://127.0.0.1:5173` 允许该本机来源的独立浏览器客户端访问 API。

## 接入 API

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/api/library` | 传 `{"root":"D:/notes"}` 打开目录并开始索引。成功返回 202 |
| GET | `/api/status` | 查看当前目录、索引状态、错误、修订号和向量覆盖数 |
| POST | `/api/reindex` | 扫描当前目录的新增、修改和删除。成功返回 202 |
| GET | `/api/graph` | 返回节点 `{path,title}` 及去重的有向链接 `{source,target,relation}` |
| GET | `/api/neighbors?path=...&offset=0&limit=50` | 分页返回一跳邻居。方向为 `in`、`out` 或 `both`，`total` 为邻居文件数 |
| GET | `/api/note?path=...` | 取正文、标题位置与逐处链接。可区分路径歧义、目标缺失、标题片段状态和目标行号 |
| GET | `/api/search?q=...&mode=text&limit=25` | 搜索标题、路径和正文。每项含笔记路径、标题和摘要 |
| POST | `/api/vectors` | 使用本机模型异步建立缺失的分块向量；可在中断后续建 |
| GET | `/api/search?q=...&mode=semantic&limit=25` | 对已有向量做精确余弦检索，返回每篇笔记最相似的分块和分数 |

所有 POST 携带 `X-Leaf-Request: 1`。客户端应按 URL 查询参数规则编码路径或搜索词。打开目录或重新扫描后，等待 `indexing=false` 并检查 `error`。每轮扫描以同一事务提交。语义检索可在部分分块完成后使用，当前覆盖见 `vectors.indexed/total`，尚无向量时返回 409。

```powershell
$api = 'http://127.0.0.1:4317/api'
$headers = @{'X-Leaf-Request' = '1'}
Invoke-RestMethod -Method Post "$api/library" -Headers $headers -ContentType 'application/json' -Body '{"root":"D:/workspace/TheForest"}'
Invoke-RestMethod "$api/status"
Invoke-RestMethod "$api/search?mode=text&q=$([Uri]::EscapeDataString('索引'))"
```

## 索引行为

- 递归读取 UTF-8 Markdown。识别普通 Markdown 链接、引用式链接、Wiki 链接和 Markdown 嵌入。代码示例中的链接不会生成图边。文件名或标题有多个候选时保留歧义状态。反链从实际解析成功的有向链接取得。
- Ent 模型位于 `ent/schema`。文档、原文链接、文本分块、向量和目录身份存入 SQLite。全文查询使用 FTS5 trigram，短于三个字符时用子串匹配。每次扫描会核对文件哈希，仅重新解析内容发生变化的笔记；文件集合或内容变化时重新核对链接目标。
- 向量模型通过 `-model`、`LEAF_MODEL_DIR` 或本机默认模型目录指定；已验证 BAAI/bge-small-zh-v1.5 的 ONNX 导出。仅在显式请求后生成向量。精确检索时间随已生成的分块数增长。
- `go test ./...` 运行后端测试。已安装本地模型时，设置 `LEAF_TEST_BGE_DIR` 后运行 `go test -count=1 ./internal/semantic` 可执行真实推理测试。修改 Ent 模型后运行 `go generate ./ent`。
