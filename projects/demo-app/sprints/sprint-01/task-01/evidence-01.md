---
kind: evidence
id: EV-DEMO-01-01
title: 增量索引哈希对比验证记录
task: DEMO-01
producer: codex
command: "leaf sync --no-pull"
result: passed
artifacts:
  - projects/demo-app/sprints/sprint-01/task-01/spec.md
created_at: 2026-12-10T06:00:00Z
tags: [evidence, demo]
---

# 增量索引哈希对比验证记录

## 执行摘要

对示例仓库连续执行两次 `leaf sync --no-pull`：首次导入全部 Markdown 与关系边，第二次在文件未变更时全部命中 SHA-256 缓存并跳过写入。

## 关键输出

```text
sync complete: added=0 updated=0 deleted=0 unchanged=8
```
