---
kind: rule
id: RULE-EVIDENCE
title: 全局证据、交接与人工审批规则
scope: global
tags: [rule, governance]
---

# 全局证据、交接与人工审批规则

## 规则约束

1. 任何 `task` 在进入审批前，必须至少关联一条可复核的 `evidence` 节点（含命令、输出摘要或产出路径）。
2. Agent 暂停或切换给下一位 Agent 时，必须生成 `handoff` 节点，写明已完成项、阻塞项与下一步需优先阅读的文件。
3. 所有节点均由本地 Markdown 文件承载，通过 `rel_path` 定位；图关系与看板状态可随时从纯文本重建。
