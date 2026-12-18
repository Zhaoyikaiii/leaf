---
kind: decision
status: active
belongs_to: "[[/projects/wuwei-onboarding/README.md]]"
---
# 决策：新库默认使用单文件扁平 Schema

## 背景

多层目录继承的局部 `schema.yaml` 适合大型存量库治理，但新用户难以理解，且删除或移动中间目录容易破坏子目录规则。

## 结论

工作区用一份 `schema.yaml` 定义项目、任务与决策。文件移动后，`kind` 仍然标明笔记类型。快捷视图独立保存在 `.wuwei/views.yaml`。

需要推翻此结论时，在卡片「关联笔记」中点「写新版替代」即可自动挂接 `supersedes`。
