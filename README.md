# Leaf

[简体中文](README.zh-CN.md) · [Desktop app](docs/reference.md#desktop-app) · [HTTP API](docs/reference.md#http-api) · [MCP](docs/reference.md#mcp)

Leaf is a local Markdown reading and collaboration workbench built for large knowledge bases: maintained primarily by AI through explicit schemas, optimized for frequent reading and hybrid graph/relational queries, and integrated with Herdr for parallel multi-workspace workflows.

![Leaf workbench showing linked notes on an infinite canvas alongside an integrated Herdr agent terminal panel](docs/images/workbench-canvas.jpg)

## Core Concepts & Capabilities

- **Schema-Driven Maintenance for Large Knowledge Bases**
  Designed for long-lived vaults with thousands of notes and dense links. Define entity types, required properties, hierarchy/dependency/supersession relations, and lint rules in `schema.yaml`. AI assistants connect via built-in dynamic HTTP MCP (which follows the active workspace automatically) or stdio MCP to scaffold, link, update, and validate notes against the schema.
- **Built for Frequent Reading**
  While AI handles structured maintenance, humans stay focused on reading and decisions. Open linked notes side by side on an infinite canvas with pinned cards, outline navigation, dock hiding, and minimap framing for effortless multi-note comparison.
- **Hybrid Graph & Relational Queries**
  Combine full-text search (FTS), local vector semantic search, property filters, and multi-hop graph traversal. Query by relation type, direction, hop depth, hierarchy subtree, and structured properties to trace context and evidence chains quickly.
- **Schema-Backed Shared Views**
  Build reusable quick queries on top of your schema in [`.leaf/views.yaml`](examples/Workspace/.leaf/views.yaml) (such as active tasks, unverified evidence, or sprint boards). Humans and AI share the same definitions: choose a view from **Quick views** at the lower left and filter the results by date, while AI discovers views via `describe_schema` and queries them with `query_vault` scoped by project or folder. [See a project query](docs/reference.md#query-a-shared-view-by-project).
- **Entity workflows**
  Click **Workflows** at the lower left of the canvas, then open [Workflow Designer](docs/reference.md#entity-workflows) at the top of the sidebar. Connect note creation or property changes to validated edits and agent prompts. The [Workspace example](examples/Workspace/.leaf/workflows.yaml) archives a project when its last task finishes.
- **Herdr-Integrated Multi-Workspace Workbench**
  Integrates cross-platform Herdr terminals and multi-machine management (local plus SSH / `--via` remote hosts) directly into the client so you can operate multiple workspaces in parallel:
  - Isolate tasks across **workspace groups**, each preserving its own note layout and live canvas terminal sessions without disconnecting when switching groups.
  - Place terminals directly on the canvas next to notes, hide them into the Dock while keeping sessions alive, right-click to move them to the left sidebar, or jump straight to the Herdr desktop window.
  - Agents running on local or remote machines can inspect live canvas state and open or organize notes through dynamic MCP.

## Quick start

Install [Go](go.mod), Node.js 24 and [just](https://github.com/casey/just). Run these commands from the repository root to start the local web viewer.

```sh
just setup
just web examples/Atlas
```

Open [Leaf](http://127.0.0.1:5173/) and press `⌘ K` (`Ctrl K` on Windows/Linux) to search. Replace `examples/Atlas` with your own Markdown folder to use your vault; see the [Desktop app guide](docs/reference.md#desktop-app) to build and run the desktop client.

[Viewer guide](viewer/README.md) · [Full reference](docs/reference.md)

## Pre-commit checks

Run `just setup` once per clone to download Go modules, install viewer dependencies and enable Git hooks locally. For subsequent launches, use `just web examples/Atlas`.

Git runs `just pre-commit` to format staged Go files and lint the staged viewer when non-Markdown files under `viewer/` change. If a partially staged Go file needs formatting, the hook stops so you can format it and restage the intended changes.

Use `just fmt` to format tracked Go files, `just lint` to check Go formatting and run `go vet` and frontend lint, and `just test` to run both test suites. Run `just --list` for all commands.
