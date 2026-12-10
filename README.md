# Leaf

Leaf keeps your project notes, tasks, and review history in a Git-backed Markdown vault. Open the board in Obsidian, or use the local CLI to find the evidence and handoff for a task.

## Pick up a task

In the sample project, a reviewer inherits [DEMO-01](projects/demo-app/sprints/sprint-01/task-01/spec.md) after its indexing checks pass. From the template root, use the [installed CLI](#getting-started) to index the vault and read the task.

```sh
leaf sync --no-pull
leaf task context DEMO-01
```

The command prints the latest handoff, including the next reviewer’s instructions.

```text
1. Open the [review request](approval.md) and check the linked evidence against the acceptance criteria.
2. After approval, update the task status and refresh the board.
```

Open the [review request](projects/demo-app/sprints/sprint-01/task-01/approval.md) and [verification output](projects/demo-app/sprints/sprint-01/task-01/evidence-01.md) to follow the example on GitHub. An Orca agent in a separate workspace can retrieve the same handoff through [Leaf for Orca](https://github.com/Zhaoyikaiii/leaf-orca-plugin#read-a-handoff).

## Features

The Go CLI builds the local index with Ent and SQLite. The SQLite driver is pure Go and requires no C compiler.

- **A graph of your Markdown files.** Each file is indexed as an Ent `Note` with a unique vault-relative path (`rel_path`). Node types are `note`, `rule`, `project`, `kanban`, `sprint`, `task`, `evidence`, `handoff`, and `approval`. Ent also defines the relationship types `links_to`, `belongs_to`, `governed_by`, `evidenced_by`, `depends_on`, `handed_off_by`, and `reviewed_by`.
- **Configurable vault layout.** Choose your own folder structure, frontmatter field names, and board columns in [.forest/config.toml](.forest/config.toml).
- **Task hierarchy and rules.** Follow a task up to its sprint, board, and project, or out to its evidence, handoffs, and approvals. Leaf links applicable rules through `governed_by` using each rule's `scope` (`global`, `project`, `sprint`, or `task`) or an explicit `rules` field.
- **Two-way Obsidian Kanban sync.** Run `leaf kanban sync` to render task, evidence, handoff, and approval information in [kanban.md](kanban.md). After dragging a card to another column in Obsidian, run `leaf kanban apply` to write its new status back to the task's frontmatter and refresh the index.
- **Incremental indexing after Git sync.** Git tracks the source files and ignores the local SQLite database at `.forest/index.db`. The `leaf sync` command can pull the configured upstream branch, then uses SHA-256 file hashes to update changed graph nodes, relationships, and FTS5 full-text entries.
- **Evidence-based approvals.** Review is manual by default. Each request needs at least one valid piece of evidence and includes links to applicable rules. When automatic approval is enabled and a request qualifies, the approval records the reason and the evidence that passed.

## Getting started

### 1. Set up your vault and its Git remote

Building Leaf from source requires Go 1.27.4 or later. Clone the template and install the CLI. From the repository root, `just setup` runs the same Go installation command if you use `just`.

```sh
git clone https://github.com/Zhaoyikaiii/leaf.git
cd leaf
go -C cli install ./cmd/leaf
```

Make sure Go's binary directory is on your `PATH`. To sync your own vault, replace the example URL below with the Git repository where you want to store your notes. The command configures the upstream and installs a post-merge hook that refreshes the local index.

```sh
leaf init --upstream 'https://github.com/<you>/<your-vault>.git' --branch main --install-hook
```

### 2. Open the vault in Obsidian

In Obsidian, select **Open folder as vault** and choose the repository root. You can enable the **Kanban** community plugin to view `kanban.md` as a board and **Obsidian Git** to manage Git from Obsidian.

### 3. Sync and search

```sh
# Pull upstream changes, update the local index, and refresh the board.
leaf sync

# Sync the local files and board without pulling from Git.
leaf sync --no-pull

# Apply card moves from the Obsidian board to task files and refresh the index.
leaf kanban apply

# Search by keyword. With a local embedding model, this also finds related sections.
leaf search --query "graph"

# List pending tasks whose prerequisites are complete. Unresolved dependencies block a task.
leaf task list --ready

# Read a task's project, board, sprint, rules, latest handoff, evidence, approvals, and related notes.
leaf task context DEMO-01

# Follow graph links up to two hops from the task.
leaf graph DEMO-01 --depth 2

# Run a read-only SQL query against the local index.
leaf query "SELECT note_id, kind, status, rel_path FROM notes ORDER BY kind, note_id"
```

### 4. Connect an AI agent through MCP

```sh
# Print client configuration for Codex, Claude Code, Zed, or Cursor.
leaf mcp config

# Start the MCP server over standard input and output. Clients launch it to access 12 tools.
leaf mcp serve
```

### 5. Install the Orca plugin

The Leaf plugin supports Orca 1.4.276 and later. It lets agents in different code workspaces use one Leaf vault. An agent working in an application repository can look up a task and record test evidence. Another agent can then read the handoff from a different workspace.

1. On the machine that runs the Orca agent, install Leaf from the root of this source repository and bind the vault to share. The example uses the current checkout as the vault. To use a different vault, replace `.` with the path to the folder containing its `.forest/config.toml`. The `leaf` executable must be on the `PATH` available to Orca.

   ```sh
   go -C cli install ./cmd/leaf
   leaf --vault-root . mcp bind
   ```

2. With Orca running, install the plugin from its public release and review the local command Orca displays. For a local source checkout, use `orca plugin install ./cli/plugins/orca --json` instead. [Leaf for Orca](https://github.com/Zhaoyikaiii/leaf-orca-plugin)

   ```sh
   orca plugin install Zhaoyikaiii/leaf-orca-plugin@v0.1.0 --json
   ```

3. Under **Settings → MCP servers**, find the plugin's `leaf` server and select the workspaces that may access it. Open a new agent session and ask it to call `vault_config`. Check that `vault_root` is the vault you bound, then call `task_context` with an existing task ID. Agents with access can write evidence, handoffs, and approval requests to that vault.

The binding is local to the operating system user on each host. If you move the vault, run `leaf --vault-root . mcp bind` from its new location and restart the affected sessions. To use Leaf on another Orca host, install the CLI and plugin there and bind that host's local vault. [Orca plugin manifest reference](https://github.com/stablyai/orca/blob/main/docs/reference/plugin-manifest.md#mcpservercontribution) · [MCP servers and workspace settings](https://orca.dev/docs/agents/mcp-servers)

## Optional local semantic search

Set `model_dir` in the `[embedding]` section to an ONNX model directory containing `tokenizer.json` and either `model.onnx` or `onnx/model.onnx`. Relative paths resolve from the vault root. When `model_dir` is empty, Leaf checks `LEAF_MODEL_DIR`, then the model cache at `$XDG_CACHE_HOME/leaf/models/<model>` or `~/.cache/leaf/models/<model>`. New vaults default to `BAAI/bge-small-en-v1.5`. Existing vaults can keep their configured model, including `BAAI/bge-small-zh-v1.5`.

Once the model is in place, run `leaf sync --no-pull` to generate embeddings for existing sections. Search combines FTS5 results with sections ranked by cosine similarity. The `leaf task context` command can show matching sections, and sync can suggest similar notes to link. The MCP server releases its inference session after 300 idle seconds by default. Set `idle_timeout_seconds = 0` to disable that timeout. Full-text and graph search remain available if model files are missing or `enabled = false`.

If sync reports `index committed`, the text index has been saved and some section embeddings are still pending. If an error occurs while recording evidence or an approval, the `saved to` message identifies the file already written. After resolving the inference error, run `leaf sync --no-pull` or call the MCP tool `vault_sync` to generate the missing embeddings. Explicit syncs also suggest links between similar notes. The automatic refresh before an MCP read skips that calculation.

## Configuration

Edit [.forest/config.toml](.forest/config.toml) to configure the vault.

- `[sync]` sets the upstream remote and branch and controls automatic pulls and board refreshes.
- `[index]` sets the local SQLite database path and the directories to exclude.
- `[schema]` and `[schema.frontmatter]` set default directories for new documents and map field names, including workflow timestamps, evidence outcomes, and reviewers.
- `[kanban]` sets the default board columns and the task statuses used after approval decisions. The ordered `[[kanban.lanes]]` entries define each column's name, canonical status, aliases, and completion flag.
- `[workflow.auto_approve]` is disabled by default. When enabled, Leaf refreshes the Markdown text and graph relationships before checking a task's tags and evidence. The task must match `allowed_tags` and avoid `denied_tags`. When `require_passed_evidence = true`, at least one piece of evidence linked to the request must have the result `passed`. Any result of `failed`, `fail`, or `error` sends the request to a human reviewer. Leaf updates section embeddings after it writes the approval.

## License

The Leaf software, Orca plugin, software documentation, and reusable templates use the MIT License. Authors retain their existing rights to personal vault content, including notes, task records, and board content. [License and scope](LICENSE)
