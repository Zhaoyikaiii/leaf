---
kind: decision
status: active
belongs_to: "[[/projects/leaf-onboarding/README.md]]"
---
# 决策：新库默认使用单文件扁平 Schema

## 背景

多层目录继承的局部 `schema.yaml` 适合大型存量库治理，但新用户难以理解，且删除或移动中间目录容易破坏子目录规则。

## 结论

对外推荐的工作区套件统一采用根目录单份 `schema.yaml`，所有实体通过显式 `kind` 字段声明，既保留强类型硬约束，又与目录搬家完全解耦。

需要推翻此结论时，在卡片「关联笔记」中点「写新版替代」即可自动挂接 `supersedes`。
