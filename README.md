# Leaf

[简体中文](README.zh-CN.md) · [Desktop app](docs/reference.md#desktop-app) · [HTTP API](docs/reference.md#http-api) · [MCP](docs/reference.md#mcp)

Leaf is a local Markdown workspace. Search your notes, follow links on a canvas, and share saved queries with AI assistants over MCP.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/canvas-dark.jpg">
  <img src="docs/images/canvas-light.jpg" width="100%" alt="Three linked notes open side by side on the Leaf canvas">
</picture>

## Quick start

With [Go](go.mod) and Node.js 24 installed, run these commands from the repository root on macOS or Linux.

```sh
go build -o bin/leaf .
npm --prefix viewer ci
npm --prefix viewer start -- examples/Atlas
```

Open [Leaf](http://127.0.0.1:5173/) and press `⌘ K` to search. Replace `examples/Atlas` with your Markdown folder to use your own notes.

## Shared views

Save filters in [`.leaf/views.yaml`](examples/Workspace/.leaf/views.yaml). The sidebar shows the last 3 days by default. Choose 7 days or all dates to see older notes.

An AI assistant can discover views with `describe_schema` and run them with `query_vault`. The sidebar date filter stays local. [See a project query](docs/reference.md#query-a-shared-view-by-project).

[Viewer guide](viewer/README.md) · [Full reference](docs/reference.md)
