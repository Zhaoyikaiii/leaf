---
artifacts:
    - cli/internal/mcpserver/freshness_test.go
    - cli/internal/embedding/embedding_test.go
    - cli/internal/store/chunks_test.go
    - cli/internal/workflow/workflow_test.go
    - cli/internal/workflow/file_edit_test.go
    - cli/internal/kanban/kanban_test.go
command: |-
    cd cli
    go test -count=1 ./...
    go test -race -count=1 ./internal/embedding ./internal/vaultlock ./internal/mcpserver ./internal/store ./internal/workflow ./internal/kanban
    go vet ./...
    go test ./internal/mcpserver -run '^$' -bench '^BenchmarkScanMarkdownMetadata$' -benchtime=500ms -count=3
    git diff --check
created_at: "2026-12-10T13:59:34.961643Z"
id: EV-LEAF-REVIEW-FIXES-20261210
kind: evidence
producer: codex
result: passed
tags:
    - evidence
task: DEMO-01
title: 代码审查修复与验证
---

# 代码审查修复与验证

## 执行摘要

本次修复区分索引提交前与提交后的错误。提交后向量失败时，新增证据、审批和看板移动会保留；恢复后同步可补齐缺失向量。工作流的 Markdown 访问、暂存、替换和回滚及索引正文读取使用 os.Root。MCP 自动刷新最多执行四次同步，之后若文件仍在变化则释放锁并返回可重试错误。推理排队支持 context 取消，模型可用性检查不会等待正在进行的推理。章节缓存按文件、字段映射、模型、分块版本及预期与实际章节集合校验，普通读取不计算全库链接建议，显式同步保留建议。补充 vaultlock 串行重入说明并更新旧命名。固定示例测试输入后，真实收件箱中追加证据不会改变测试的预期数量。

可复查的行为包含提交前回滚与提交后保留、看板基线和补齐、持续编辑后恢复、排队超时、旧索引升级与混合模型、根目录内读写约束，以及外部编辑在下一次 MCP 读取可见。

- 记录时间：2026-12-10T13:59:34.961643Z
- 执行者：codex
- 结果：passed

## 执行命令

    cd cli
    go test -count=1 ./...
    go test -race -count=1 ./internal/embedding ./internal/vaultlock ./internal/mcpserver ./internal/store ./internal/workflow ./internal/kanban
    go vet ./...
    go test ./internal/mcpserver -run '^$' -bench '^BenchmarkScanMarkdownMetadata$' -benchtime=500ms -count=3
    git diff --check

## 关键输出

    全量 Go 测试退出码 0，包含 cmd/leaf 端到端测试。六个改动相关包的竞态检测退出码 0，go vet 和 git diff --check 均退出 0。
    Apple M4 / darwin-arm64 元数据扫描基准，每种规模 3 轮。100 个 Markdown：231444、228158、231468 ns/op；3000 个 Markdown：7204808、6606210、6576848 ns/op。测量对象为本机合成目录中的扫描，不包含索引、推理或 MCP 往返。

## 关联产物

- cli/internal/mcpserver/freshness_test.go
- cli/internal/embedding/embedding_test.go
- cli/internal/store/chunks_test.go
- cli/internal/workflow/workflow_test.go
- cli/internal/workflow/file_edit_test.go
- cli/internal/kanban/kanban_test.go
