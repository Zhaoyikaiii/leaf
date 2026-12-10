---
kind: evidence
id: EV-DEMO-01-01
title: Verifying incremental indexing with file hashes
task: DEMO-01
producer: codex
command: "leaf sync --no-pull"
result: passed
artifacts:
  - projects/demo-app/sprints/sprint-01/task-01/spec.md
created_at: 2026-12-10T06:00:00Z
tags: [evidence, demo]
---

# Verifying incremental indexing with file hashes

## Verification summary

Ran `leaf sync --no-pull` twice in the sample repository. The first run indexed all Markdown files and their relationships. No files changed between runs, so every SHA-256 hash matched on the second run and Leaf skipped rewriting the entries.

## Relevant output

```text
sync complete: added=0 updated=0 deleted=0 unchanged=8
```
