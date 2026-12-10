---
artifacts:
    - cli/internal/store/store.go:217
    - cli/internal/workflow/workflow.go:532
    - cli/internal/store/chunks_test.go:112
    - cli/internal/embedding/hugot_test.go:13
    - /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/workflow_test.go
    - /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/embedding_test.go
command: |-
    cd /Users/yk/work/leaf/cli
    go test ./internal/embedding ./internal/vaultlock ./internal/mcpserver ./internal/store ./internal/workflow
    go test -overlay /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/overlay.json ./internal/workflow ./internal/embedding -run '^TestReview' -count=1 -v
    go test -overlay /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/mask-overlay.json ./internal/embedding -run '^TestPureGoPipelineOffline$' -count=1 -v
created_at: "2026-12-10T13:47:49.285305Z"
id: EV-LEAF-REVIEW-20261210
kind: evidence
producer: codex
result: findings
tags:
    - evidence
task: DEMO-01
title: 当前代码审查建议核验与失败回滚复现
---

# 当前代码审查建议核验与失败回滚复现

## 执行摘要

对当前提交 864896d 的用户审查意见逐项核实；此次为核查，未修改 Go 业务代码、依赖、配置或示例任务状态。

- refreshLocked 无重试上限属实；已有 ctx 检查，持续编辑且请求未取消时可能长期占锁。接受有界刷新并返回可重试错误，不宜静默视为成功。
- HugotEmbedder.Embed 先等待互斥锁再检查取消属实；隔离复现确认已取消请求仍等前一个推理。Available 也使用同一锁，修复应覆盖完整调用链及 Close/空闲卸载。
- vaultlock 上下文令牌只适用于串行嵌套；未发现当前生产调用链共享此上下文并发写入，可补文档约束。
- 未改文件仍执行 SplitHeadingChunks 属实；已有同模型 chunk 不能证明完整，TestPartialEmbeddingRetry 已覆盖 18 个章节只成功 16 个后补齐余下 2 个。优化需要绑定内容/配置/模型的完整完成状态。
- SyncVault 总会调用 SuggestLinks；真正的 O(N²×d) 计算以启用且模型/向量可用为前提。支持让隐式刷新跳过、显式 CLI/MCP 同步开启。
- 每次只读工具全盘扫描属实；固定 TTL 会改变外部编辑后下一次读取立即可见的现有语义。应先测量，TTL 仅作为明确的可选一致性折衷。
- workflow 的路径访问缺少 os.Root 约束。隔离测试先索引 note.md，再替换为指向外部文件的符号链接，ReadNoteContent 返回外部内容。文件发现默认跳过 symlink，因此不是任意输入路径直接逃逸；应修复索引后变化及父目录逃逸。
- Hugot 深层字段存在耦合，但不是未被测试：TestPureGoPipelineOffline 覆盖单输入 ONNX；临时移除 AttentionMask=true 后 mean-pooling 断言失败，证明现有测试会发现该行为回归。
- spec.md 中 forest sync 与 .gitignore 中缺少 leaf 构建产物属实，属于低优先级清理。

另外确认一项原清单遗漏的高优先级一致性问题：store.syncVault 先提交 Markdown/FTS 事务，再调用 chunks.embed；workflow.applyAndSync 遇到推理错误仍还原文件。复现步骤：为新任务先成功建索引；让 StubEmbedder 返回普通推理错误；调用 RecordEvidence；结果 evidence-01.md 已回滚删除，但 EV-REVIEW-FAILED 仍能从 SQLite 查询到。现有 TestSyncFailureRestoresMarkdownAndIndex 只覆盖提交前索引失败，未覆盖提交后推理失败。

本地索引观察：15 个 Markdown 文档，其中普通 note 6 个，note_chunks 为 0。未执行大规模基准，因此未将理论性能风险声称为当前实测瓶颈。

依据：AGENTS.md、RULE-EVIDENCE。关联 DEMO-01 的索引/工作流实现核查；记录不表示示例任务审批通过。


- 记录时间：2026-12-10T13:47:49.285305Z
- 执行者：codex
- 结果：findings

## 执行命令

    cd /Users/yk/work/leaf/cli
    go test ./internal/embedding ./internal/vaultlock ./internal/mcpserver ./internal/store ./internal/workflow
    go test -overlay /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/overlay.json ./internal/workflow ./internal/embedding -run '^TestReview' -count=1 -v
    go test -overlay /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/mask-overlay.json ./internal/embedding -run '^TestPureGoPipelineOffline$' -count=1 -v

## 关键输出

    Baseline (exit 0):
    ok theforest/cli/internal/embedding 1.090s
    ok theforest/cli/internal/vaultlock 0.844s
    ok theforest/cli/internal/mcpserver 2.823s
    ok theforest/cli/internal/store 2.585s
    ok theforest/cli/internal/workflow 1.703s

    Review overlay assertions (exit 1, defects reproduced; these are not passing checks):
    FAIL TestReviewInferenceFailureKeepsDiskAndIndexConsistent:
      disk evidence removed but committed SQLite note remains: evidence-01.md
    FAIL TestReviewReadRejectsPostIndexSymlinkEscape:
      read escaped vault and returned "# Outside\n"
    FAIL TestReviewCanceledEmbedDoesNotWaitForBusySession:
      already-canceled request waited for the running inference to release the mutex

    AttentionMask mutation check (exit 1, existing regression test detected removed setting):
    FAIL TestPureGoPipelineOffline/mean-pooling:
      second request: [[0.6 0.8]], <nil>; want [0 0]

    Vault query before recording this evidence:
    [{"chunks":0,"notes":15,"regular_notes":6}]

## 关联产物

- cli/internal/store/store.go:217
- cli/internal/workflow/workflow.go:532
- cli/internal/store/chunks_test.go:112
- cli/internal/embedding/hugot_test.go:13
- /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/workflow_test.go
- /var/folders/9m/xcs2nkvj3f5g1074vh6nt9gm0000gn/T/leaf-review-8sey5sur/embedding_test.go
