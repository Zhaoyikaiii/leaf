---
course: CS329Z
updated_at: 2026-10-29
---

# CS329Z 学习首页

本示例库整理自 **Stanford CS329Z · Engineering AI Agents（Fall 2026）** 公开课程课件（[官方课程页](https://cs329z.stanford.edu/)），演示如何用 **Wuwei** 从零开始管理体系化课程笔记、依赖图谱与个人学习进度。

所有讲次初始进度均为 `0%`（`not_started`）。你可以在左下角 **快捷视图** 中切换「待开始讲次」「正在学习」「已完成讲次」「待复习与薄弱点」「高掌握度内容」，或在无限画布中沿前置依赖展开多张卡片并按 `⌥T`（Windows/Linux 为 `Alt+T`）平铺对照阅读。

## 课程导航大纲

- [[Course|课程大纲与笔记约定]]
- [[learning/Progress|学习进度看板与续读入口]]
- [[lectures/00.History-of-Agents|00 · History of Agents（背景参考）]]
  - [[lectures/01.Agent-Architecture|01 · Agent Architecture]]
    - [[lectures/02.LLMs-for-Builders|02 · LLMs for Builders]]
      - [[lectures/03.Retrieval-Augmented-Generation|03 · Retrieval-Augmented Generation]]
        - [[lectures/07.Agent-Memory-Architectures|07 · Agent Memory Architectures]]
      - [[lectures/04.Tool-Use-and-MCP|04 · Tool Use and MCP]]
        - [[lectures/05.Frameworks-and-Orchestration|05 · Frameworks and Orchestration]]
          - [[lectures/06.Agent-Design-Patterns|06 · Agent Design Patterns]]
            - [[lectures/08.Multi-Agent-Systems|08 · Multi-Agent Systems]]
            - [[lectures/09.Optimization|09 · Optimization]]
              - [[lectures/10.Terminal-Bench-and-Harbor|10 · Terminal-Bench and Harbor]]
- [[references/source-manifest|课件来源与整理记录]]

## 讲次清单

| 讲次 | 主阅读笔记 | 核心问题 | 初始状态 | 掌握度 |
| --- | --- | --- | --- | --- |
| 00 | [[lectures/00.History-of-Agents\|History of Agents]] | Agent 思想如何从早期分布式系统演化到 LLM？ | 待开始 · 0% | 0 / 5 |
| 01 | [[lectures/01.Agent-Architecture\|Agent Architecture]] | 从模型回答到持续完成任务，需要哪些机制？ | 待开始 · 0% | 0 / 5 |
| 02 | [[lectures/02.LLMs-for-Builders\|LLMs for Builders]] | 模型内部与推理方式怎样影响 Agent？ | 待开始 · 0% | 0 / 5 |
| 03 | [[lectures/03.Retrieval-Augmented-Generation\|检索增强生成 RAG]] | 怎样把外部证据变成可靠回答？ | 待开始 · 0% | 0 / 5 |
| 04 | [[lectures/04.Tool-Use-and-MCP\|工具使用与 MCP]] | 模型怎样选择和使用外部接口？ | 待开始 · 0% | 0 / 5 |
| 05 | [[lectures/05.Frameworks-and-Orchestration\|框架与任务编排]] | 如何组织执行状态、流程与框架？ | 待开始 · 0% | 0 / 5 |
| 06 | [[lectures/06.Agent-Design-Patterns\|Agent 设计模式]] | 不同任务需要怎样的控制结构？ | 待开始 · 0% | 0 / 5 |
| 07 | [[lectures/07.Agent-Memory-Architectures\|Agent 记忆架构]] | 经验怎样保存、检索和更新？ | 待开始 · 0% | 0 / 5 |
| 08 | [[lectures/08.Multi-Agent-Systems\|多 Agent 系统]] | 分工和通信在什么条件下有益？ | 待开始 · 0% | 0 / 5 |
| 09 | [[lectures/09.Optimization\|Agent 系统优化]] | 如何根据评价信号改进系统？ | 待开始 · 0% | 0 / 5 |
| 10 | [[lectures/10.Terminal-Bench-and-Harbor\|Terminal-Bench 与 Harbor]] | 怎样构建可重复的终端任务评测？ | 待开始 · 0% | 0 / 5 |

## 学习进度 Schema 使用方式

每篇讲次与复盘笔记的 YAML 属性均由根目录 [schema.yaml](schema.yaml) 约束，打开任意卡片后切换到「属性」标签即可直接更新：

- `study_status`：`not_started` → `in_progress` → `reviewing` → `completed`
- `progress`：`0–100` 完成百分比
- `mastery`：`0–5` 掌握星级（配合「高掌握度内容」视图做数值筛选）
- `needs_review` / `next_review`：标记薄弱点与计划复盘日期
