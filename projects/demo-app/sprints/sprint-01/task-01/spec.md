---
kind: task
id: DEMO-01
title: 建立增量索引与任务交接
status: pending_approval
project: demo-app
kanban: KANBAN-DEMO
sprint: SPRINT-01
assignee: codex
tags: [indexing, mcp, demo]
related: [graph-index-notes]
---

# 建立增量索引与任务交接

## 目标与范围

在本地嵌入式 SQLite + Ent 索引中记录仓库内全部 Markdown 文档，按 SHA-256 增量刷新变更文件并建立图关系边。

## 验收标准

- [x] `leaf sync --no-pull` 在无文件变更时跳过重写，输出 `unchanged` 统计
- [x] 可以通过 `leaf graph DEMO-01` 查到所属 Sprint、关联知识笔记、证据与交接记录
- [ ] 人工审阅 [审批单](approval.md) 后确认通过

## 关联上下文

- [本地嵌入式图谱索引笔记](../../../../../knowledge/graph-index-notes.md)
- [验证证据 EV-DEMO-01-01](evidence-01.md)
- [交接记录 HO-DEMO-01-01](handoff-01.md)
- [人工审批单 APR-DEMO-01](approval.md)
