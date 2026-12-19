# Wuwei reference

[Home](../README.md) · [简体中文](reference.zh-CN.md) · [Desktop app](#desktop-app) · [Quick start](#getting-started) · [Shared views](#shared-views) · [Search](#search-and-retrieval) · [HTTP API](#http-api) · [MCP](#mcp)

**Search local Markdown notes and follow the links between them.** Wuwei builds a SQLite index you can recreate from your files. Read and edit notes on the canvas, browse project tasks in the sidebar, or ask an AI assistant to query the same shared view over MCP.

![The CS329Z course outline and an illustrated lecture side by side on Wuwei’s dark canvas](images/wuwei-canvas-dark.jpg)

[Download the desktop app](https://github.com/Zhaoyikaiii/wuwei/releases) or try [following the prerequisites in the CS329Z demo](#getting-started) in [Wuwei Viewer](../viewer/README.md).

## Desktop app

Extract the [desktop archive for your system](../README.md#quick-start) and launch Wuwei. When no vault is open, the welcome screen offers these choices.

- **Open a Markdown or Obsidian folder…** opens your existing files in place. No import or schema is required.
- **New vault** lets you choose [Personal notes](../examples/Personal/README.md), [Projects and tasks](../examples/Workspace/README.md), [Research and experiments](../examples/research) or [CS329Z course](../examples/CS329Z/README.md). Enter a **Vault name**, click **Choose location and create…** and select a parent folder.
- **Try the CS329Z demo** creates a copy of the course in `Wuwei/CS329Z` under your user configuration directory. Reopening the demo keeps your edits. Choose **CS329Z course** under **New vault** for a fresh copy elsewhere.
- **Recent** lists previously opened vaults. Removing an entry keeps the files on disk.

To switch vaults, open **Settings → Vault** (`⌘O` on macOS or `Ctrl+O` on Windows/Linux). You'll find the same choices there.

Choose **Use system language** (the default), **简体中文** or **English** from the **Language** menu in **Settings → Appearance** or on the welcome screen before opening a vault. The change takes effect immediately. The desktop app and browser each remember your choice locally. Note content and custom names stay unchanged.

### Read and write on the canvas

Open **Quick views** at the lower left and choose a quick view to see matching notes in the sidebar. Press `⌘K` (`Ctrl+K` on Windows/Linux) to search by text, property or folder (**Entities**) or follow a hierarchy or relation from a note (**Relations**). Follow a link, backlink, or **Related notes → Relation query** result to open the next note on the canvas. The standalone app embeds Wuwei Viewer and calls the Go index directly.

Click a paragraph to edit it in place or use **Source** to edit the entire note. The **Properties** tab edits frontmatter. Both editors and the property form share autosave, local draft recovery, and disk conflict handling. Double-click the card header to expand it for longer writing sessions. Reading cards also render KaTeX formulas, syntax-highlighted code blocks, Mermaid diagrams, callouts, interactive task checkboxes, clickable `#tags`, note/heading embeds, and local image or PDF assets.

Press `⌘N` (`Ctrl+N` on Windows/Linux) or double-click blank canvas space to start writing Markdown. In the [Projects and tasks template](../examples/Workspace/README.md), open the example project and choose **Related notes → ＋ New task**. Enter a name and Wuwei fills in the project link and the initial `todo` status.

Choose **Related notes → ＋ Link new note** to create a linked note with a choice of relation and direction. Right-click notes to move, archive or trash them. Settings include schema management and local BGE model selection.

### Tabbed Reading Container

Click **Set as tab reading area** in the header of any note card. For example, leave your outline on the left and use the card on the right for reading. Each group can have one reading area. Unless it's minimized, notes you open from links or search appear as tabs in that card. If the note is already open, Wuwei focuses its existing card or tab.

- Click a tab in the top bar to switch notes, or use the left and right arrow keys with a tab focused. Click **+** to search for another note.
- Click **×** to close a tab. With two or more tabs, use the detach button on a tab to open it as a separate card.
- **Gather other unpinned cards** brings the group's other visible, unpinned note cards into the tab bar. Pinned and minimized cards stay where they are.
- **Unset tab reading area** stops routing new notes to that card. Existing tabs stay together.

### Advanced Workbench Mode

The default interface focuses on reading, writing, search and MCP. In **Settings → Appearance**, enable **Advanced workbench mode** to show [Workflows and the Workflow Designer](#entity-workflows), Herdr terminals, **Machines & terminals** for remote machines and [Skill settings](#settings--skill).

Wuwei remembers this setting on your device. Even with it off, **Workflows** appears for vaults with workflows, and the terminal button stays visible while terminals are running.

### Connect an AI client

Open a vault and go to **Settings → MCP**. Select Claude Code, Codex, Cursor or Claude Desktop and click **One-click setup**. Wuwei backs up any existing client configuration with the suffix `.wuwei.bak` before writing the new entry. If your version only offers copy options, [copy the command or configuration](#mcp). The desktop executable accepts the `mcp` subcommand and shares the `Wuwei/desktop` cache.

### Build the desktop app

To build from source, install the Go version specified in [go.mod](../go.mod), Node.js 24, Rust and [just](https://github.com/casey/just). Run these commands from the repository root. `just setup` installs the MyGo CLI version specified in `go.mod`. Make sure Go's executable installation directory (`GOBIN`, which defaults to `GOPATH/bin`) is on your `PATH`.

```sh
just setup
just desktop
```

For development, run `just setup` once, then use `just dev` to build the desktop frontend and launch the development app.

On Apple silicon the output is `build/darwin-arm64/Wuwei.app`. MyGo generates TypeScript bindings from the [desktop entry point](../cmd/desktop/main.go) and embeds `viewer/dist-desktop`. The app keeps per-vault indexes in `Wuwei/desktop` under the user cache directory. It stores up to ten recent folders and the optional model path in `Wuwei/desktop.json` under the user configuration directory. Canvas layouts and reading paths stay local to each vault. The executable accepts `-root` and `-model` on launch.

## Web viewer

Run these commands from the repository root to open the CS329Z demo vault in the browser. Skip `just setup` if you have already run it for this clone.

```sh
just setup
just web examples/CS329Z
```

Open [the local viewer](http://127.0.0.1:5173/). The start command launches the HTTP API and viewer together. See the [Viewer guide](../viewer/README.md) for controls, port overrides, and separate startup on Windows.

## Getting started

The [Stanford CS329Z · Engineering AI Agents demo](../examples/CS329Z/README.md) includes 15 Markdown notes, 176 figures and [six shared learning views](../examples/CS329Z/.wuwei/views.yaml). On desktop, choose **Try the CS329Z demo** and wait for indexing to finish.

On desktop or in the web viewer, press `⌘K` (`Ctrl+K` on Windows/Linux) and search for `CS329Z 学习首页`. Open the home page and follow [01 · Agent Architecture](../examples/CS329Z/lectures/01.Agent-Architecture.md). On its card, choose **Related notes → Direct links → Backlinks** and open [04 · 工具调用与 MCP](../examples/CS329Z/lectures/04.Tool-Use-and-MCP.md). Lecture 04 lists lecture 01 as a prerequisite in `depends_on`. Press `0` to see all three cards.

In a fresh copy, open **Quick views → 待开始讲次** (not started) to see all 11 lectures at 0%. In the **Properties** tab of lecture 01, set `study_status` to `in_progress`. The lecture now appears under **正在学习** (in progress). Check `needs_review` to include it in **待复习与薄弱点** (needs review) as well. Use the [progress dashboard](../examples/CS329Z/learning/Progress.md) to record where to resume.

### Try the HTTP API (optional)

To try full-text search through the HTTP API without an embedding model, use the Go version in [go.mod](../go.mod) and run these commands from the repository root.

```sh
CGO_ENABLED=0 go build -o bin/wuwei .
./bin/wuwei -root examples/CS329Z
```

On Windows, build with `go build -o bin/wuwei.exe .` and run `.\bin\wuwei.exe -root examples\CS329Z`. Replace `examples/CS329Z` with your own Markdown folder when ready. The server listens on `127.0.0.1:4317` by default.

After opening a vault, check `GET /api/status` for `indexing: false` and an empty or absent `error`. All POST and PUT requests require `X-Wuwei-Request: 1`.

```sh
curl -s http://127.0.0.1:4317/api/status
curl -s http://127.0.0.1:4317/api/query \
  -H 'X-Wuwei-Request: 1' \
  -H 'Content-Type: application/json' \
  -d '{"mode":"keyword","q":"CS329Z 学习首页"}'
```

The first result is the course home page, [README.md](../examples/CS329Z/README.md).

When starting the [web viewer](#web-viewer) and API separately, add `-viewer-origin http://127.0.0.1:5173` to the server command to allow requests from the viewer.

Wuwei identifies notes by vault-relative path and takes the title from the first level-one heading or the filename stem. The index can be rebuilt. It lives in the user's cache directory by default. Use `-data` to choose another location outside the vault. To select a vault at runtime, omit `-root` and pass an absolute local path in the `root` field of `POST /api/library`.

[Worked example](#worked-example) · [schema.yaml reference](#schemayaml-reference) · [Agent workflow](#agent-workflow)

## Shared views

Open the [Workspace example](../examples/Workspace/README.md), select **Quick views → 进行中的任务** (tasks in progress). The list below shows [设计开箱即用的快捷视图](../examples/Workspace/projects/wuwei-onboarding/tasks/design-quick-views.md). Switching views leaves the open cards on your canvas in place.

| Where you open a view | What you see |
| --- | --- |
| Sidebar **Quick views** | The default is **All**. Choose **Last 3 days** or **Last 7 days** to filter by local calendar day. |
| Search (`⌘K` or `Ctrl+K`) | Select a shared view to load its filters and refine the query. |
| MCP `query_vault` and HTTP `POST /api/query` | The saved filters and the scope of your request apply. A [project query](#query-a-shared-view-by-project) can still match older tasks when the sidebar shows only three days. |

If the vault root is a Git repository, Wuwei uses local commit history to date changes to tracked notes. Moves and renames that preserve the content keep the previous update date. Wuwei uses filesystem modification times for uncommitted changes, untracked files and vaults without available Git history.

### Save and share a view

1. Press `⌘K` (`Ctrl+K` on Windows/Linux). In **Entities**, open **Filters**, or choose **Relations**. Set your search conditions. If you include search text, select **Full text** to enable sharing.
2. Enter a **View name** and click **Save as shared view**. Wuwei writes the query directly to [`.wuwei/views.yaml`](../examples/Workspace/.wuwei/views.yaml) in the vault. **Save locally** keeps a query on this client only.
3. To edit a view, select it in search, change the filters and click **Update shared view**. Use a new name to keep both versions.
4. To remove a view, go to **Settings → Vault → Vault schema → Quick views**. Click the trash icon beside its name, then **Delete** to confirm. The notes stay in the vault.

The file is plain YAML. You can track it in Git, share it with the vault or edit it by hand. If it already contains `views:`, append only the list item. To migrate older views, move the entire `views:` section from `schema.yaml` to this file.

For example, a vault using the [task rules below](#schemayaml-reference) can add a pending tasks view.

```yaml
views:
  - name: 待处理任务
    entity: task
    where:
      status: todo
    ancestors: true
```

Once saved, an MCP client can pass `{"view":"待处理任务"}` to `query_vault`. Editing views does not require reindexing. **Quick views** shows view configuration errors. Run `wuwei lint --views --strict` from the vault root to check both notes and views.

## Entity workflows

Click **Workflows** at the lower left of the canvas to open the status sidebar. Click **Workflow Designer** at the top of the sidebar to edit workflows. A count at the top right of the icon shows running workflows. Amber and red dots below it indicate pending approvals and unresolved failures. Hover for counts by status. The sidebar lists progress and schedules. Select a run to inspect it. Try [Workspace](../examples/Workspace/.wuwei/workflows.yaml), select the first rule and click **Simulate → Run test**. The highlighted branches plan a task and an agent prompt. To try the cascade in a copy of the sample, change both project tasks to `done`. The last task archives its project, which emits a review prompt.

Click or drag blocks onto the canvas. Drag an output port to an input port to change the connection, or choose **Previous step** in the inspector. Drag the background to pan. Use **Auto-layout** or **Fit to view** to arrange the graph. Select a node or wire to delete it. Click the workflow name to edit its settings. **YAML** edits the whole file. **Save** validates it against the active vault and checks for concurrent changes.

```yaml
max_depth: 5
workflows:
  - id: finish-project
    name: Archive completed projects
    enabled: true
    mode: auto
    trigger: {type: transition, entity: task, field: status, to: done}
    guard: {type: all_siblings, relation: belongs_to, entity: task, value: done}
    actions:
      - {type: set_property, via: belongs_to, target_entity: project, field: status, value: archived}
```

- Each rule has a unique `id`, optional `name` and `description`, one trigger, an optional guard and actions. Enabled defaults to true. Use `mode: preview` to record plans without applying actions. The default mode is `auto`.
- `transition` watches a scalar property (default `status`). Omit `from` or `to` for a wildcard. Unchanged values never fire. `created` takes only an entity. Moving, renaming, or archiving a note gives it a new path and can trigger `created` workflows. The first index establishes the baseline. Subsequent accepted scans include external edits. Draft lint and rejected files produce no events.
- Guards compare `field` (default `status`) to `value`. Use `property` for the trigger, `all_related` for outgoing links or `all_siblings` for notes sharing a single outgoing parent. Aggregates require a nonempty set. Siblings default to the trigger entity. Set `entity` to filter the related notes.
- Actions target the trigger by default. Use `via` to follow exactly one outgoing relation and optionally require a `target_entity`. `scaffold` creates a note of `entity` with an outgoing `relation` to the target. Set optional `folder`, `title` and initial `properties`. An existing destination causes a failure. `set_property` writes a scalar `field` and `value` with the current content hash. Both use validated writes. Scalar values use strings, and Wuwei converts them using the schema.
- `agent_prompt` records a `prompt` for a person or agent. Titles and prompts expand `{{title}}`, `{{path}}`, `{{entity}}`, `{{status}}` and `{{target}}`. Treat prompts as vault content. The optional `exec` action is disabled unless the operator sets `WUWEI_WORKFLOW_EXEC` to the exact absolute `command` path. Use a trusted executable outside the vault. It receives one JSON change on stdin, takes no arguments and times out after five seconds.
- Optional `ui.positions` maps node IDs to `{x, y}`. Use `trigger`, `guard`, and action IDs (default `action-1`, `action-2`, …). Without `ui.edges`, all actions branch from the guard or trigger in list order. Explicit `{from, to}` connections form a tree with one input per action. A failed action skips its descendants. Independent branches continue. Committed writes are never rolled back by a later failure.
- Cascades share a `causation_id`. The engine processes depths 0 through 4 by default, suppresses repeated rule/path/transitions and limits each cause to 256 actions. Set vault-wide `max_depth` between 1 and 32.
- Recent activity keeps the last 50 complete traces in memory per open vault. Within a trace, each step has an `id` and its `parent_id` links to the step that triggered it. Select a step to find its action on the canvas. HTTP and MCP writes can return `workflow_actions`. Re-read a note before editing again if a workflow also changed it.

## Worked example

Copy the [example schema](../examples/agent-workflow/schema.yaml) to the vault root. Create the files below and give `Roadmap.md`, `Cache.md`, and `Legacy.md` a level-one heading matching their filename stem.

```text
vault/
├── schema.yaml
├── Navigation.md
├── Roadmap.md
├── Cache.md
├── Legacy.md
└── projects/
    └── Index.md
```

**`Navigation.md`**

```markdown
---
entity: moc
---
# Navigation

- [[Roadmap]]
  - Backend
    - [[/projects/Index.md]]
```

**`projects/Index.md`**

```markdown
---
tags: [work/backend]
tree_scope: project:roadmap
parent: "[[Roadmap]]"
supersedes: "[[Legacy]]"
---
# Index

depends_on:: [[Cache]]

The index uses a cache for repeated reads.
```

```mermaid
flowchart LR
    Nav["Navigation.md"] -->|links_to| Road["Roadmap.md"]
    Nav -->|links_to| Idx["projects/Index.md"]
    Idx -->|"parent · moc:Navigation.md"| Road
    Idx -->|"parent · project:roadmap"| Road
    Idx -->|depends_on| Cache["Cache.md"]
    Idx -->|supersedes| Old["Legacy.md"]
```

Both `parent` edges point from the child to its parent. The outline declaration belongs to `Navigation.md` and the property declaration belongs to `projects/Index.md`. Their scopes let a query select either tree. The inline property produces a `depends_on` edge. `Legacy.md` stays in the graph and is excluded from retrieval results by default.

## schema.yaml reference

The built-in rules support plain Markdown, wiki links and search. To filter tasks by status, create `schema.yaml` at the vault root with just these rules.

```yaml
entities:
  - entity: task
    properties:
      status: {type: enum, values: [todo, done], default: todo}
```

Wuwei classifies notes with `kind: task` in frontmatter as tasks and fills in `status: todo` when creating a task. Plugin fields can stay in your notes. Only `lint.enforce: true` checks for unknown keys.

To reuse a query that filters tasks by status, save a [shared view](#shared-views) in `.wuwei/views.yaml` at the vault root.

One `schema.yaml` at the vault root can cover the whole vault. Use `match.path` for directory-specific rules. Once Wuwei has confirmed that there are no local schemas, subsequent syncs reread the root file and skip schema discovery when directory change timestamps are available and unchanged.

Subdirectories can also contain local `schema.yaml` files that add or override `entities`, `properties`, `relations`, `hierarchies`, `keys`, and `guidelines` for notes under that directory (deeper directories take precedence, and `match.path` is relative to the local directory, defaulting to `<dir>/**`). Wuwei's [defaults](../internal/index/default.yaml) cover ignored directories (including `.wuwei/**`), metadata keys, and the folder hierarchy.

| Field | Behavior |
| --- | --- |
| `entities` | Ordered rules with `entity`, optional `description`, and optional `match` conditions. A root rule without `match` matches frontmatter `kind` equal to the entity name. The first complete match wins. Unmatched notes use `note`. |
| `relations` | Each `name` is also the frontmatter or inline property key. The declaring note points to the linked note. |
| `guidelines` | Optional text for conventions such as updating a state edge or including an entity filter in queries. Use `description` on an entity or relation to explain when to use it. |
| `properties` | Declares typed, queryable scalar frontmatter fields and automatically allows their names. |
| `constraints` | Match field values with `when`, then use `require` for nonempty fields or `forbid` for prohibited fields. Root, directory and entity rules can declare constraints. Local constraints apply alongside parent rules in that directory and its descendants. |
| `keys` | Adds allowed property keys to `entity`, `title`, `aliases`, `tags`, `tree_scope`, `created_at`, and `archived_at`. Match keys, required keys, and relation names are allowed automatically. |
| `ignore.paths` | Adds vault-relative globs. Wuwei skips these paths during indexing, watching, and live grep. |
| `hierarchies` | Defaults to `folder_tree` with `source: filesystem_path`. Each `indented_list` rule can specify `only_in_entities`. An empty list disables folder scopes and outline extraction. |
| `supersession_relation` | Optional name of a declared relation whose targets count as superseded for retrieval and stale-link diagnostics. |
| `lint.enforce` | Defaults to false. When enabled, Wuwei validates note creation, edits and moves before writing, and validates filesystem changes before publishing an index revision. |

Use `match.path` for a vault-relative glob, `filename_regex` for a Go regular expression on the filename, `tag_prefix` for a tag prefix (matching both frontmatter `tags` and inline `#tags` in the note body), or `frontmatter: {key: ..., equals: ...}` for a scalar property. Frontmatter keys are case-insensitive and values match exactly. `required_keys` must have nonempty frontmatter values. `required_headings` lists headings that must appear in the note body (and are scaffolded as `## <Heading>`). Entities can also declare entity-scoped `properties` (with types compatible across the vault). `protected_blocks` maps block names to fixed Markdown text.

A relation's `from` and `to` each accept one entity or a list. Omit a side to allow any entity. Set `is_hierarchy: true` to use the edge in hierarchy queries, and `acyclic: true` to report cycles in `relation_cycles`. Lint checks all hierarchy edges together within each `tree_scope`, including outline edges. An explicit `acyclic: true` adds a vault-wide check for that relation across scopes. Relations sharing an `exclusive_group` allow at most one outgoing property link from a given note across the group.

Wuwei reclassifies notes and updates links on the next scan after a schema change. Cache version 6 rebuilds from Markdown in a new SQLite file and leaves older caches in place. Rebuild vectors for semantic retrieval.

### Entity naming and directory layout

Use `match` to identify an entity and `naming` to validate its name. Matching on `kind` keeps a misspelled entry file subject to the rule.

```yaml
entities:
  - entity: task
    match: {path: "sprints/**", frontmatter: {key: kind, equals: task}}
    naming:
      filename: README.md
      parent_dir_regex: '^[0-9]{2}\.[a-z][a-zA-Z0-9]*$'
      unique_parent_prefix_regex: '^[0-9]{2}\.'
    layout:
      directories: "sprints/*/*"
      optional_files: [00.problem.md, 01.cause.md]
      allowed_directories: [evidence]
      allow_extra_files: false
```

- Choose an exact `naming.filename` or a Go `naming.filename_regex` including the extension. The parent expression tests the immediate directory name. Nonempty prefixes matched at the start must be unique among sibling directories.
- A `layout` requires a fixed `naming.filename`. The optional `directories` glob is relative to the schema directory. Every matching directory containing visible Markdown, even in a descendant, needs an entry classified by this rule. Without the glob, only folders with a matched entry are checked.
- `optional_files` lists other permitted note names beside the entry. Additional files are forbidden by default. Set `allow_extra_files: true` to allow other filenames. The first subdirectory must still appear in `allowed_directories`. Wuwei checks visible Markdown paths and skips empty folders and non-note assets.
- Optionally set the entity's `paths_since` to a full Git commit ID available locally. Paths already present at that commit keep their names and reserve their prefixes. Entry, property and link checks still apply. New paths are checked even in old directories. Without this option no Git history is required.

Declare rules in the root or directory schema. An optional `.wuwei/schema.yaml` may contain only `entities`. It matches from the vault root, after directory rules and before root rules. The first matching rule defines the entire entity. Older clients skip this supplementary file.

Inspect rules with `wuwei schema prompt --entity task`. Use `wuwei lint` or `lint_vault` for diagnostics. With `lint.enforce` enabled, create the entry and its stage notes together in `batch_edit` to validate the combined result.

### Typed properties and queries

Use `properties` for scalar YAML frontmatter fields. The following excerpt comes from the [research vault](../examples/research/schema.yaml).

```yaml
properties:
  status: {type: enum, values: [draft, active, completed], default: draft}
  priority: {type: integer, min: 1, max: 5}
  confidence: {type: number, min: 0, max: 1}
```

- Supported types are `string`, `enum` with distinct string `values`, `boolean`, `integer`, `number`, `date` (YYYY-MM-DD) and `datetime` (RFC 3339 with a time zone). Wuwei compares timestamps in UTC. Numeric bounds are inclusive. Use finite numbers and integers with absolute value below 2⁵³. Leave numbers and booleans unquoted in frontmatter.
- Names are case-insensitive. Reserve `entity`, `tags`, `tree_scope` and relation names for their existing purposes. Declare mandatory fields in the entity's `required_keys`. Typed fields belong in frontmatter. Inline fields remain available for relations.
- `wuwei new` and `scaffold_note` write configured defaults for omitted fields and convert string arguments to the declared scalar types. Opening an existing note, indexing or submitting a raw create/edit never inserts defaults. With enforcement off, invalid values still produce lint findings and are omitted from the indexed `properties` returned by note reads.
- `where` matches all conditions against indexed properties in every retrieval mode and in context requests. Scalar equality is shorthand for `eq`. All types support `eq` and `ne`. Numbers and dates also accept `gt`, `gte`, `lt` and `lte`. A missing value fails every comparison, including `ne`. Unknown fields, invalid operands and unsupported operators return HTTP 400 or an MCP error. Filters select primary hits. Related context may include other notes.

Run `wuwei lint --root examples/research` and open the example with `wuwei -root examples/research`. Send this request to `POST /api/query` or `query_vault` to find `experiments/Cache.md`. For the same experiment grouped by subject, use `topics/Caching.md` and `tree_scope: "subjects"`.

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["projects/Wuwei.md"],
    "direction": "descendants",
    "tree_scope": "projects"
  },
  "include_entities": ["experiment"],
  "where": {
    "status": "active",
    "priority": {"gte": 3},
    "confidence": {"gte": 0.8}
  }
}
```

### Schema commands

```sh
wuwei schema prompt --entity agent_session --relations parent,depends_on
wuwei new --entity agent_session --parent '[[/sessions/release/Orchestrator.md]]' sessions/release/Research.md
wuwei lint
wuwei lint --strict --views
wuwei doctor --strict
wuwei lint --since HEAD
wuwei version
```

In Git repositories, `--since` compares vault-wide diagnostics at a commit with the current files, including new notes and broken references from unchanged notes. It compares occurrence counts by path, field, rule source, code, message, and severity, ignoring line shifts. Record the base commit before editing when auto-commit is enabled. `--strict` fails on warnings too. `--views` also validates the current shared views and fails on invalid configuration. Check assets and directories separately from note links. `wuwei version` prints build information and the Git revision when available.

Commands use the current directory as the vault root. Pass `--root DIR` to use another vault. The prompt includes match conditions, descriptions, guidelines, and up to two generated examples that pass lint as sample notes. Use `--set KEY=VALUE` to supply fields when scaffolding. `--parent` applies when the entity has one outgoing hierarchy relation. Use the relation property directly when several can apply.

`wuwei lint` checks properties, required fields, required headings and protected blocks, unresolved wikilinks and local Markdown links, heading `#fragment` anchors, endpoints, exclusive groups, cycles, and stale links to superseded notes. Each issue includes its file and line. `wuwei doctor` lists isolated notes. Use `lint_vault` to preview drafts through MCP. When enforcement is enabled, rejected API writes return structured issues immediately. External changes also pass through indexing checks. Rejected files retain their last accepted versions in the index.

Set `unique: true` to enforce uniqueness for a property. Enum properties can declare `transitions`. For example, `{draft: [active], active: [done], done: []}` requires an active step before completion and makes done a terminal state. Unlisted starting states allow any next value. With enforcement enabled, Wuwei checks external changes against the last accepted state. Initial indexing has no previous state to compare.

### From Markdown to graph edges

```mermaid
flowchart TD
    Files["Vault Markdown files"] --> Ignore{"Path excluded?"}
    Rules["Built-in rules and schema.yaml"] --> Ignore
    Ignore -->|Yes| Skip["Skip file or directory"]
    Ignore -->|No| Parse["Read front matter and parse the Markdown AST"]
    Rules --> Parse
    Parse --> Node["Classify the note and extract search text"]
    Parse --> Links["Extract body, property, and outline links"]
    Links --> Resolve{"Can Wuwei resolve both endpoints?"}
    Resolve -->|Yes| Link["Keep the resolved endpoints"]
    Resolve -->|No| Issue["Keep the raw reference and status"]
    Node --> Store["Commit the SQLite index"]
    Link --> Store
    Issue --> Store
    Store --> Graph["Publish the graph from resolved links"]
```

| Declaration | Extraction and direction |
| --- | --- |
| Body link | An internal Markdown link, reference-style link, Wiki link, or Wiki embed produces `source → target` with relation `links_to`. Links inside code examples are skipped. |
| Front matter property | A value that consists of one complete Wiki link, such as `parent: "[[Roadmap]]"`, produces a property edge from the current note to the linked note. A list can hold multiple link values. |
| Inline property | A relation at the start of a paragraph line or list item applies to consecutive Wiki links separated by spaces, tabs, commas, `，` or `、`. In `depends_on:: [[Cache]]、[[Queue]] see [[Guide]]`, only the first two links are dependencies. In prose, use brackets as in `Ask [owner:: [[Lee]]]`. Each bracketed field is validated separately. An unbracketed mid-line link such as `Wait on depends_on:: [[Cache]]` stays a `links_to` edge. |
| Indented outline | In a note selected by an outline rule, the first internal body link in each list item represents that item. A linked item points to the nearest linked ancestor item with a `parent` edge. Text-only grouping items pass through to the nearest linked ancestor. Each edge carries the rule name in `hierarchy` and `moc:<declaring-path>` in `tree_scope`. The top-level link still produces its regular body link. |

Frontmatter and inline relations inherit the note's top-level `tree_scope` by default. Set `tree_scope` on a relation in `relations` to override it for that relation. Outline edges retain a scope per declaring file. With the default `lint.enforce: false`, the index accepts a property key without a declared relation as a lowercased, non-hierarchical relation. With `lint.enforce: true`, `wuwei lint` reports unknown keys and those errors block publication of the index revision.

For Wiki links, a bare name resolves by filename stem, then title, then frontmatter `aliases`. A partial path such as `[[sub/Note]]` resolves by vault-relative path first, then by unique path suffix. For a specific target, use a vault-root path such as `[[/projects/Index.md]]`. Missing or ambiguous targets remain visible in note details and diagnostics. Graph responses contain resolved edges between distinct notes. Repeated declarations of the same edge share one graph edge, while note details retain declarations by `origin`. For an outline edge, `origin` can be a different file from both endpoints.

## Agent workflow

The [example schema](../examples/agent-workflow/schema.yaml) defines the orchestrator and session entities and enables outline extraction for the orchestrator.

Extend the example vault with these files under `sessions/release/`. Give `Findings.md` the heading `# Findings`.

**`sessions/release/Orchestrator.md`**

```markdown
---
entity: agent_orchestrator
---
# Release orchestration

- [[/sessions/release/Orchestrator.md]]
  - [[/sessions/release/Research.md]]
  - [[/sessions/release/Review.md]]
```

**`sessions/release/Research.md`**

```markdown
---
entity: agent_session
tree_scope: session:release
parent: "[[/sessions/release/Orchestrator.md]]"
reads_from: "[[/projects/Index.md]]"
produces: "[[/sessions/release/Findings.md]]"
hands_off_to: "[[/sessions/release/Review.md]]"
---
# Research
```

**`sessions/release/Review.md`**

```markdown
---
entity: agent_session
tree_scope: session:release
parent: "[[/sessions/release/Orchestrator.md]]"
depends_on: "[[/sessions/release/Research.md]]"
reads_from: "[[/sessions/release/Findings.md]]"
reviews: "[[/projects/Index.md]]"
distills_to: "[[/Cache.md]]"
---
# Review
```

The two child notes declare their parent in `session:release`. The outline declares the same relationships in `moc:sessions/release/Orchestrator.md`, with `hierarchy: agent_swarm`. Its top-level self-link anchors the child list under `Orchestrator.md`. Note details retain that `links_to` declaration. Graph responses omit self-edges, and `hierarchy_cycles` and `relation_cycles` skip this ordinary link. Select one scope when traversing the hierarchy. For example, the following query lists the two agent sessions under the orchestrator.

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["sessions/release/Orchestrator.md"],
    "direction": "descendants",
    "tree_scope": "session:release",
    "include_relations": ["parent"]
  }
}
```

### Relation cycle checks

`diagnose_vault` and `GET /api/diagnose` check each relation marked `acyclic: true` independently, following its declared direction across the vault. Each cyclic component contributes a closed `paths` witness and its `relation`. With enforcement disabled, adding a `hands_off_to` link from Review back to Research produces this finding after indexing. With enforcement enabled, lint rejects the cycle before publication.

```json
{
  "relation_cycles": {
    "total": 1,
    "items": [
      {
        "relation": "hands_off_to",
        "paths": ["sessions/release/Research.md", "sessions/release/Review.md", "sessions/release/Research.md"]
      }
    ]
  }
}
```

## Search and retrieval

`POST /api/query` and MCP `query_vault` accept the same query fields. The HTTP request body limit is 64 KiB. Choose a mode for how to find matches. Use `scope` and note filters to control where to look.

### Query a shared view by project

Connect an MCP client to [Workspace](../examples/Workspace) and ask “Which tasks are in progress for the sample project? Check the original notes.” The client can use the following steps.

1. Call `describe_schema` with `{}`. Under `Saved Views`, find **进行中的任务** and check that it selects `task` notes with `status: in_progress`.
2. Call `query_vault` with the project directory. The `scope.folder` filter includes subdirectories and accepts an optional trailing slash.

   ```json
   {
     "view": "进行中的任务",
     "scope": {"folder": "projects/wuwei-onboarding/"}
   }
   ```

3. Read the matches from `items` and pass each `path` to `read_note`. The sample returns [one task in progress](../examples/Workspace/projects/wuwei-onboarding/tasks/design-quick-views.md). These calls leave the task status unchanged.

If you only know the project name, look it up with `{"mode":"keyword","q":"知识库上手体验","include_entities":["project"]}`. Pass the returned path in `scope.anchors` to follow the project hierarchy, including tasks stored in other directories.

```json
{
  "view": "进行中的任务",
  "scope": {"anchors": ["projects/wuwei-onboarding/README.md"]}
}
```

Wuwei reads the named view from `.wuwei/views.yaml` at query time. Views with `q` use `keyword`. Other views use `graph_only`. Pass the exact `view` name with optional `scope`, `limit` and `enrich`. Omit `mode`, `q` and other filters. Unknown names and conflicting scope fields return errors.

### Search modes

Ordinary queries also accept `mode: "text"` and report `keyword` in the response.

| Mode | Use it for | Data and matching |
| --- | --- | --- |
| `keyword` | A known term, identifier, or phrase | Matches a case-insensitive literal substring in the indexed path, title or content. For queries of at least three Unicode characters, Wuwei uses an in-memory trigram index to narrow the candidates and verifies the full phrase. Shorter queries use a direct substring scan. Title matches rank first. |
| `semantic` | A concept expressed in different words | Embeds the query with the local model. Each note is ranked by the cosine similarity of its best indexed chunk. HTTP returns `409` when the model or vectors are unavailable. |
| `hybrid` (default) | A mix of exact terms and conceptual matches | Combines keyword and semantic ranks by reciprocal rank fusion. Uses keyword results alone when the model or vectors are unavailable. |
| `grep` | Current text, exact case, or a regular expression | Returns the first matching line per UTF-8 Markdown file. Matching is case-sensitive. Set `regex: true` for a Go regular expression. Live searches skip files with invalid UTF-8 or lines over 1 MiB. Without scope, entity, property or tag filters, new files can match before indexing. With `lint.enforce` enabled, grep searches the last accepted snapshot. |
| `graph_only` | A set of notes selected through relationships, directory scope, or filters | Lists eligible indexed notes without text matching, ordered by distance and then path. `q` may be omitted. |

Semantic search works with partial vector coverage and considers indexed chunks that already have vectors for the current model. Set the model with `-model`, `WUWEI_MODEL_DIR`, or the default local model directory. The BAAI/bge-small-zh-v1.5 ONNX export has been verified. Use `POST /api/vectors` to build missing vectors or start with `-auto-vectors` to build them after indexing. See `vectors.indexed/total` in `GET /api/status`.

### How a query is evaluated

```mermaid
flowchart TD
    Query["Query request"] --> View["Load saved filters if view is set"]
    View --> Scope["Resolve graph and directory scope"]
    Scope --> Candidates["Filter by entity, properties, tags and supersession"]
    Candidates --> Mode{"Retrieval mode"}
    Mode -->|keyword| Text["In-memory substring search"]
    Mode -->|semantic| Vec["Chunk similarity"]
    Mode -->|hybrid| Fusion["Fuse text and vector ranks"]
    Mode -->|grep| Disk["Scan files on disk"]
    Mode -->|graph_only| Graph["List candidate notes"]
    Text --> Rank["Score, sort, and apply limit"]
    Vec --> Rank
    Fusion --> Rank
    Disk --> Rank
    Graph --> Rank
    Rank --> Enrich["Optionally add ancestors, related notes, and evidence"]
    Enrich --> Result["Return mode and items"]
```

### Scope and filters

With no scope, the query starts from the whole vault. For graph traversal, `scope.anchors` contains vault-relative note paths such as `Roadmap.md`. With multiple anchors, `combine: "union"` selects notes reached from any anchor and is the default. `combine: "intersect"` requires a note to be reached from all anchors. Either mode uses the shortest resulting distance.

| `scope.direction` | Traversal |
| --- | --- |
| `self` (default for ordinary queries) | Select the anchor notes at depth 0. |
| `ancestors` | Follow outgoing hierarchy edges from child to parent. |
| `descendants` | Follow incoming hierarchy edges from parent to child. This is the default for a shared view with anchors and no direction or relation. |
| `siblings` | Find children of the same immediate parent. Siblings have depth 2. |
| `outgoing` | Follow outgoing graph edges from the anchor, one hop by default. |
| `incoming` | Follow incoming graph edges pointing to the anchor, one hop by default. |
| `neighbors` | Follow incoming or outgoing graph edges, one hop by default. |

The six traversal directions omit the anchors by default. Set `include_self: true` to include them. `max_depth` caps the distance. With `0` or an omitted cap, ancestor and descendant traversal can explore the full reachable tree, while `outgoing`, `incoming`, and `neighbors` use a one-hop default. A `max_depth` of 1 excludes siblings.

- **Tree and edge selection.** `tree_scope` selects edges from one logical tree, such as `moc:Navigation.md`. `include_relations` and `exclude_relations` use canonical relation names. `include_hierarchies` and `exclude_hierarchies` use hierarchy rule names, such as `moc_outline`. `is_hierarchy` selects hierarchical edges with `true` and ordinary edges with `false`. Each inclusion list matches any of its names. Different filters are combined, and exclusions take precedence. Ancestor, descendant, and sibling traversal always requires hierarchy edges.
- **Directory selection.** With an enabled `filesystem_path` rule, use `folder`, for example `"scope":{"folder":"projects"}`. It can also narrow a graph scope. To traverse a named directory hierarchy, set `tree_scope` to its rule name, pass directory paths in `anchors`, and select `descendants`. Notes directly in an anchored directory have depth 1. Use `.` for the vault root.
- **Note filters.** `include_entities` matches any listed entity, `exclude_entities` removes listed entities, and `tags` requires every supplied tag. Targets of the configured supersession relation are excluded by default. Set `include_superseded: true` to include them. Scope, entity, and tag filters select from indexed paths, including when used with `grep`.

The graph APIs accept the edge filters as repeated query parameters for lists, such as `GET /api/graph?center=Roadmap.md&include_relations=parent`. A centered graph applies the filters during traversal and edge selection. A whole-vault graph keeps all nodes and filters the returned edges. MCP `inspect_graph` takes the edge filters at the top level.

### Query examples

Search the outline descendants of `Roadmap.md` for `cache`, keeping only notes tagged `work/backend`. With the example vault, this returns `projects/Index.md` at depth 1. The `related` field includes `Cache.md` and the `depends_on` declaration as evidence.

```json
{
  "q": "cache",
  "mode": "keyword",
  "scope": {
    "anchors": ["Roadmap.md"],
    "direction": "descendants",
    "tree_scope": "moc:Navigation.md"
  },
  "tags": ["work/backend"],
  "enrich": {"ancestors": true, "related": 1, "relations": ["depends_on"]}
}
```

List the children of `Roadmap.md` using the front matter relationships in `project:roadmap`.

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["Roadmap.md"],
    "direction": "descendants",
    "tree_scope": "project:roadmap",
    "include_relations": ["parent"],
    "max_depth": 1
  }
}
```

List the files directly under `projects` using the filesystem hierarchy.

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["projects"],
    "direction": "descendants",
    "tree_scope": "folder_tree",
    "max_depth": 1
  }
}
```

List notes that `projects/Index.md` depends on (directional relation traversal, up to two hops):

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["projects/Index.md"],
    "direction": "outgoing",
    "include_relations": ["depends_on"],
    "max_depth": 2
  }
}
```

Use `"direction": "incoming"` to find notes that depend on a given target instead.

Find the current line declaring a dependency on `Cache` with `{"mode":"grep","q":"depends_on:: [[Cache]]"}`.

### Ranking and related context

The response is `{mode, items}` plus optional `entity_counts` (for scoped queries) and `property_counts` (for scoped or entity-filtered queries), which count eligible notes in scope before `where` filters are applied. An item includes path, title, score, and depth, plus a snippet or line number where applicable. `limit` defaults to 25 and accepts 1–100. Ties are resolved by path. Text retrieval takes a `q` of 1–1,000 Unicode characters.

- `keyword` uses the reciprocal of the keyword rank, starting at 1. `hybrid` adds `1 / (60 + rank)` for each ranking in which a note appears. `semantic` starts from the best chunk's cosine similarity. `grep` and `graph_only` start at 1.
- For a scoped query, the depth factor is `1 + 1/(1+depth)`. Positive scores are multiplied by it, negative scores are divided by it, and zero remains zero. Scores compare results within a request.
- `enrich.ancestors: true` adds up to six levels of logical ancestors, following the query's tree scope and edge filters. `enrich.related` walks one or two hops from each returned note and adds up to 50 related notes per item. It reuses the edge filters, can be narrowed by `enrich.relations`, and can cross the original tree scope and candidate set. It skips superseded notes by default. `via` identifies the previous hop, and `evidence` records the declaring file, relation, scope, and source excerpt. An evidence direction of `out` points from `via` to the related note, and `in` points back to `via`.

Use `POST /api/context` or MCP `pack_context` to turn a query into a Markdown context bundle. Pass a `query` and an optional `max_chars`, which defaults to 6,000 and accepts 1–50,000 Unicode characters. The bundle includes results, ancestors, and related evidence, with repeated excerpts deduplicated. Related traversal defaults to one hop and honors an explicit two-hop setting. The response includes `context`, `characters`, and `truncated`.

## HTTP API

URL-encode query parameters such as paths. A request that encounters a SQLite lock conflict can return `503` with `Retry-After: 1`.

| Method and path | Purpose |
| --- | --- |
| `POST /api/library` | Open a vault and begin indexing. Pass an absolute `root` path. Returns `202`. |
| `GET /api/status` | Read the active vault, index status, revision, errors, and vector coverage. `watchError` reports file watcher errors. |
| `GET /api/events` | Subscribe to index updates and `agent` events over SSE. |
| `GET /api/agent/capabilities?kind=mcp`, `GET /api/agent/capabilities?kind=skill` | List local server or skill names by agent. |
| `GET /api/agent/providers`, `GET /api/agent/proxy`, `GET /api/agent/config` | Inspect local agents, proxy details and settings. Use `POST /api/agent/config` to save settings. |
| `POST /api/agent/start`, `prompt`, `cancel`, `close` | Start a session, send a prompt, cancel a turn or close the session. All paths use the `/api/agent/` prefix. A prompt returns `202`. Match streamed events by `card_id` and `turn_id`. |
| `POST /api/agent/policy`, `POST /api/agent/permission` | Set a session’s permission policy or answer an ACP permission request. |
| `GET /api/agent/herdr`, `POST /api/agent/herdr/focus`, `POST /api/agent/herdr/keys` | List live terminals, focus or peek at a terminal, or send keys. Pass a terminal address as `terminal` to the start endpoint to attach. |
| `POST /api/agent/herdr/watch` | Send `card_id`, `generation`, a unique `watch_id`, and `action`. Use `open`, sequential `read` calls, then `close`. Initialize the terminal using `cols` and `rows`. Decode each `data` field from Base64 and write the bytes in order. Continue on empty frames until `ended`. SSE carries session events. The default is read-only. If the size frame includes `can_control: true`, call `open` with a new ID, `control: true`, `cols`, and `rows` for interactive access to the same terminal. During an interactive attach, send `input` (Base64 `data`, up to 32 KiB decoded per call) and `resize` (`cols`, `rows`) in order. Closing the connection leaves the terminal running. |
| `POST /api/reindex` | Reconcile the vault with the filesystem. Returns `202`. |
| `GET /api/graph` | Read all graph nodes and matching directed edges. With `center`, returns a bounded subgraph. `hops` accepts 0–6, and `limit` accepts 1–5,000 nodes including the center. |
| `GET /api/neighbors?path=...` | Page through one-hop neighbors. `direction` accepts `in`, `out`, or `both`. `total` counts distinct neighbor notes. |
| `GET /api/ancestors?path=...` | Read logical ancestors up to six levels away, farthest first. Use `scope` to select a tree. Omitting it traverses across trees. |
| `GET /api/parent-cycle` | Find a cycle in the selected tree. `cycle` repeats the starting path at the end, or is empty. Omit `path` to check the entire tree. Omit `scope` to check unscoped edges. |
| `GET /api/note?path=...` | Read the indexed body, `content_hash`, headings and line numbers, and link declarations. |
| `GET /api/workflows` | Read rules, raw `yaml`, `content_hash`, configuration `error` and `recent` activity. |
| `PUT /api/workflows` | Save JSON containing `yaml` or a `workflows` list with optional `max_depth`. Supply `expected_hash` for conflict detection. |
| `POST /api/workflows/simulate` | Plan a single event with e.g. `{"entity":"task","from":"todo","to":"done"}`. Supply `path` to use actual relations, `properties` for mock values or `yaml` to try an unsaved configuration. Returns `matched` and `actions` without executing commands, writing notes or simulating downstream commits. |
| `POST /api/note` | Edit an existing note guarded by `expected_hash`. |
| `POST /api/note/create` | Create a note at an unused vault-relative path. Returns `201`. |
| `POST /api/note/archive` | Move a note to an unused vault-relative path guarded by `expected_hash`. |
| `POST /api/canvas/view-paths` | Return all matching vault-relative paths for the sidebar to sort and page. The request contains the active vault `root` and a `note` object. |
| `POST /api/canvas/*` | Other canvas operations check the active vault `root`. Edit and create notes (`edit`, `create`, `new`), inspect vault and note rules (`workspace`, `schema`, `explain`), check drafts (`lint`) or read and upload attachments (`asset`, `upload`). |
| `POST /api/query` | Run a [shared view](#query-a-shared-view-by-project) by name or search by text, vectors, graph or live file matching. |
| `POST /api/context` | Pack search results and evidence into Markdown. |
| `GET /api/diagnose?limit=100` | Report link issues, hierarchy and acyclic relation cycles, isolated notes, and stale links at a given `graph_revision`. |
| `POST /api/vectors` | Build missing vectors asynchronously. An interrupted build can be resumed. |

For `POST /api/canvas/view-paths`, use the `root` returned by `GET /api/status`. A sample request is `{"root":"/path/to/Workspace","note":{"name":"进行中的任务","recent_days":3}}`. The allowed values for `recent_days` are `3`, `7` and `0`. Omit it or pass `0` for all dates. For a view that depends on the active note, pass its vault-relative path in `note.active_note`.

### Index events

`GET /api/events` sends a `status` snapshot on connection and reconnection. An `index` event follows a successful SQLite commit and in-memory graph update. An `index_error` event reports a failed retry. Switching vaults closes the old stream.

An event includes the vault `root`, per-open scan `revision`, persistent `graph_revision`, `indexing` status, and up to 1,024 committed `paths`. Changes to nodes, edges, or directory scopes set `topology_changed`. Refresh the full view when `paths_incomplete` is true, which can indicate that the list exceeded the cap or that another process updated the cache.

### Note writes

Read `content_hash` from the note API and pass it as `expected_hash` when editing or archiving. An edit requires `path` and either complete UTF-8 Markdown in `content`, or `old_text` and `new_text`. The old text must occur exactly once. An empty replacement deletes that passage. A successful edit returns `path`, `content_hash`, and `updated`. A hash mismatch returns `409` with the current hash. A full-replacement conflict also returns `current_content` and `difference` beginning at `start_line`.

Wuwei checks the live hash before staging an edit and again before replacing the file. Wuwei processes sharing a cache serialize replacements and archive operations. An independent filesystem writer can still race the final check.

Creation takes `path` and `content`. Archiving takes the source `path`, `destination`, and `expected_hash`, and returns `path`, `source_path`, and `content_hash`. Both operations check the destination path and ignore rules, create missing parent directories, and return `409` if the destination exists. When the filesystem rejects hard links, creation can fall back to exclusive creation, during which other readers may see a partial write. Archiving requires hard links and creates the destination before removing the source, so an interruption can leave both paths. Use SSE to observe the index update after a write.

## MCP

In **Settings → MCP** on desktop, select Claude Code, Codex, Cursor or Claude Desktop. **One-click setup** writes the current vault's `wuwei` entry to the client's user configuration. If the file already exists, Wuwei first saves a backup alongside it, for example `config.toml.wuwei.bak`. The panel shows the paths to the configuration and any backup.

You can also copy the setup instructions for the open vault.

- **Claude Code or Codex** — Click **Copy setup command** and run it in a terminal.
- **Cursor or Claude Desktop** — Click **Copy config** and merge the JSON into the client configuration. Refresh **Settings → MCP** in Cursor or quit and reopen Claude Desktop.
- **Generic JSON** — Use this option for other clients that support `mcpServers`, or for Claude Desktop if it isn't listed. Claude Desktop reads `claude_desktop_config.json`.

Under **Advanced**, you can change the executable path and, when dynamic HTTP MCP is available, copy the vault-wide configuration and reverse SSH tunnel commands for remote machines.

The desktop app includes the MCP server. For command-line setup, run the command for your client with absolute paths to the executable and vault. On macOS, the executable is inside the app at `Wuwei.app/Contents/MacOS/Wuwei`.

```sh
claude mcp add wuwei -- "/path/to/wuwei" mcp -root "/path/to/notes"
codex mcp add wuwei -- "/path/to/wuwei" mcp -root "/path/to/notes"
```

To configure stdio MCP manually, substitute the absolute paths to your executable and vault in the examples below. `wuwei mcp` also accepts `-data`, `-model`, and `-auto-vectors`.

For **Codex**, add this table to `~/.codex/config.toml`.

```toml
[mcp_servers.wuwei]
command = "/path/to/wuwei"
args = ["mcp", "-root", "/path/to/notes"]
```

For **Claude Code**, use `~/.claude.json` or your project’s `.mcp.json`. For **Cursor**, use `~/.cursor/mcp.json` or your project’s `.cursor/mcp.json`. Other clients that support `mcpServers` can use the same JSON. If the file already contains `mcpServers`, merge just the `wuwei` entry.

```json
{
  "mcpServers": {
    "wuwei": {
      "command": "/path/to/wuwei",
      "args": ["mcp", "-root", "/path/to/notes"]
    }
  }
}
```

Click **Copy test prompt** in **Settings → MCP** and send it in a new client session. You can also ask the assistant to read the vault rules with `describe_schema`, then call `query_vault` with `{"mode":"graph_only","limit":5}` to list note titles and paths.

| Tool | Purpose |
| --- | --- |
| `describe_schema` | Call with `{}` before the first query or write to see the vault rules, frontmatter examples, folders and shared views. Use `entity` or `relations` to inspect specific rules. |
| `query_vault` | Query with the same fields as `POST /api/query`. See [how to query a shared view by project](#query-a-shared-view-by-project). |
| `read_note` | Read an indexed note and its `content_hash` by path. |
| `inspect_graph` | Read a bounded subgraph using `center`, optional `hops`, `limit`, and edge filters. |
| `lint_vault` | Check live Markdown or preview a draft in memory using the same rules as `wuwei lint`. |
| `scaffold_note` | Validate and create a schema-based note with its entity metadata and protected blocks. |
| `create_related_note` | Check the source hash and create a note linked in either direction. |
| `create_note` | Create a note using the same fields as `POST /api/note/create`. |
| `edit_note` | Edit a note using the same fields as `POST /api/note`. |
| `batch_edit` | Combine `create` and `edit` in `operations`. Each path may appear once. Edits require `expected_hash`. Strict vaults validate the combined draft before publishing files. |
| `move_note` | Rename or move a note guarded by `expected_hash`, updating wikilinks, relation properties, and relative Markdown links across the vault. |
| `archive_note` | Move a note using the same fields as `POST /api/note/archive` without rewriting incoming links. |
| `pack_context` | Pack context using the same fields as `POST /api/context`. |
| `diagnose_vault` | Report missing, ambiguous, invalid, or out-of-vault links and unresolved heading anchors, along with hierarchy and acyclic relation cycles, isolated notes, and links to superseded notes. Each group includes a `total` and up to `limit` items. `limit` defaults to 100 and accepts 1–1,000. |

Call `scaffold_note` with `path` and optional `entity`, `title`, `parent`, and string-valued `properties`. It uses the same scaffold as `wuwei new` and returns `path`, `content_hash`, and `updated` after creating the note. Lint failures for the new note return structured `issues` before it is written.

Use the `content_hash` from `read_note` as `expected_hash` for `create_related_note`. For example, `{"source":"Plan.md","expected_hash":"<content_hash>","path":"Summary.md","relation":"links_to","reverse":true,"body":"Summary text"}` appends a link to the source at the end of the new note. Set `reverse` to `false` to append the link to the source instead. You can also use a declared relation and supply optional `entity` and string-valued `properties`. If the source changed, read and review it again before retrying.

Call `lint_vault` with `{}` for the whole vault or with `path` for diagnostics attributed to an existing file. Add `content` to check a new or replacement Markdown draft before calling `create_note` or `edit_note`. Draft checks return vault-wide findings because the draft can affect links declared in other notes. Each issue includes `path`, `line`, `code`, `message`, and `warning`. Lint reads files directly and works even after an indexing failure. MCP initialization includes a compact schema summary. Call `describe_schema` before the first query or write to get the full contract. With `lint.enforce: true`, `create_note`, `edit_note` and `archive_note` validate changes before writing and return structured `issues` on rejection. Equivalent HTTP writes return 422.

Strict mode simulates each archive in memory and validates the resulting vault. A move that breaks or redirects a previously resolved note reference, including a Markdown link or embed, is rejected. Wuwei leaves references untouched. Where possible, switch to a unique filename link that resolves before and after the move.

If an external edit fails lint, MCP `read_note` can return the last indexed note with an `index_warning`. Check live files with `lint_vault`. Repair through `edit_note` with the usual disk hash and whole-vault validation. For a full replacement conflict, review `current_content` and `content_hash` and merge the changes before retrying. If initial indexing failed with no accepted snapshot, fix the files on disk first.

For a multi-note preview, pass `drafts` to `lint_vault` as a map from vault-relative paths to complete Markdown strings. Set `incremental: true` to see findings in modified notes and new cross-file regressions. Diagnostics can include `field`, `actual`, `expected`, `rule_source`, and `suggestions`. Subscribe to `wuwei://diagnostics` or `wuwei://diagnostics/Plan.md` and read the resource again after each notification.

In strict mode, unrelated rejected disk changes can remain while Wuwei validates checked writes against the last accepted snapshot. Wuwei publishes those writes only if the schema is unchanged and the combined snapshot passes validation. `read_note` continues to report an `index_warning`. If a batch fails, Wuwei attempts rollback. It preserves files saved or replaced by another editor and reports the backup path when available.

Desktop sessions using dynamic HTTP MCP continue reading and subscribing to the active vault after a switch. Reconnect and call `describe_schema` before writing, even after switching back. The configuration copied from Settings grants vault-wide access. Keep it out of workspace clients.

#### Settings → MCP

Select all supported agents to change Wuwei workspace access. The default allows card metadata and note bodies. Metadata only removes `read_note` on the server and keeps `inspect_workspace` and the workspace resource. Off withholds workspace credentials and prompt context. Independent workflows do not receive workspace credentials.

Select external servers for Codex, Claude Code or Antigravity with **Use only selected**. An empty selection excludes all user-configured servers. For Codex, optionally enter a comma-separated allowlist of tool names per server. Existing tool restrictions still apply. The list shows local server names without launching servers. Remote sessions resolve names on the execution host. Claude Code and Antigravity use temporary files for selected server definitions. Select only trusted servers.

#### Settings → Skill

For Codex and Claude Code, choose **Use only selected**, **Disable selected** or **Disable all**. Discovery looks for direct child directories containing `SKILL.md` in the Codex home skills folder, user and repository `.agents/skills` and Claude user and project skills folders. Launchers repeat discovery on the execution host in the working directory. Built-ins, plugin skills and other directories are outside this scan. Disable all also turns off Claude Code slash commands.

#### Apply and remove overrides

On the MCP or Skill page, edit or select a source configuration and choose **Apply to…**. Each row represents global settings or a group in this vault. Each column represents defaults or a single agent. **Select groups** leaves the global row unchecked. Explicit settings on this page replace the corresponding options at each selected target. Workspace access only applies to defaults. Tool allowlists only apply to Codex. Unsaved edits can be applied without saving the source unless you select **Also save changes to the source**.

Each copy is independent. Expand **Configured targets**, choose a target and confirm **Delete configuration** to remove just that page’s override. New sessions inherit parent settings or defaults. Server definitions, skill files and other overrides remain intact.

Global settings apply first, followed by agent, group, then agent within group. Workflow nodes can override the agent's global settings separately on this device, keyed by vault path, workflow ID, node ID and agent. These settings stay out of YAML. Open a new terminal to apply changes. Custom Codex filters require Python 3.11 or later. These settings control Wuwei launchers and workspace access. Filesystem access, other clients, plugins and project-specific tools are outside their scope.

#### Read-only context for group terminals

Run `codex`, `claude` or `agy` in a new Herdr workspace shell to connect to `wuwei_workspace`. The launchers require Python 3.8 or later on the execution host (`python.exe` on Windows, `python3` on macOS and Linux). Normal CLI sign-in and trust prompts still apply.

- Codex uses per-process configuration with `WUWEI_MCP_URL` and `WUWEI_MCP_TOKEN`. The launcher disables recognized user entries for the full vault, including `wuwei` and `theforest`. Avoid separate tools with vault access and keep the server name `wuwei_workspace` free.
- Claude Code uses strict per-session MCP configuration. Antigravity CLI uses an embedded server, a temporary home and a stdio bridge. It reuses existing Antigravity application directories. Other global settings in the regular home directory may be unavailable.
- Only the new shell's PATH is changed. Absolute paths, aliases or resetting PATH can bypass the launchers. No workspace token is written to arguments or MCP files.
- For remote Linux and macOS machines with a standard SSH target, Wuwei opens a per-terminal reverse forward using the system OpenSSH client. The host must already be trusted and support noninteractive login and forwarding. Custom transports (via) and machines without a target still need a route to the same loopback port.

- Call `inspect_workspace` before each turn. It returns the original group's ID and name, active note, cards, hashes, group terminals and version. Changing the foreground group leaves the binding intact.
- Subscribe to `wuwei://workspace` and fetch the resource again after an update. Compare `version` and each card's `content_hash`. Use `read_note` with the exact path to fetch changed bodies. Clients without subscriptions must refresh explicitly. Reads use saved, indexed content and fail if indexing fails.
- Pinned and minimized cards remain open. Closing a card removes access on the next sync. A note open in two groups is shared. This endpoint exposes no backlink traversal, global queries or writes.
- A PowerShell script can fetch the snapshot with `Invoke-RestMethod -Uri $env:WUWEI_CONTEXT_URL -Headers @{Authorization="Bearer $env:WUWEI_MCP_TOKEN"}`. The UI renews the snapshot every 30 seconds. Reads pause after two minutes without a sync.
- Deleting a group, unbinding, ending the terminal, switching vaults or exiting Wuwei invalidates the binding. Start a fresh shell in the destination group. Existing and externally attached processes keep their original environment. The scope covers Wuwei-issued context only. It cannot erase prior messages, change OS file permissions or constrain independently configured tools or vault-wide scheduled workflows.

## Index operation and development

- Wuwei watches the vault using fsnotify on Linux and macOS, and recursive `ReadDirectoryChangesW` on Windows. Watch events are batched. Ordinary edits are reconciled by path and content hash. Directory structure changes and event overflows trigger a full reconciliation. On Linux and macOS, `SIGTERM` initiates a graceful shutdown.
- Notes, links, chunks, and vectors share a versioned SQLite cache. Wuwei uses WAL, one writer connection, and up to four reader connections, with a target page cache of about 4 MiB per connection. On startup Wuwei loads path order, graph edges, tags and typed properties from SQLite into memory. It publishes updates only after a successful commit. A new cache format rebuilds from Markdown. To retain vector data, use SQLite's online backup API while Wuwei is running or copy the cache after a clean shutdown and WAL checkpoint.
- The database baseline is in [001_base.sql](../internal/dbsql/sql/migrations/001_base.sql). SQLite queries and Go row mappings live in [internal/dbsql](../internal/dbsql). [graph.go](../internal/index/graph.go) builds the in-memory keyword index and [query.go](../internal/index/query.go) verifies and ranks matches. Use `CGO_ENABLED=0` with the target `GOOS` and `GOARCH` for cross-compilation.
- Each open vault has 4,096 cache slots for eligible keyword and graph queries. Reuse requires matching filters, limits and index revision. Wuwei caches up to 64 query embeddings and ranks current chunks on each vector search. [Live grep](../internal/index/grep.go) checks file size, modification time and metadata change time before reusing text. It rereads files when the change time is unavailable.
- Run `go test ./...` for backend tests. If the local embedding model is installed, set `WUWEI_TEST_BGE_DIR` and run `go test -count=1 ./internal/semantic` to exercise real inference.
- Run `go test ./internal/index -run '^$' -bench '^BenchmarkQuery$' -benchmem -benchtime=600ms -count=3` to benchmark [retrieval](../internal/index/benchmark_test.go) over 10,000 generated notes. Timings cover `Store.Query` after indexing. The two `Repeated` cases include cache hits. `Unique` rotates identifiers and `Scoped` varies both the phrase and the folder. The benchmark excludes network overhead and model inference.
- Run `go test ./internal/index -run '^$' -bench '^BenchmarkEditAndQuery$' -benchtime=11x -benchmem` to measure a single body edit in a vault of 50,000 notes. The benchmark reports mean times in microseconds for incremental sync, the first keyword query and the first live grep after each edit.
