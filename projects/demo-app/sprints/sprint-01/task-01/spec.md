---
kind: task
id: DEMO-01
title: Set up incremental indexing and task handoffs
status: pending_approval
project: demo-app
kanban: KANBAN-DEMO
sprint: SPRINT-01
assignee: codex
tags: [indexing, mcp, demo]
related: [graph-index-notes]
---

# Set up incremental indexing and task handoffs

## Goal and scope

Index the repository’s Markdown files in a local SQLite database using Ent. Use SHA-256 hashes to identify changed files, update their index entries, and build the relationships between them.

## Acceptance criteria

- [x] When files have not changed, `leaf sync --no-pull` skips rewriting their entries and reports the `unchanged` count.
- [x] The output of `leaf graph DEMO-01` includes the sprint, related knowledge note, evidence, and handoff.
- [ ] A reviewer approves the [review request](approval.md).

## Related material

- [The local graph index](../../../../../knowledge/graph-index-notes.md)
- [Evidence EV-DEMO-01-01](evidence-01.md)
- [Handoff HO-DEMO-01-01](handoff-01.md)
- [Review request APR-DEMO-01](approval.md)
