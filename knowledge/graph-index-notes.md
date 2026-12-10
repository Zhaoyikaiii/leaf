---
kind: note
id: graph-index-notes
title: The local graph index
tags: [learning, sqlite, ent, knowledge-graph]
---

# The local graph index

## Why keep a local index of Markdown files?

Git syncs plain Markdown files across machines, so changes can be reviewed and merged as text. Each machine builds its own single-file SQLite index using Go and Ent. The pure Go driver builds without cgo, and the index lets you follow relationships across multiple notes.

## Common relationships

- `links_to` records wikilinks and Markdown links between notes.
- `belongs_to` links a task to its sprint, a sprint to its project, and evidence or a handoff to its task.
- `evidenced_by` links a task or approval request to supporting evidence.
- `depends_on` links a task to its prerequisites.
- `handed_off_by` links a task to its agent handoff records.
- `reviewed_by` links a task to its human review request.
