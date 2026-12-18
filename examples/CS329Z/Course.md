---
course: CS329Z
belongs_to: "[[README]]"
updated_at: 2026-10-29
---

# CS329Z 课程整理与学习约定

## 课程概览

- **课程名称**：Stanford CS329Z · Engineering AI Agents（Fall 2026）
- **官方入口**：[cs329z.stanford.edu](https://cs329z.stanford.edu/)
- **阅读入口**：从 [[README|CS329Z 学习首页]] 按讲次顺序进入正文，或直接打开 [[learning/Progress|学习进度看板]] 续读当前讲次。

## 笔记组织原则

- **讲解层次**：每讲遵循「问题与背景 → 定义及前提 → 机制与过程 → 完整例子 → 结果和局限 → 自检」结构，保证单讲即可独立读懂。
- **图表解读**：保留关键课件图示，并在正文中解释坐标、指标、实验条件与结论边界，不只贴图不讲图。
- **事实与例子分离**：课件原始事实标注页码，原论文补充与原创教学例子分开标明。
- **进度与内容解耦**：每讲正文整理完成不代表个人已经掌握；学习状态（`study_status`）、完成度（`progress`）与掌握度（`mastery`）统一通过属性与 [[learning/Progress|学习进度看板]] 维护。

## 知识库目录与实体映射

| 目录 / 文件 | 实体类型 | 职责 |
| --- | --- | --- |
| `README.md` | `moc` | 课程总入口、依赖路线大纲与讲次表 |
| `Course.md` | `guide` | 课程约定与学习方法说明 |
| `lectures/00..10*.md` | `lecture` | 第 00–10 讲主阅读笔记，记录学习状态与前置依赖 |
| `learning/Progress.md` | `progress` | 当前总进度、续读书签与下一步学习计划 |
| `learning/*.md`（除 `Progress.md`） | `review` | 阶段自测复盘记录与薄弱点追踪（学习发生后按需新建） |
| `references/source-manifest.md` | `reference` | 公开课件来源与整理范围记录 |
| `attachments/` | — | 课件关键配图（已优化体积供离线快速浏览） |
