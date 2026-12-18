# Leaf

[English](README.md) · [桌面版](docs/reference.zh-CN.md#桌面版) · [HTTP API](docs/reference.zh-CN.md#http-api) · [MCP](docs/reference.zh-CN.md#mcp)

Leaf 是面向大型本地 Markdown 知识库的阅读与协作工作台：以 Schema 约束知识结构、主要由 AI 维护知识库，面向高频阅读与混合图/关联查询，并集成 Herdr 终端支持多工作区并行协作。

![Leaf 工作台：在无限画布中沿链接阅读大型知识库，并集成 Herdr Agent 终端并行协作](docs/images/workbench-canvas.jpg)

## 核心理念与能力

- **面向大型知识库，以 Schema 驱动 AI 维护**
  面向成百上千篇笔记、复杂关系交织的长期知识库。通过 `schema.yaml` 声明实体类型、必填属性、层级/依赖/替代等关系语义与校验规则；AI 助手通过内置动态 HTTP MCP（随当前工作区自动切换）或 stdio MCP 按 Schema 规范创建、关联、更新并校验笔记，把繁琐的整理与一致性维护交给 AI。
- **为高频阅读而设计**
  人只需专注于阅读、思考与决策。无限画布支持沿双链与关系并排展开多篇笔记，配合卡片固定、目录导航、Dock 收起与缩略图定位，让高频查阅与跨文档对照保持清晰上下文。
- **混合图查询与关联查询**
  结合全文检索（FTS）、本地向量语义搜索、属性过滤与图谱遍历，支持按关系类型、方向、跳数、归属子树和属性条件进行混合图查询与关联查询，快速沿关系网定位上下文与证据链。
- **基于 Schema 的 View 快捷查询（共享视图）**
  在 Schema 之上通过 [`.leaf/views.yaml`](examples/Workspace/.leaf/views.yaml) 沉淀常用筛选与分组视图（如「进行中的任务」「待核查的证据」「项目想法」等）。人机共享同一套视图定义：在左下角「快捷视图」选择视图，按时间范围浏览笔记，AI 通过 `describe_schema` 发现视图并用 `query_vault` 复用查询、按项目目录限定范围。[查看项目查询示例](docs/reference.zh-CN.md#按项目查询共享视图)。
- **实体工作流**
  点击画布左下角的「工作流」，从侧栏顶部打开[工作流设计器](docs/reference.zh-CN.md#实体工作流)，将笔记创建或属性变化连接到经过校验的写入和智能体提示。[Workspace 示例](examples/Workspace/.leaf/workflows.yaml) 会在最后一个任务完成时归档项目。
- **集成 Herdr 的多工作区并行工作台**
  原生集成跨平台 Herdr 终端与多机器能力（本机与 SSH / `--via` 远端机器），让 Leaf 成为可并行操作多个工作区与终端的工作台：
  - 通过多个**工作区组**隔离不同任务主题，每个工作区组独立保持打开的笔记卡片与画布终端连接，切换工作区不断连；
  - 终端既可放在画布中与笔记并排对照、隐藏到 Dock 保活，也可右键移到左侧栏专注交互或直接切到 Herdr 桌面窗口；
  - 运行在本机或远端机器上的 Agent 可通过动态 MCP 实时读取当前画布上下文并直接联动打开或整理笔记。

## 快速开始

安装 [Go](go.mod)、Node.js 24 和 [just](https://github.com/casey/just)，从仓库根目录运行以下命令启动 Web 预览版。

```sh
just setup
just web examples/Atlas
```

打开 [Leaf](http://127.0.0.1:5173/)，按 `⌘ K`（Windows/Linux 为 `Ctrl K`）即可搜索。将 `examples/Atlas` 替换为自己的 Markdown 目录即可使用本地知识库；桌面端构建与运行方式见 [桌面版文档](docs/reference.zh-CN.md#桌面版)。

[画布指南](viewer/README.md) · [完整参考](docs/reference.zh-CN.md)

## 提交前检查

每次克隆后运行一次 `just setup`，即可下载 Go 依赖、安装前端依赖并为当前仓库启用 Git 钩子。之后启动只需运行 `just web examples/Atlas`。

提交时 Git 会自动运行 `just pre-commit`，格式化已暂存的 Go 文件，并在 `viewer/` 下的非 Markdown 文件有改动时检查暂存版本。如果部分暂存的 Go 文件需要格式化，提交会暂停，方便你格式化后重新选择要暂存的内容。

运行 `just fmt` 格式化 Git 跟踪的 Go 文件，`just lint` 检查 Go 格式、运行 `go vet` 和前端 lint，`just test` 运行前后端测试。用 `just --list` 查看全部命令。
