---
kind: rule
id: RULE-EVIDENCE
title: Vault rules for evidence, handoffs, and human review
scope: global
tags: [rule, governance]
---

# Vault rules for evidence, handoffs, and human review

## Requirements

1. Before a `task` goes to review, link it to at least one verifiable `evidence` node containing a command, a summary of the output, or a path to the resulting artifact.
2. When an agent pauses or transfers work to another agent, create a `handoff` node listing completed work, blockers, and the files to read first.
3. Store every node in a local Markdown file identified by `rel_path`. The graph relationships and board state can be rebuilt from these files.
