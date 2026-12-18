# Wuwei

Wuwei is a workbench for reading large local Markdown libraries with AI on an infinite canvas.

![The CS329Z course outline and an illustrated lecture tiled side by side on Wuwei’s dark canvas](docs/images/wuwei-canvas-dark.jpg)

- **Read side by side.** Follow links and backlinks, then tile notes and slides on a WebGL2 canvas with `⌥ T` or `Alt+T`.
- **Define a schema.** Set note types, required properties and relationships in `schema.yaml`. AI assistants can read the rules and validate edits through MCP.
- **Use hybrid search.** Combine full-text and local semantic search with filters for properties, folders and graph distance.
- **Share views with AI.** Run the same saved query from the sidebar or through MCP to find lectures in progress or marked for review.

![Quick views and the schema properties for lecture progress, mastery and review in light mode](docs/images/wuwei-schema-light.jpg)

## Quick start

Install Go, Node.js 24, Rust and `just`, then run these commands from the repository root.

```sh
just setup
just web examples/CS329Z
```

Open [Wuwei](http://127.0.0.1:5173/) and choose **Quick views → 待开始讲次** (not started). The [Stanford CS329Z demo](examples/CS329Z/README.md) includes 15 notes. All 11 lectures start at 0%. [`schema.yaml`](examples/CS329Z/schema.yaml) defines progress fields and [`.wuwei/views.yaml`](examples/CS329Z/.wuwei/views.yaml) defines six quick views.

## Connect AI (MCP)

On desktop, open **Settings → MCP** and choose a client to copy the setup command or configuration for the current vault.

From the repository root, run the first line to build Wuwei, then run the command for your client. Replace `$PWD/examples/CS329Z` with the absolute path to any local folder.

```sh
CGO_ENABLED=0 go build -o bin/wuwei .
claude mcp add wuwei -- "$PWD/bin/wuwei" mcp -root "$PWD/examples/CS329Z"
codex mcp add wuwei -- "$PWD/bin/wuwei" mcp -root "$PWD/examples/CS329Z"
```

In a new session, ask the assistant to read the rules with `describe_schema` and list a few notes with `query_vault` to verify the connection. See the [MCP configuration and tool reference](docs/reference.md#mcp).

[Reference](docs/reference.md) · [简体中文](README.zh-CN.md)

Format with `just fmt`, check with `just lint` and run tests with `just test`.
