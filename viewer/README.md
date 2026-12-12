# Leaf Viewer

Leaf Viewer 可以在 MyGo 桌面应用或浏览器中浏览 Markdown 图谱、检索笔记和阅读正文。

## MyGo 桌面版

把本仓库与 [Leaf](https://github.com/Zhaoyikaiii/leaf) 并排放在同一父目录下。在本仓库运行以下命令。

```sh
go install github.com/egoist/mygo/cmd/mygo@v0.11.1
npm ci
(cd ../leaf && mygo build -skip-dmg)
```

在 Apple 芯片 Mac 上，双击 `../leaf/build/darwin-arm64/Leaf.app` 即可启动。按 `⌘ O` 选择笔记库，按 `⌘ K` 检索。桌面版通过 MyGo 调用 Go，退出再打开会恢复上次的库和卡片布局。构建时自动生成 `src/mygo.ts` 并嵌入 `dist-desktop`，不会改动浏览器预览用的 `dist`。


## 同时启动 Leaf 与 Viewer

将两个仓库放在同一父目录下，先构建 Leaf，再从 Viewer 启动。以下示例适用于 macOS 和 Linux。

```sh
(cd ../leaf && go build -o bin/leaf .)
npm ci
npm start -- /path/to/notes
```

访问 [Leaf Viewer](http://127.0.0.1:5173/)。省略路径时，点击顶部的“打开文件夹”选择知识库。按 Ctrl+C 停止本次启动的两个服务。服务只监听本机回环地址。

- `LEAF_BIN` 可指定已编译的 Leaf 程序路径。Windows 默认使用 `../leaf/bin/leaf.exe`。
- `LEAF_PORT` 和 `LEAF_VIEWER_PORT` 分别指定后端、前端端口，默认是 4318 和 5173。
- `LEAF_MODEL_DIR` 指定本机 BGE 模型目录。`LEAF_DATA` 指定库外的索引缓存目录。两项留空时使用 Leaf 的默认值。

## 在无限画布上阅读

默认进入「画布」。单击节点或标题即可在画布上打开笔记，也可以点「添加笔记」或按 `⌘ K` / `Ctrl K` 搜索后打开。

- 点正文里的笔记链接，或在「关联笔记」里选一篇链接或反向链接，下一篇会在旁边展开。同一篇笔记只打开一次，再次访问会定位到原卡。
- 从一张卡片打开多篇笔记可以展开分支。箭头记录走过的方向，原始链接方向见「关联笔记」。
- 拖标题栏移动卡片，拖右下角调整大小。卡片内滚动阅读，拖空白处平移画布，滚轮或捏合缩放。
- 用右上角的箭头或 `Alt ←` / `Alt →` 后退和前进。按 `0` 查看所有卡片，按 `F` 定位当前卡片，点右上角的篇数可直接选一篇。
- 在全文和混合搜索中，输入多个空格分隔的关键词，会按标题和路径给出最多三条“快速打开”建议。语义搜索只考虑已生成向量的文本块，点击覆盖率可检查进度。
- 浏览器版在当前标签页按知识库保存卡片路径、位置、大小和访问记录。刷新后会重新读取正文。移动、连线和关闭卡片都不会改写笔记。

## 浏览图谱

- 切到「图谱」后，单击节点或标题查看笔记和反向链接，双击进入局部图。拖动节点临时调整布局，拖动空白处平移。位置只保存在当前页面，操作不会改写 Markdown。
- 滚轮或双指捏合缩放。点按缩略图可定位，按 `F` 定位所选节点，按 `0` 适应全图。点按缩放百分比可重置拖动位置。
- 按 `/` 按名称、路径、类型和关系筛选，切换到列表可按标题、类型或关联数排序。
- 按 `⌘ K` 或 `Ctrl K` 搜索，方向键选择，回车打开。支持全文、混合、语义和实时 grep。语义搜索需要本机模型和向量索引，实时模式可开启正则表达式。按 `?` 查看全部操作。

## 分开启动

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

分开运行时默认连接 4317 端口。若 Leaf 使用其他端口，构建前将 `LEAF_API_ORIGIN` 设为该 HTTP 来源。
