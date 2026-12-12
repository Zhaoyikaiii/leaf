# Leaf

[English](README.md) · [桌面版](docs/reference.zh-CN.md#桌面版) · [HTTP API](docs/reference.zh-CN.md#http-api) · [MCP](docs/reference.zh-CN.md#mcp)

Leaf 是本地 Markdown 知识库。你可以搜索笔记，在画布上沿链接阅读，也可以让 AI 通过 MCP 查询共享视图。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/canvas-dark.jpg">
  <img src="docs/images/canvas-light.jpg" width="100%" alt="Leaf 画布上并排显示三篇相互关联的笔记">
</picture>

## 快速开始

安装 [Go](go.mod) 和 Node.js 24，在 macOS 或 Linux 上从仓库根目录运行以下命令。

```sh
go build -o bin/leaf .
npm --prefix viewer ci
npm --prefix viewer start -- examples/Atlas
```

打开 [Leaf](http://127.0.0.1:5173/)，按 `⌘ K` 搜索。将 `examples/Atlas` 换成自己的笔记目录即可使用本地知识库。

## 共享视图

把筛选条件保存在 [`.leaf/views.yaml`](examples/Workspace/.leaf/views.yaml)。侧栏默认显示近 3 天更新的笔记，可切换到「近 7 天」或「全部」。

AI 通过 `describe_schema` 获取视图名称，用 `query_vault` 查询。侧栏的时间筛选不影响 AI 查询。[查看项目查询示例](docs/reference.zh-CN.md#按项目查询共享视图)。

[画布指南](viewer/README.md) · [完整参考](docs/reference.zh-CN.md)
