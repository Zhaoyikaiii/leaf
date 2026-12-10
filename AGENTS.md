# Agent guide for Leaf

This repository is a personal knowledge base and project workspace. Git syncs its Markdown source files across machines. Each machine uses Ent and a local SQLite database (`.forest/index.db`) to index each Markdown file as a graph node with a repository-relative path in `rel_path`.

## Graph structure

- Ent's `NodeKind` values are `note`, `rule`, `project`, `kanban`, `sprint`, `task`, `evidence`, `handoff`, and `approval`.
- Ent's `RelationKind` values are `links_to`, `belongs_to`, `governed_by`, `evidenced_by`, `depends_on`, `handed_off_by`, and `reviewed_by`.
- Tasks belong to sprints, sprints to boards, and boards to projects. A task can link to evidence, handoffs, and approvals. The `governed_by` relationship connects a node to an applicable rule.

## Working with the vault

1. **Read the context you need through the Leaf CLI or MCP.** When taking over a task, sprint, or board, start with `task_context` or `leaf task context <id>`. The result includes its project, board, sprint, applicable rules, latest handoff, evidence, approval status, and related items one hop away. For knowledge searches, browse metadata and headings with `search_notes` or `query_graph` first. Then use `get_note` with the `section` argument to read the relevant section.
2. **Check the vault configuration.** Use [.forest/config.toml](.forest/config.toml) as the reference for node types and field mappings. Call `vault_config` before creating files to find the configured directories and field names.
3. **Support findings with evidence and applicable rules.** Claim completion or successful verification only when you have supporting evidence. After running a command, test, or query, or making a change, write a verifiable evidence note with `record_evidence` or `leaf task evidence`. To request human review, use `request_approval` or `leaf task request-approval`. These commands require at least one valid evidence link and automatically link applicable rules.
4. **Leave a handoff and keep the board in sync.** Before pausing or handing work to another agent, call `create_handoff` or `leaf task handoff`. Include completed work, evidence references, blockers, and the files to read next. After editing task files, run `leaf sync --no-pull` or call `vault_sync` to refresh the index and board. After moving cards in Obsidian, run `leaf kanban apply` or call `kanban_apply` to write their new statuses back to the task files.
5. **Keep local index files out of Git.** Exclude `.forest/index.db` and other local index files from commits.
