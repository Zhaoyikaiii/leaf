# Leaf Viewer

Leaf Viewer 通过本机 Leaf HTTP API 浏览 Markdown 图谱、检索笔记和阅读正文。

## 本地预览

在一个 PowerShell 终端运行 Leaf。Leaf 会读取 TheForest 根目录的 `schema.yaml`。

```powershell
Set-Location D:/workspace/leaf
go build -o bin/leaf.exe .
./bin/leaf.exe -root D:/workspace/TheForest -viewer-origin http://127.0.0.1:5173
```

在另一个终端运行 viewer，然后打开 [本地预览](http://127.0.0.1:5173/)。

```powershell
Set-Location D:/workspace/leaf-viewer
npm ci
npm run build
npm run preview
```

按 `Ctrl K` 打开搜索，可按笔记类型筛选。语义搜索需要 Leaf 的本地模型和可用向量索引。若 Leaf 使用其他端口，构建前将 `LEAF_API_ORIGIN` 设为该 HTTP 来源。
