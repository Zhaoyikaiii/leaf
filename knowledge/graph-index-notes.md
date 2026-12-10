---
kind: note
id: graph-index-notes
title: 本地嵌入式图谱索引笔记
tags: [learning, sqlite, ent, knowledge-graph]
---

# 本地嵌入式图谱索引笔记

## 为什么采用文本源加本地嵌入式索引

多台物理隔离电脑通过 Git 同步纯文本 Markdown，每台机器在本地用 Go + Ent + 纯 Go SQLite 建立单文件索引与图关系边，兼顾版本合并安全性、零 CGO 秒级编译与多跳关联检索能力。

## 常用关系边

- `links_to`：文档之间的 Wikilink 与 Markdown 链接
- `belongs_to`：任务归属 Sprint、Sprint 归属项目、证据与交接归属任务
- `evidenced_by`：任务或审批单关联的可复核证据
- `depends_on`：任务前后依赖关系
- `handed_off_by`：任务关联的 Agent 交接记录
- `reviewed_by`：任务关联的人工审批单
