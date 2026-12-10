---
kind: task
id: DEMO-02
title: 接入外部知识库自动化测试
status: todo
project: demo-app
kanban: KANBAN-DEMO
sprint: SPRINT-01
assignee: ""
depends_on: [DEMO-01]
tags: [testing, demo]
---

# 接入外部知识库自动化测试

## 目标与范围

在 [DEMO-01](../task-01/spec.md) 完成后，补充对自定义目录结构与多端冲突恢复的自动化测试。

## 验收标准

- [ ] 任意调整笔记所在目录层级后，`forest sync --no-pull` 仍能正确重建所有关系边
- [ ] 通过 MCP `task_context` 可按任务 ID 精确返回受控上下文
