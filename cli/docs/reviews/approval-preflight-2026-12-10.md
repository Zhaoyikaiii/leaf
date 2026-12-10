---
artifacts:
    - cli/internal/mcpserver/freshness_test.go
    - cli/internal/workflow/workflow_test.go
command: |-
    cd cli
    go test ./...
    go vet ./...
    go test -race -count=1 ./internal/workflow ./internal/mcpserver ./internal/store
    cd ..
    git diff --exit-code 864896d -- kanban.md
    git diff --check
created_at: "2026-12-10T14:07:30.225297Z"
id: EV-APPROVAL-PREFLIGHT-20261210
kind: evidence
producer: codex
result: passed
tags:
    - evidence
task: LEAF-APPROVAL-PREFLIGHT
title: 自动审批前置同步与示例看板验证
---

# 自动审批前置同步与示例看板验证

## 执行摘要

CLI 和 MCP 在自动审批前使用最新文本、关系、标签和证据校验策略。无有效证据或请求取消时阻止写入，证据失败或命中禁止标签时转人工。审批落盘后的推理错误仍报告已提交，后续刷新可以补齐向量。工程验证记录位于默认索引忽略的 cli 目录，示例看板与提交 864896d 的版本一致。

- 记录时间：2026-12-10T14:07:30.225297Z
- 执行者：codex
- 结果：passed

## 执行命令

    cd cli
    go test ./...
    go vet ./...
    go test -race -count=1 ./internal/workflow ./internal/mcpserver ./internal/store
    cd ..
    git diff --exit-code 864896d -- kanban.md
    git diff --check

## 关键输出

    Go 测试、竞态检测、go vet 和差异检查均退出 0。同步后 DEMO-01 状态为 pending_approval，仅关联 EV-DEMO-01-01。

## 关联产物

- cli/internal/mcpserver/freshness_test.go
- cli/internal/workflow/workflow_test.go
