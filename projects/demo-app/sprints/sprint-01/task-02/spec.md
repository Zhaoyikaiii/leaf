---
kind: task
id: DEMO-02
title: Add automated tests for external vaults
status: todo
project: demo-app
kanban: KANBAN-DEMO
sprint: SPRINT-01
assignee: ""
depends_on: [DEMO-01]
tags: [testing, demo]
---

# Add automated tests for external vaults

## Goal and scope

After [DEMO-01](../task-01/spec.md) is complete, add automated tests for custom folder layouts and conflict recovery across machines.

## Acceptance criteria

- [ ] After notes move to different folder levels, `leaf sync --no-pull` rebuilds all expected relationships.
- [ ] The MCP tool `task_context` returns the requested task’s context when given its ID.
