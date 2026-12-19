# Wuwei 使用参考

[首页](../README.zh-CN.md) · [English](reference.md) · [桌面版](#桌面版) · [快速开始](#快速开始) · [共享视图](#共享视图) · [检索方式](#检索方式) · [HTTP API](#http-api) · [MCP](#mcp)

**搜索本地 Markdown 笔记，沿着链接继续读。** Wuwei 为笔记建立可重建的 SQLite 索引。你可以在画布上读写笔记，在侧栏查看项目任务，也可以让 AI 通过 MCP 查询同一个共享视图。

![Wuwei 深色画布上并排展开的 CS329Z 课程大纲和图文讲义](images/wuwei-canvas-dark.jpg)

[下载桌面版](https://github.com/Zhaoyikaiii/wuwei/releases)，或在 [Wuwei Viewer](../viewer/README.md) 中[沿前置依赖阅读 CS329Z 课程笔记](#快速开始)。

## 桌面版

完整解压[对应系统的桌面版压缩包](../README.zh-CN.md#快速开始)，打开 Wuwei。尚未打开知识库时，欢迎页提供以下入口。

- 「打开 Markdown 或 Obsidian 文件夹…」直接打开已有文件夹，无需导入或配置 Schema。
- 「新建知识库」提供[个人知识库](../examples/Personal/README.md)、[项目与任务工作区](../examples/Workspace/README.md)、[科研与实验](../examples/research)和 [CS329Z 课程学习](../examples/CS329Z/README.md) 4 套模板。选好模板，输入「知识库名称」，点击「选择位置并创建…」，再选择上级文件夹。
- 「体验 CS329Z 示例库」在用户配置目录的 `Wuwei/CS329Z` 下创建课程笔记的独立副本。再次打开时会保留你的修改。想另建一份，可在「新建知识库」中选择「CS329Z 课程学习」。
- 「最近打开」列出之前打开过的知识库。从列表移除条目会保留本地文件。

切换知识库时，在「设置 → 知识库」也能找到这些入口。按 `⌘O`（Windows/Linux 为 `Ctrl+O`）可直接打开该页。

在「设置 → 外观」或首次打开笔记库前的欢迎页，可以选择「跟随系统语言」（默认）、「简体中文」或「English」。切换后立即生效。桌面版和网页版分别在本机记住选择，笔记内容和自定义名称保持原样。

### 在画布上读写

点左下角「快捷视图」，选择视图后在下方浏览匹配结果。按 `⌘K`（Windows/Linux 为 `Ctrl+K`）打开「实体检索」或「关联检索」，按正文、属性、目录或笔记之间的关系查找。点正文链接、反向链接或「关联笔记 → 关联查询」的结果，就能在画布上展开下一篇笔记。桌面版内嵌 Wuwei Viewer，直接调用 Go 读写和索引。

单击段落可直接编辑，点「源码」可编辑全文，点「属性」可修改 Frontmatter。三种操作共用自动保存、草稿恢复和磁盘冲突处理。双击卡片标题栏可以居中展开，再次双击还原。阅读卡片支持 KaTeX 数学公式、代码高亮、Mermaid 图表、Callout 提示框、任务复选框、可点击的 `#标签`、笔记/章节嵌入以及本地图片与 PDF 附件。

按 `⌘N`（Windows/Linux 为 `Ctrl+N`）或双击画布空白处就能写 Markdown。选择[项目与任务工作区](../examples/Workspace/README.md)时，打开示例项目，在「关联笔记」里点「＋ 新建任务」，输入名称即可。Wuwei 会填入所属项目和初始状态 `todo`。

在「关联笔记」中点「＋ 关联新笔记」，可选择关系和方向，创建并编辑新笔记。右键笔记可以移动、归档或移入回收站。设置中可以管理 Schema、选择 BGE 目录。详见[画布写作指南](../viewer/README.md#在画布中写作)。

### 标签阅读区

在任意笔记卡片的标题栏点击「设为标签阅读区」。例如，把大纲留在左侧，用右侧的卡片阅读相关笔记。每个工作组同时只能设置一个阅读区。只要阅读区未最小化，从链接或搜索结果新打开的笔记就会出现在这张卡片的顶部标签栏中。若笔记已经打开，Wuwei 会定位到原卡片或标签页。

- 点击标签页切换笔记，焦点在标签上时也可按左右方向键切换。点击「＋」可搜索并打开新标签页。
- 点击「×」关闭标签页。有多个标签页时，点击标签上的分离按钮可将该笔记拆为独立卡片。
- 「收拢其他卡片」将当前工作组中其他未固定、未最小化的笔记收为标签页。已固定或最小化的卡片保持原样。
- 点击「取消标签阅读区」后，新打开的笔记不再自动进入这张卡片，已有标签页仍保留在一起。

### 高级工作台模式

默认界面专注阅读、写作、搜索与 MCP。在「设置 → 外观」开启「高级工作台模式」，即可使用[工作流和工作流设计器](#实体工作流)、Herdr 终端，在「机器与终端」中管理远端机器，并在[「设置 → Skill」](#设置--skill)中管理智能体技能。

Wuwei 会在本机记住这个设置。即使关闭高级工作台模式，已有工作流的库仍会显示「工作流」入口，有终端在运行时也会保留「终端」入口。

### 接入 AI 客户端

打开知识库后，进入「设置 → MCP」，选择 Claude Code、Codex、Cursor 或 Claude Desktop，点击「一键写入配置」。若客户端已有配置文件，Wuwei 会先自动备份，备份文件名以 `.wuwei.bak` 结尾。如果当前版本只提供复制选项，可[复制命令或配置](#mcp)。桌面版可执行文件本身支持 `mcp` 子命令，并共享 `Wuwei/desktop` 缓存。

### 构建桌面版

从源码构建时，安装 [go.mod](../go.mod) 指定的 Go 版本、Node.js 24、Rust 和 [just](https://github.com/casey/just)，再从仓库根目录运行以下命令。`just setup` 会安装与 `go.mod` 版本一致的 MyGo 命令行工具。请确保 Go 的可执行文件安装目录（`GOBIN`，默认为 `GOPATH` 下的 `bin`）在 `PATH` 中。

```sh
just setup
just desktop
```

开发时只需运行一次 `just setup`，之后用 `just dev` 构建桌面前端并启动开发版。

Apple 芯片 Mac 的产物位于 `build/darwin-arm64/Wuwei.app`。MyGo 会从 [Go 入口](../cmd/desktop/main.go) 生成前端绑定并嵌入 `viewer/dist-desktop`。桌面版在用户缓存目录的 `Wuwei/desktop` 单独保存每个库的索引，在用户配置目录的 `Wuwei/desktop.json` 记录最近打开的 10 个文件夹和指定的模型目录。画布位置和阅读路径按库保存在本机。首次启动可向应用的可执行文件传入 `-root` 和 `-model`，也可以之后再选择文件夹。

## 网页版

从仓库根目录运行以下命令，在浏览器中体验 CS329Z 示例库。如果已在这个仓库运行过 `just setup`，可跳过第一步。

```sh
just setup
just web examples/CS329Z
```

打开 [本地 Viewer](http://127.0.0.1:5173/)。启动命令会同时运行 HTTP API 和 Viewer。画布操作、端口设置和 Windows 启动方式见 [Viewer 指南](../viewer/README.md)。

## 快速开始

[Stanford CS329Z · Engineering AI Agents 示例库](../examples/CS329Z/README.md) 包含 15 篇 Markdown 笔记、176 张配图和 [6 个共享学习视图](../examples/CS329Z/.wuwei/views.yaml)。在桌面版点击「体验 CS329Z 示例库」，等待索引完成。

在桌面版或网页版按 `⌘K`（Windows/Linux 为 `Ctrl+K`）搜索 `CS329Z 学习首页`，打开首页并点击 [01 · Agent Architecture](../examples/CS329Z/lectures/01.Agent-Architecture.md)。在第 01 讲的卡片中选择「关联笔记 → 直连 → 反向链接」，打开 [04 · 工具调用与 MCP](../examples/CS329Z/lectures/04.Tool-Use-and-MCP.md)。第 04 讲在 `depends_on` 中列出了前置课程第 01 讲。按 `0` 可同时查看三张卡片。

在新建的示例库中打开「快捷视图 → 待开始讲次」，可以看到全部 11 讲，初始进度均为 0%。在第 01 讲的「属性」里将 `study_status` 改为 `in_progress`，再切换到「正在学习」查看该讲。勾选 `needs_review` 后，它也会出现在「待复习与薄弱点」中。可在[学习进度看板](../examples/CS329Z/learning/Progress.md)记录下次续读的位置。

### 试用 HTTP API（可选）

要通过 HTTP API 试用全文检索，请使用 [go.mod](../go.mod) 指定的 Go 版本，在仓库根目录运行以下命令，无需安装向量模型。

```sh
CGO_ENABLED=0 go build -o bin/wuwei .
./bin/wuwei -root examples/CS329Z
```

Windows 上用 `go build -o bin/wuwei.exe .` 构建，再运行 `.\bin\wuwei.exe -root examples\CS329Z`。要检索自己的笔记，把 `examples/CS329Z` 换成本机 Markdown 文件夹路径。服务默认监听 `127.0.0.1:4317`。

打开库后，通过 `GET /api/status` 确认 `indexing: false`，且 `error` 为空或未返回。所有 POST 和 PUT 请求均需携带 `X-Wuwei-Request: 1`。

```sh
curl -s http://127.0.0.1:4317/api/status
curl -s http://127.0.0.1:4317/api/query \
  -H 'X-Wuwei-Request: 1' \
  -H 'Content-Type: application/json' \
  -d '{"mode":"keyword","q":"CS329Z 学习首页"}'
```

第一条结果是课程首页 [README.md](../examples/CS329Z/README.md)。

单独启动[网页版](#网页版)和 HTTP API 时，给服务命令加上 `-viewer-origin http://127.0.0.1:5173`，允许来自 Viewer 的浏览器请求。

Wuwei 用库内相对路径标识笔记，标题取第一个一级标题，缺省时使用去掉扩展名的文件名。每个库的 SQLite 索引都可以重建，默认位于用户缓存目录。用 `-data` 可指定库外的索引目录。要在运行时选库，可省略 `-root`，随后通过 `POST /api/library` 的 `root` 字段传入本机绝对路径。

[完整示例](#完整示例) · [schema.yaml 配置参考](#schemayaml-配置参考) · [Agent 工作流](#agent-工作流)

## 共享视图

打开[项目与任务工作区](../examples/Workspace/README.md)，点击左下角「快捷视图」，选择「进行中的任务」。下方列表会显示[设计开箱即用的快捷视图](../examples/Workspace/projects/wuwei-onboarding/tasks/design-quick-views.md)。切换视图时，画布上已经打开的卡片保持原样。

| 入口 | 显示范围 |
| --- | --- |
| 侧栏「快捷视图」 | 默认「全部」。可切换到「近 3 天」或「近 7 天」，按本地自然日计算。 |
| 搜索（`⌘K` 或 `Ctrl+K`） | 选中共享视图后可继续调整查询条件。 |
| MCP `query_vault` 和 HTTP `POST /api/query` | 使用库内保存的条件和本次请求的范围。即使侧栏选了「近 3 天」，[按项目查询](#按项目查询共享视图)仍会匹配更早的任务。 |

如果库根目录是 Git 仓库，Wuwei 根据本地提交记录判断已提交笔记的更新时间。仅移动或改名且内容相同的笔记保留原来的更新时间。对于未提交的改动和未跟踪的文件，Wuwei 使用文件修改时间。无法读取 Git 历史时也使用文件修改时间。

### 保存和共享

1. 按 `⌘K`（Windows/Linux 为 `Ctrl+K`）打开搜索。在「实体检索」中展开「条件」，或切换到「关联检索」，设置筛选条件。若输入了搜索词，请选择「全文」才能共享。
2. 输入「视图名称」，点击「保存为共享视图」。Wuwei 会直接将查询写入库根目录的 [`.wuwei/views.yaml`](../examples/Workspace/.wuwei/views.yaml)。「保存到本机」则仅在当前客户端保留查询。
3. 要修改视图，在搜索中选中已有视图，调整条件后点击「更新共享视图」。若要保留原视图，换个名称再保存。
4. 要删除视图，打开「设置 → 知识库 → 知识库结构（Schema）→ 快捷视图」，点击视图名旁的垃圾桶图标，再点击「确认删除」。匹配的笔记仍保留在库中。

`.wuwei/views.yaml` 是普通 YAML 文件，可以纳入 Git 版本控制、随库共享或手动编辑。若文件中已有 `views:`，只需追加列表项。旧版配置可将 `schema.yaml` 中的整个 `views:` 段移到这个文件。

例如，使用下方[任务规则](#schemayaml-配置参考)的库可以添加一个待办视图。

```yaml
views:
  - name: 待处理任务
    entity: task
    where:
      status: todo
    ancestors: true
```

保存后，MCP 客户端可向 `query_vault` 传入 `{"view":"待处理任务"}`。修改视图无需重建索引。「快捷视图」会提示视图配置错误，也可在库根目录运行 `wuwei lint --views --strict` 检查笔记和视图。

## 实体工作流

单击画布左下角的「工作流」，在左侧查看状态。点击侧栏顶部的「工作流设计器」打开编辑窗口。图标右上角显示运行中的数量，下方的琥珀色和红色圆点分别提示待审批和未处理的失败。悬停可查看各状态的数量。侧栏列出执行进度和定时计划，点击具体记录可查看详情。在 [Workspace 示例库](../examples/Workspace/.wuwei/workflows.yaml) 中选择第一个工作流，点击「模拟运行 → 运行测试」，即可预览新建项目时生成的任务和智能体提示。要体验级联，可在示例库的副本中把两个任务的状态都改为 `done`。最后一个任务完成时，Wuwei 会归档父项目，再发出复盘提示。

点击或拖入组件，从输出端口拖到输入端口即可连线，也可在检查器中选择「上一步」。拖动画布空白处可平移，工具栏可缩放、适应画布或自动布局。选中节点或连线即可删除。点击工作流名称可编辑设置。切换到 YAML 可编辑完整配置。保存时会检查当前库的 Schema 和文件版本。

- 每个工作流有唯一 `id`、可选的 `name` 和 `description`、一个 `trigger`、可选的 `guard` 和一组 `actions`。默认启用且自动执行。设置 `enabled: false` 可停用，`mode: preview` 则只记录计划。
- `transition` 监听标量属性 `field`（默认为 `status`）的实际变化，`from` 和 `to` 均可省略。`created` 只需指定实体。移动、重命名或归档笔记会产生新路径，也可能触发 `created` 工作流。首次建索引只建立基准，之后通过校验的外部修改也可触发。草稿校验和被拒绝的文件不会产生事件。
- 条件将 `field`（默认 `status`）与 `value` 比较。`property` 检查触发笔记，`all_related` 检查指定关系指向的笔记，`all_siblings` 检查通过该关系指向同一父笔记的所有同类笔记。集合须非空，可用 `entity` 筛选。
- 默认目标是触发笔记。`via` 指定出向关系时须有唯一目标，可用 `target_entity` 限定目标类型。`scaffold` 按 `entity` 创建笔记，通过 `relation` 指向目标，可设置 `folder`、`title` 和 `properties`。`set_property` 写入 `field` 和 `value`。两者都经过标准写入校验。标量值以字符串填写，Wuwei 按 Schema 转换。
- `agent_prompt` 记录给人或智能体的提示。标题和提示支持 `{{title}}`、`{{path}}`、`{{entity}}`、`{{status}}` 和 `{{target}}`。命令钩子 `exec` 默认禁用。仅在环境变量 `WUWEI_WORKFLOW_EXEC` 与 `command` 的绝对路径完全一致时运行。请使用库外可信程序。程序从标准输入读取一次 JSON 事件，不接收参数，五秒超时。
- `ui.positions` 保存节点坐标，节点 ID 为 `trigger`、`guard` 或动作 ID（默认 `action-1` 等）。无 `ui.edges` 时，动作按列表顺序独立执行。显式的 `{from, to}` 连线构成树，每个动作有一个输入。动作失败会跳过下游步骤，其他分支可继续，已提交的写入会保留。
- 同一级联共享 `causation_id`，默认执行深度 0 至 4，可在全库设置 `max_depth`（1 至 32）。同一规则、路径和状态变化只执行一次，每次级联最多执行 256 个动作。
- 「最近活动」在内存中保留当前库最近 50 次完整的因果追踪。每个步骤在追踪树中有独立的 `id`，`parent_id` 指向触发它的步骤。点击步骤可在画布上定位对应动作。HTTP 和 MCP 写入结果可包含 `workflow_actions`。若工作流也修改了原笔记，再次编辑前请重新读取。

## 完整示例

先将[示例 Schema](../examples/agent-workflow/schema.yaml) 复制到库根目录。创建以下文件，并为 `Roadmap.md`、`Cache.md` 和 `Legacy.md` 各写一个与文件名主体相同的一级标题。

```text
vault/
├── schema.yaml
├── Navigation.md
├── Roadmap.md
├── Cache.md
├── Legacy.md
└── projects/
    └── Index.md
```

**`Navigation.md`**

```markdown
---
entity: moc
---
# Navigation

- [[Roadmap]]
  - Backend
    - [[/projects/Index.md]]
```

**`projects/Index.md`**

```markdown
---
tags: [work/backend]
tree_scope: project:roadmap
parent: "[[Roadmap]]"
supersedes: "[[Legacy]]"
---
# Index

depends_on:: [[Cache]]

The index uses a cache for repeated reads.
```

```mermaid
flowchart LR
    Nav["Navigation.md"] -->|links_to| Road["Roadmap.md"]
    Nav -->|links_to| Idx["projects/Index.md"]
    Idx -->|"parent · moc:Navigation.md"| Road
    Idx -->|"parent · project:roadmap"| Road
    Idx -->|depends_on| Cache["Cache.md"]
    Idx -->|supersedes| Old["Legacy.md"]
```

两条 `parent` 边都从子节点指向父节点。大纲关系由 `Navigation.md` 声明，属性关系由 `projects/Index.md` 声明。查询可以通过作用域选择其中一棵树。行内属性生成 `depends_on` 边。`Legacy.md` 保留在图中，默认从检索结果排除。

## schema.yaml 配置参考

普通 Markdown 写作、双链和搜索都可以用内置规则。需要按任务状态筛选时，在库根目录新建 `schema.yaml`，写入下面的规则即可。

```yaml
entities:
  - entity: task
    properties:
      status: {type: enum, values: [todo, done], default: todo}
```

Frontmatter 中有 `kind: task` 的笔记会归为任务。新建任务时，Wuwei 会填入 `status: todo`。插件添加的其他字段可以保留，只有开启 `lint.enforce` 才会检查未知字段。

要复用按状态筛选任务的查询，请将[共享视图](#共享视图)保存在库根目录的 `.wuwei/views.yaml` 中。

全库可以只维护根目录的一份 `schema.yaml`。用 `match.path` 为不同目录指定规则。首次扫描确认没有局部配置后，Wuwei 在同步时会重新读取根配置。如果目录没有变化且系统提供可靠的变更时间，就可以跳过逐层查找配置文件的步骤。

子目录中也可以放置局部 `schema.yaml`，为该目录新增或覆盖 `entities`、`properties`、`relations`、`hierarchies`、`keys` 和 `guidelines`（更深层目录优先，局部 `match.path` 相对该目录解析，省略时默认为 `<dir>/**`）。[默认配置](../internal/index/default.yaml) 提供物理路径忽略规则（含 `.wuwei/**`）、通用元数据键和目录层级。

| 字段 | 行为 |
| --- | --- |
| `entities` | 每条规则声明 `entity`，可选 `description` 和 `match`。根目录的规则省略 `match` 时，按 `kind` 等于实体名匹配。首条全部匹配的规则生效，未命中的笔记归为 `note`。 |
| `relations` | `name` 直接用作 Frontmatter 或行内属性键。边从声明笔记指向被链接的笔记。 |
| `guidelines` | 可选纯文本，用于记录如何更新状态边、查询时如何过滤实体等约定。用实体和关系的 `description` 说明各自的使用边界。 |
| `properties` | 定义可校验、可查询的 Frontmatter 标量属性，属性名自动加入允许列表。 |
| `constraints` | 用 `when` 匹配字段值，满足条件时用 `require` 要求字段非空或用 `forbid` 禁止字段。可写在根目录、子目录或实体规则中。子目录规则与父级规则叠加，作用于该目录及其后代。 |
| `keys` | 在 `entity`、`title`、`aliases`、`tags`、`tree_scope`、`created_at`、`archived_at` 的基础上增加属性键。匹配键、必填键和关系名自动加入。 |
| `ignore.paths` | 添加库内路径 glob，索引、监听和实时 grep 会跳过这些路径。 |
| `hierarchies` | 默认启用 `folder_tree`，来源为 `filesystem_path`。每条 `indented_list` 规则可用 `only_in_entities` 限定实体。空列表关闭大纲提取和目录范围查询。 |
| `supersession_relation` | 可选，指定一条已声明关系。它指向的笔记视为已替代，用于查询过滤和过时链接诊断。 |
| `lint.enforce` | 默认为 false。启用后，创建、编辑或归档笔记会在写前校验，磁盘变更也会在发布索引前校验。 |

`match.path` 接受库内 glob，`filename_regex` 对文件名应用 Go 正则，`tag_prefix` 匹配标签前缀（同时覆盖 Frontmatter `tags` 和正文中的行内 `#标签`），`frontmatter: {key: ..., equals: ...}` 匹配顶层标量。Frontmatter 的键不区分大小写，值按原样匹配。`required_keys` 指定必须填写的 Frontmatter 字段，`required_headings` 指定正文必须包含的标题（创建脚手架时自动生成 `## <标题>`）。实体也可以声明专属的 `properties`（跨实体同名属性须保持类型兼容）。`protected_blocks` 将区块名映射到固定 Markdown 内容。

关系的 `from` 和 `to` 各接受单个实体名或列表。省略的一端允许任意实体。`is_hierarchy: true` 让边参与层级查询，`acyclic: true` 让诊断把该关系的环路列入 `relation_cycles`。层级检查按 `tree_scope` 分组，同一作用域内的不同层级关系一起检查，包括大纲边。显式声明 `acyclic: true` 时，另按关系名跨作用域检查全库环路。共享 `exclusive_group` 的关系在同一笔记中最多只能有一条属性出边。

修改 Schema 后，Wuwei 在下一次扫描中重新分类并更新链接。第 6 版缓存会从 Markdown 重建到新的 SQLite 文件，旧缓存保留。需要语义检索时请重新生成向量。

### 实体命名和目录

`match` 负责识别实体。希望文件名写错时也能报告问题，可用 `kind` 识别实体，再用 `naming` 校验名称。
例如，下面的规则允许同一迭代中的每个任务按需创建阶段笔记。

```yaml
entities:
  - entity: task
    match: {path: "sprints/**", frontmatter: {key: kind, equals: task}}
    naming:
      filename: README.md
      parent_dir_regex: '^[0-9]{2}\.[a-z][a-zA-Z0-9]*$'
      unique_parent_prefix_regex: '^[0-9]{2}\.'
    layout:
      directories: "sprints/*/*"
      optional_files: [00.问题.md, 01.根因.md]
      allowed_directories: [evidence]
      allow_extra_files: false
```

- `naming.filename` 指定入口文件全名。也可以单独使用 `naming.filename_regex` 检查普通笔记的文件名，包含扩展名。正则使用 Go 语法。父目录正则只检查直接上级名称，前缀正则匹配到的非空开头在同级目录内须唯一。
- `layout` 需要固定的 `naming.filename`。可选的 `directories` 是相对当前配置目录的 glob。只要匹配的目录下有可见的 Markdown 笔记，即使只有嵌套笔记，也会检查入口是否存在并命中本规则。省略 glob 时只检查已识别入口所在的目录。
- `optional_files` 列出入口旁允许的其他笔记。默认禁止额外文件，设置 `allow_extra_files: true` 可放开同级文件名。子目录始终按 `allowed_directories` 匹配第一层名称。Wuwei 检查纳入索引范围的 Markdown 路径，忽略空目录和非笔记附件。
- 可选的实体字段 `paths_since` 接受本地可用的完整 Git 提交号。该提交中已有的相同路径可沿用原名，旧序号仍占用。入口、属性、链接照常检查。新路径也在旧目录中受检。未配置该字段时，无需 Git 历史。

可将规则放入根配置、子目录配置，或只含 `entities` 的 `.wuwei/schema.yaml`。后者从库根匹配，优先于根配置，优先级低于子目录配置。每篇笔记仍采用首条命中的完整规则。旧客户端会跳过该补充文件。

用 `wuwei schema prompt --entity task` 查看规则，`wuwei lint` 或 `lint_vault` 查看诊断。启用 `lint.enforce` 时，通过 `batch_edit` 一起创建入口和阶段笔记可以校验整组结果。

### 属性类型与查询

用 `properties` 声明 YAML Frontmatter 中的标量字段。下面截取了[科研示例库](../examples/research/schema.yaml)中的三个字段。

```yaml
properties:
  status: {type: enum, values: [draft, active, completed], default: draft}
  priority: {type: integer, min: 1, max: 5}
  confidence: {type: number, min: 0, max: 1}
```

- 支持 `string`、`enum`（`values` 为不重复的字符串列表）、`boolean`、`integer`、`number`、`date`（YYYY-MM-DD）和 `datetime`（带时区的 RFC 3339 时间）。时间戳统一按 UTC 比较。数值上下限均包含边界，只允许有限数，整数绝对值须小于 2⁵³。Frontmatter 里的数字和布尔值不要加引号。
- 属性名不区分大小写，不能占用 `entity`、`tags`、`tree_scope` 或关系名。必填项由实体的 `required_keys` 指定。有类型的属性写在 Frontmatter 中，关系仍支持行内写法。
- `wuwei new` 和 `scaffold_note` 会把字符串参数转换成对应类型，并为省略的字段写入配置的默认值。打开、索引或直接创建和编辑 Markdown 都不会自动补值。未开启强制校验时，非法值仍会产生 lint 诊断，并从笔记详情的 `properties` 中省略。
- 所有检索模式和上下文请求都支持 `where`。各条件同时生效，直接写值等同于 `eq`。所有类型支持 `eq` 和 `ne`，数值和日期时间还支持 `gt`、`gte`、`lt`、`lte`。缺少字段时所有比较均不命中，包括 `ne`。未声明的属性、非法值或不支持的操作符返回 HTTP 400 或 MCP 错误。筛选只限制直接命中，补充的关联上下文可以包含其他笔记。

在仓库根目录执行 `wuwei lint --root examples/research`，再用 `wuwei -root examples/research` 打开示例库。将下面的请求发给 `POST /api/query` 或 `query_vault`，会命中 `experiments/Cache.md`。要按主题查看同一项实验，把锚点改为 `topics/Caching.md`，并把 `tree_scope` 改为 `subjects`。

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["projects/Wuwei.md"],
    "direction": "descendants",
    "tree_scope": "projects"
  },
  "include_entities": ["experiment"],
  "where": {
    "status": "active",
    "priority": {"gte": 3},
    "confidence": {"gte": 0.8}
  }
}
```

### Schema 命令

```sh
wuwei schema prompt --entity agent_session --relations parent,depends_on
wuwei new --entity agent_session --parent '[[/sessions/release/Orchestrator.md]]' sessions/release/Research.md
wuwei lint
wuwei lint --strict --views
wuwei doctor --strict
wuwei lint --since HEAD
wuwei version
```

在 Git 库中，`--since` 比较指定提交和当前磁盘的全库诊断，包含新增笔记和未修改页面的断链。
按路径、字段、规则来源、问题代码、消息、警告级别和出现次数比较，忽略行号变化。自动提交环境应使用修改前记录的提交号。
`--strict` 让警告也返回失败。`--views` 额外校验当前共享视图，视图错误直接返回失败。
诊断只统计笔记链接，附件和目录应另行核对。`wuwei version` 显示当前构建及可用的 Git 版本信息。

命令默认以当前目录为库根，也可以用 `--root DIR` 指定目录。提示包含匹配条件、描述、协作约定和最多两组通过 lint 的示例笔记。创建脚手架时用可重复的 `--set KEY=VALUE` 填写字段。该实体只有一种适用的出向层级关系时，可以使用 `--parent`。有多种时直接设置对应的关系属性。

`wuwei lint` 校验属性、必填字段、必填标题（`required_headings`）、受保护区块、断链（含库内 Markdown 链接）、标题 `#锚点`、关系端点、互斥组、环路以及指向已替代笔记的过时链接，并给出文件与行号。`wuwei doctor` 列出孤立笔记。可通过 MCP 的 `lint_vault` 预检草稿。开启校验时，API 会即时返回拒绝写入的结构化问题。外部变更也要通过索引校验。未通过校验的文件在索引中保留上次通过的版本。

属性可设置 `unique: true` 要求同名字段的值唯一。枚举属性可以声明 `transitions`。例如 `{draft: [active], active: [done], done: []}` 要求从草稿进入进行中，完成后不能再切换状态。未列出的起始状态不限制下一步。开启严格校验后，外部编辑也会与上次通过校验的状态比较。首次建索引没有可比较的历史状态。

### 从 Markdown 到图边

```mermaid
flowchart TD
    Files["库内 Markdown 文件"] --> Ignore{"路径是否被忽略？"}
    Rules["内置规则与 schema.yaml"] --> Ignore
    Ignore -->|是| Skip["跳过文件或目录"]
    Ignore -->|否| Parse["读取 Frontmatter 并解析 Markdown AST"]
    Rules --> Parse
    Parse --> Node["分类并提取检索文本"]
    Parse --> Links["提取正文、属性和大纲链接"]
    Links --> Resolve{"两端能否解析为库内笔记？"}
    Resolve -->|能| Link["记录解析后的两个端点"]
    Resolve -->|不能| Issue["保留原始引用和解析状态"]
    Node --> Store["提交 SQLite 索引"]
    Link --> Store
    Issue --> Store
    Store --> Graph["根据已解析链接发布图谱"]
```

| 声明方式 | 抽取规则和方向 |
| --- | --- |
| 正文链接 | 库内的普通 Markdown 链接、引用式链接、Wiki 链接或 Wiki 嵌入会生成 `源 → 目标` 的 `links_to` 边。代码示例中的链接会跳过。 |
| Frontmatter 属性 | 值由一个完整的 Wiki 链接组成时，例如 `parent: "[[Roadmap]]"`，会生成从当前笔记指向目标笔记的属性边。列表可包含多个链接值。 |
| 行内属性 | 段落行首或列表项开头的关系声明可连续指向多个 Wiki 链接，支持空格、制表符、英文逗号、中文逗号和顿号分隔。在 `depends_on:: [[Cache]]、[[Queue]] 另见 [[Guide]]` 中，只有前两个链接是依赖。行中可写 `请找 [owner:: [[Lee]]]`，同一行的每个括号字段单独校验。行中未加括号的 `等待 depends_on:: [[Cache]]` 仍生成 `links_to` 边。 |
| 缩进大纲 | 对命中大纲规则的笔记，每个列表项的第一个库内正文链接代表该项。带链接的子项向最近带链接的上级项生成 `parent` 边。纯文本分组会沿用最近带链接的上级。边的 `hierarchy` 记录规则名，`tree_scope` 为 `moc:<声明文件路径>`。顶层列表项里的链接仍生成普通正文边。 |

Frontmatter 和行内关系默认继承笔记顶层的 `tree_scope`。在 `relations` 的某项中设置 `tree_scope` 可以覆盖该关系的作用域。大纲边仍按声明文件独立分组。默认 `lint.enforce: false` 时，未声明关系的属性键按自身的小写名称生成非层级关系。启用 `lint.enforce: true` 后，`wuwei lint` 会报告未知属性键，这类错误会阻止新索引版本发布。

Wiki 链接中的裸名称依次匹配文件名（去掉扩展名）、标题和 Frontmatter 的 `aliases`。带目录的 `[[sub/Note]]` 优先匹配库内路径，再匹配唯一的路径后缀。要指向特定文件，可以使用库根路径，例如 `[[/projects/Index.md]]`。缺失或歧义的引用保留在笔记详情和巡检报告中。图谱接口返回不同笔记之间解析成功的边。同一条边的多处声明在图中合并，笔记详情仍按 `origin` 保留声明记录。大纲边的 `origin` 可以与两个端点都不同。

## Agent 工作流

[示例 Schema](../examples/agent-workflow/schema.yaml) 定义编排笔记和会话实体，并为工作流启用大纲。

在示例库的 `sessions/release/` 下创建这些文件，并为 `Findings.md` 写入标题 `# Findings`。

**`sessions/release/Orchestrator.md`**

```markdown
---
entity: agent_orchestrator
---
# Release orchestration

- [[/sessions/release/Orchestrator.md]]
  - [[/sessions/release/Research.md]]
  - [[/sessions/release/Review.md]]
```

**`sessions/release/Research.md`**

```markdown
---
entity: agent_session
tree_scope: session:release
parent: "[[/sessions/release/Orchestrator.md]]"
reads_from: "[[/projects/Index.md]]"
produces: "[[/sessions/release/Findings.md]]"
hands_off_to: "[[/sessions/release/Review.md]]"
---
# Research
```

**`sessions/release/Review.md`**

```markdown
---
entity: agent_session
tree_scope: session:release
parent: "[[/sessions/release/Orchestrator.md]]"
depends_on: "[[/sessions/release/Research.md]]"
reads_from: "[[/sessions/release/Findings.md]]"
reviews: "[[/projects/Index.md]]"
distills_to: "[[/Cache.md]]"
---
# Review
```

两篇子笔记在 `session:release` 中声明父关系。大纲在 `moc:sessions/release/Orchestrator.md` 中声明同样的父关系，并标记 `hierarchy: agent_swarm`。顶层自引用将子列表挂到 `Orchestrator.md` 下。笔记详情保留这条 `links_to` 声明。图谱接口过滤自环，`hierarchy_cycles` 和 `relation_cycles` 也会跳过这条普通链接。查询可选择其中一个作用域。例如，以下请求列出编排笔记下的两个 Agent 会话。

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["sessions/release/Orchestrator.md"],
    "direction": "descendants",
    "tree_scope": "session:release",
    "include_relations": ["parent"]
  }
}
```

### 关系环路检查

`diagnose_vault` 和 `GET /api/diagnose` 按配置中每条 `acyclic: true` 的关系分别判环，沿声明方向检查整个库。每个有环的强连通分量返回一条首尾相同的 `paths`，并附上 `relation`。关闭写入校验时，在 Review 中添加一条指回 Research 的 `hands_off_to`，索引后会得到以下结果。启用校验时，lint 会在发布前拒绝环路。

```json
{
  "relation_cycles": {
    "total": 1,
    "items": [
      {
        "relation": "hands_off_to",
        "paths": ["sessions/release/Research.md", "sessions/release/Review.md", "sessions/release/Research.md"]
      }
    ]
  }
}
```

## 检索方式

`POST /api/query` 和 MCP `query_vault` 使用同一组查询字段。HTTP 请求体上限为 64 KiB。`mode` 决定怎样找，`scope` 和笔记过滤字段决定在哪里找。

### 按项目查询共享视图

让 MCP 客户端连接 [Workspace 示例库](../examples/Workspace)，例如问它「示例项目有哪些进行中的任务？请核对任务原文。」客户端可以按以下步骤查询。

1. 调用 `describe_schema`，传入 `{}`。在 `Saved Views` 中找到「进行中的任务」，确认它筛选的是 `task` 和 `status: in_progress`。
2. 调用 `query_vault`，传入下方参数。已知项目目录时，`scope.folder` 会包含所有子目录，末尾的 `/` 可省略。

   ```json
   {
     "view": "进行中的任务",
     "scope": {"folder": "projects/wuwei-onboarding/"}
   }
   ```

3. 从 `items` 读取匹配项，将每项的 `path` 传给 `read_note`。示例库返回一条[进行中的任务](../examples/Workspace/projects/wuwei-onboarding/tasks/design-quick-views.md)。查询不会修改任务状态。

如果只知道项目名称，用 `{"mode":"keyword","q":"知识库上手体验","include_entities":["project"]}` 查找项目入口，再将返回的路径填入 `scope.anchors`。这样可以沿层级关系找到归属于项目的任务，即使任务存放在其他目录。

```json
{
  "view": "进行中的任务",
  "scope": {"anchors": ["projects/wuwei-onboarding/README.md"]}
}
```

Wuwei 每次查询都会从 `.wuwei/views.yaml` 读取同名视图。带 `q` 的视图使用 `keyword`，其他视图使用 `graph_only`。请求中只需传入准确的 `view` 名称，可选 `scope`、`limit` 和 `enrich`。请省略 `mode`、`q` 和其他筛选条件。视图名不存在或请求与视图的范围冲突时会返回错误。

### 检索模式

普通查询也接受 `mode: "text"`，结果中的模式为 `keyword`。

| 模式 | 适用场景 | 数据来源与匹配方式 |
| --- | --- | --- |
| `keyword` | 查找已知术语、标识符或短语 | 对已索引的路径、标题和内容做不区分大小写的字面子串匹配。查询达到三个 Unicode 字符时，先用内存中的三元组索引筛选候选，再核对完整短语。更短的查询直接查找子串。标题命中优先。 |
| `semantic` | 按含义查找措辞不同的内容 | 用本机模型向量化查询，按每篇笔记最佳分块的余弦相似度排名。模型或向量不可用时，HTTP 返回 `409`。 |
| `hybrid`（默认） | 同时查找确切用词和相关概念 | 用倒数排名融合全文与语义结果。模型或向量不可用时使用全文结果。 |
| `grep` | 按大小写或正则查找原文 | 每篇 UTF-8 Markdown 返回首个匹配行，区分大小写。设置 `regex: true` 可使用 Go 正则。实时搜索会跳过含无效 UTF-8 或单行超过 1 MiB 的文件。省略范围、实体、属性和标签过滤时，尚未入索引的新文件也可命中。开启 `lint.enforce` 时，grep 只搜索上次通过校验的快照。 |
| `graph_only` | 按关系、目录或过滤条件列出笔记 | 直接返回符合条件的已索引笔记，按距离及路径排列。可以省略 `q`。 |

语义检索支持部分向量覆盖，参与检索的是已为当前模型生成向量的分块。模型通过 `-model`、`WUWEI_MODEL_DIR` 或本机默认目录指定。已验证 BAAI/bge-small-zh-v1.5 的 ONNX 导出。用 `POST /api/vectors` 补齐缺失向量，或以 `-auto-vectors` 启动，在索引后自动补齐。覆盖情况见 `GET /api/status` 的 `vectors.indexed/total`。

### 查询执行流程

```mermaid
flowchart TD
    Query["查询请求"] --> View["如指定 view，读取共享视图条件"]
    View --> Scope["计算图范围与目录范围"]
    Scope --> Candidates["按类型、属性、标签和替代关系筛选"]
    Candidates --> Mode{"选择检索模式"}
    Mode -->|keyword| Text["内存子串检索"]
    Mode -->|semantic| Vec["计算分块相似度"]
    Mode -->|hybrid| Fusion["融合全文与向量名次"]
    Mode -->|grep| Disk["扫描磁盘文件"]
    Mode -->|graph_only| Graph["列出候选笔记"]
    Text --> Rank["计分、排序、取前若干条"]
    Vec --> Rank
    Fusion --> Rank
    Disk --> Rank
    Graph --> Rank
    Rank --> Enrich["按需补充祖先、关联笔记和证据"]
    Enrich --> Result["返回 mode 和 items"]
```

### 范围和过滤条件

省略 `scope` 时从全库开始。图查询用 `scope.anchors` 指定库内相对路径，例如 `Roadmap.md`。有多个锚点时，默认 `combine: "union"` 取并集，`combine: "intersect"` 取交集，两者均使用结果到各锚点的最短距离。

| `scope.direction` | 遍历方式 |
| --- | --- |
| `self`（普通查询默认） | 只选择锚点，深度为 0。 |
| `ancestors` | 从子节点沿层级边的出边向上找父节点。 |
| `descendants` | 从父节点沿层级边的入边向下找子节点。共享视图指定锚点且未指定方向和关系时默认使用此方向。 |
| `siblings` | 通过共同的直接父节点找同级笔记，深度为 2。 |
| `outgoing` | 从锚点沿出边向外遍历，默认一跳。 |
| `incoming` | 沿指向锚点的入边反向遍历，默认一跳。 |
| `neighbors` | 沿入边和出边遍历，默认一跳。 |

后六种方向默认省略锚点。设 `include_self: true` 可把锚点加入结果。`max_depth` 限制距离。省略或设为 `0` 时，祖先和后代遍历可覆盖全部可达节点，`outgoing`、`incoming` 和 `neighbors` 仍默认一跳。`max_depth` 为 1 时不会返回同级笔记。

- **选择树和边。** `tree_scope` 选一棵逻辑树，例如 `moc:Navigation.md`。`include_relations` 和 `exclude_relations` 使用规范关系名，`include_hierarchies` 和 `exclude_hierarchies` 使用层级规则名，例如 `moc_outline`。`is_hierarchy` 为 `true` 时选择层级边，为 `false` 时选择普通边。每个包含列表匹配其中任一名字，不同过滤字段同时生效，排除优先。祖先、后代和同级遍历使用层级边。
- **选择目录。** 启用 `filesystem_path` 规则后，可直接使用 `"scope":{"folder":"projects"}`。也可用 `folder` 裁剪图查询结果。要按命名目录层级查询，将层级规则名设为 `tree_scope`，在 `anchors` 中传入目录路径，并使用 `descendants`。锚点目录下的直接文件深度为 1。用 `.` 表示库根。
- **筛选笔记。** `include_entities` 匹配任一列出的实体，`exclude_entities` 排除列出的实体，`tags` 要求全部匹配。配置的替代关系所指向的笔记默认从结果中排除，设置 `include_superseded: true` 可纳入。范围、实体和标签从已索引路径中选候选，对 `grep` 也适用。

图接口用重复的 URL 查询参数表示列表类型的边过滤字段，例如 `GET /api/graph?center=Roadmap.md&include_relations=parent`。指定中心笔记时，遍历和输出都使用过滤条件。全库图保留全部节点，按条件筛边。MCP `inspect_graph` 在参数顶层接收边过滤字段。

### 查询示例

在 `Roadmap.md` 的大纲后代中检索 `cache`，只保留标记为 `work/backend` 的笔记。对示例库，这会返回深度为 1 的 `projects/Index.md`。`related` 中可以看到 `Cache.md` 及作为证据的 `depends_on` 声明。

```json
{
  "q": "cache",
  "mode": "keyword",
  "scope": {
    "anchors": ["Roadmap.md"],
    "direction": "descendants",
    "tree_scope": "moc:Navigation.md"
  },
  "tags": ["work/backend"],
  "enrich": {"ancestors": true, "related": 1, "relations": ["depends_on"]}
}
```

沿 `project:roadmap` 作用域内的 Frontmatter 关系查找 `Roadmap.md` 的直接子节点。

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["Roadmap.md"],
    "direction": "descendants",
    "tree_scope": "project:roadmap",
    "include_relations": ["parent"],
    "max_depth": 1
  }
}
```

使用目录层级列出 `projects` 下的直接文件。

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["projects"],
    "direction": "descendants",
    "tree_scope": "folder_tree",
    "max_depth": 1
  }
}
```

沿 `depends_on` 出边查找 `projects/Index.md` 两跳以内的前置依赖：

```json
{
  "mode": "graph_only",
  "scope": {
    "anchors": ["projects/Index.md"],
    "direction": "outgoing",
    "include_relations": ["depends_on"],
    "max_depth": 2
  }
}
```

将 `direction` 改为 `"incoming"` 则可反向查找依赖该目标的笔记。

用 `{"mode":"grep","q":"depends_on:: [[Cache]]"}` 查找磁盘上声明 `Cache` 依赖的行。

### 排序与关联上下文

返回结构为 `{mode, items}`；在限定图/目录范围时会附带 `entity_counts`，在限定范围或筛选实体时会附带 `property_counts`（统计 `where` 条件应用前的范围内候选分布）。每项包含路径、标题、得分和深度，适用时附摘要或行号。`limit` 默认 25，可取 1–100。同分按路径排序。文本检索的 `q` 接受 1–1,000 个 Unicode 字符。

- `keyword` 取全文检索名次的倒数，名次从 1 开始。`hybrid` 对每个命中的排名列表累加 `1 / (60 + rank)`。`semantic` 的基础分是最佳分块的余弦相似度。`grep` 和 `graph_only` 的基础分为 1。
- 限定查询范围时，深度系数为 `1 + 1/(1+depth)`。正分乘以该系数，负分除以该系数，零分保持。得分用于同一请求内排序。
- `enrich.ancestors: true` 按查询的树作用域与边过滤条件补齐最多六层逻辑祖先。`enrich.related` 从各命中笔记继续遍历一到两跳，每项最多补充 50 篇关联笔记。它沿用边过滤字段，也可用 `enrich.relations` 进一步限制关系类型。关联遍历可以超出查询指定的树作用域和候选范围，默认跳过被替代的笔记。`via` 是上一跳笔记，`evidence` 包含声明文件、关系、作用域和原文片段。证据方向为 `out` 时从 `via` 指向关联笔记，为 `in` 时指向 `via`。

要把查询结果整理成 Markdown 上下文，可调用 `POST /api/context` 或 MCP `pack_context`。传入 `query` 和可选的 `max_chars`。字符预算默认 6,000，可取 1–50,000 个 Unicode 字符。打包包括命中、祖先和关联证据，并去除重复引文。关联证据默认查一跳，可显式指定两跳。响应包含 `context`、`characters` 和 `truncated`。

## HTTP API

路径等 URL 查询参数需要编码。同步请求遇到 SQLite 锁冲突时会返回 `503`，并附 `Retry-After: 1`。

| 方法和路径 | 用途 |
| --- | --- |
| `POST /api/library` | 传入绝对路径 `root` 打开笔记库并启动索引，返回 `202`。 |
| `GET /api/status` | 查看当前库、索引状态、修订号、错误和向量覆盖。`watchError` 记录文件监听错误。 |
| `GET /api/events` | 通过 SSE 订阅索引更新和 `agent` 事件。 |
| `GET /api/agent/capabilities?kind=mcp`、`GET /api/agent/capabilities?kind=skill` | 按智能体列出本机服务名或 Skill 名。 |
| `GET /api/agent/providers`、`GET /api/agent/proxy`、`GET /api/agent/config` | 查看本机 Agent、代理和配置。用 `POST /api/agent/config` 保存配置。 |
| `POST /api/agent/start`、`prompt`、`cancel`、`close` | 共用 `/api/agent/` 前缀，分别用于启动会话、提问、取消本轮和关闭会话。提问返回 `202`，可按 `card_id` 和 `turn_id` 匹配流式事件。 |
| `POST /api/agent/policy`、`POST /api/agent/permission` | 设置会话权限策略或回应 ACP 授权请求。 |
| `GET /api/agent/herdr`、`POST /api/agent/herdr/focus`、`POST /api/agent/herdr/keys` | 列出活跃终端、聚焦或预览终端、发送按键。启动会话时用 `terminal` 指定要连接的终端地址。 |
| `POST /api/agent/herdr/watch` | 传入 `card_id`、`generation`、每次连接唯一的 `watch_id` 和 `action`。先 `open`，再依次 `read`，最后 `close`。按返回的 `cols` 和 `rows` 创建终端，依次写入 Base64 解码后的 `data`。空帧继续读，`ended` 表示结束。SSE 只传递 Herdr 会话状态。默认只读。尺寸帧带有 `can_control: true` 时，可用新的 ID 和 `control: true`、`cols`、`rows` 重新 `open` 接管同一终端。接管期间可按顺序发送 `input`（Base64 编码的 `data`，解码后每次最多 32 KiB）和 `resize`（`cols`、`rows`）。`close` 仅断开连接。 |
| `POST /api/reindex` | 将索引与磁盘重新核对，返回 `202`。 |
| `GET /api/graph` | 返回图节点和满足过滤条件的有向边。指定 `center` 可查询局部图，`hops` 支持 0–6，`limit` 为 1–5,000 个节点，含中心节点。 |
| `GET /api/neighbors?path=...` | 分页查询一跳邻居。`direction` 可取 `in`、`out` 或 `both`，`total` 为去重后的邻居笔记数。 |
| `GET /api/ancestors?path=...` | 查询最多六层逻辑祖先，按距离由远及近排列。传入 `scope` 可选一棵树，省略时跨树遍历。 |
| `GET /api/parent-cycle` | 查找指定树中的环路。`cycle` 首尾路径相同，无环时为空。省略 `path` 时检查整棵树，省略 `scope` 时检查未指定作用域的边。 |
| `GET /api/note?path=...` | 读取已索引的正文、`content_hash`、标题位置和链接声明。 |
| `GET /api/workflows` | 读取工作流、`yaml` 原文、`content_hash`、配置错误和最近活动。 |
| `PUT /api/workflows` | 提交包含 `yaml` 或 `workflows` 列表与可选 `max_depth` 的 JSON。可用 `expected_hash` 检测冲突。 |
| `POST /api/workflows/simulate` | 如 `{"entity":"task","from":"todo","to":"done"}`。可用 `path` 读取实际关系、`properties` 模拟属性、`yaml` 测试未保存的配置。返回本次事件的 `matched` 和 `actions`，不执行命令、不写入、不推演下游提交。 |
| `POST /api/note` | 用 `expected_hash` 校验后编辑已有笔记。 |
| `POST /api/note/create` | 在未占用的库内路径创建笔记，返回 `201`。 |
| `POST /api/note/archive` | 用 `expected_hash` 校验后将笔记移动到未占用的库内路径。 |
| `POST /api/canvas/view-paths` | 返回侧栏视图匹配的全部相对路径，供客户端排序和分页。请求包含当前库的 `root` 和 `note` 对象。 |
| `POST /api/canvas/*` | 其他画布接口按当前库 `root` 校验，支持编辑与创建笔记（`edit`、`create`、`new`）、查看库和笔记规则（`workspace`、`schema`、`explain`）、检查草稿（`lint`）及读取和上传附件（`asset`、`upload`）。 |
| `POST /api/query` | 按名称运行[共享视图](#按项目查询共享视图)，或按全文、向量、图范围、实时磁盘内容检索。 |
| `POST /api/context` | 将检索结果和证据打包成 Markdown。 |
| `GET /api/diagnose?limit=100` | 返回指定索引快照的链接问题、层级环路、无环关系中的环路、孤立笔记和过时链接，并附 `graph_revision`。 |
| `POST /api/vectors` | 异步生成缺失向量，中断后可续建。 |

调用 `POST /api/canvas/view-paths` 时，使用 `GET /api/status` 返回的 `root`。例如 `{"root":"/path/to/Workspace","note":{"name":"进行中的任务","recent_days":3}}`。`recent_days` 可取 `3`、`7` 或 `0`，省略或传 `0` 表示不限时间。依赖当前笔记的视图可在 `note.active_note` 传入笔记的库内相对路径。

### 索引事件

`GET /api/events` 在首次连接和重连时发送 `status` 快照。SQLite 事务提交且内存图更新后发送 `index`，重试失败时发送 `index_error`。切换库会关闭旧连接。

事件包括库 `root`、本次打开以来的扫描 `revision`、持久化的 `graph_revision`、索引状态 `indexing` 和最多 1,024 个已提交的 `paths`。节点、边或目录范围发生变化时，`topology_changed` 为 true。路径超出上限或其他进程更新共享缓存时，`paths_incomplete: true` 提示刷新完整视图。

### 笔记写入

编辑或归档前，从笔记详情读取 `content_hash`，作为请求的 `expected_hash`。编辑需传 `path`，并提供完整的 UTF-8 Markdown `content`，或提供 `old_text` 和 `new_text`。旧文本须恰好出现一次。新文本为空时删除匹配片段。成功返回 `path`、`content_hash` 和 `updated`。哈希冲突返回 `409` 和当前哈希。全文替换冲突还会返回 `current_content` 和从 `start_line` 开始的 `difference`。

Wuwei 在准备临时文件前和替换前均校验磁盘内容的哈希。共享缓存的 Wuwei 进程会串行执行替换和归档，外部编辑器仍可能与最后一次校验发生竞态。

创建需传 `path` 和 `content`。归档需传源 `path`、`destination` 和 `expected_hash`，返回目标 `path`、原 `source_path` 和 `content_hash`。两者均校验目标路径和忽略规则，创建缺失的父目录，目标已存在时返回 `409`。若文件系统拒绝硬链接，创建可能改用独占创建，其他程序可能读到尚未写完的文件。归档要求硬链接支持，创建目标后再移除源路径，中断时可能保留两条路径。写入后可通过 SSE 确认索引更新。

## MCP

在桌面版「设置 → MCP」中选择 Claude Code、Codex、Cursor 或 Claude Desktop。点击「一键写入配置」，将当前知识库的 `wuwei` 条目写入客户端的用户配置。若配置文件已存在，Wuwei 会先在同一目录下自动备份，例如 `config.toml.wuwei.bak`。写入成功后，面板会显示配置文件路径和本次生成的备份路径。

也可以复制当前知识库的接入命令或配置。

- **Claude Code 或 Codex**　点击「复制一键命令」，在终端中运行。
- **Cursor 或 Claude Desktop**　点击「复制配置」，将 JSON 合并到客户端配置中。随后在 Cursor 的「Settings → MCP」中刷新，或完全退出并重新打开 Claude Desktop。
- **通用 JSON**　适用于其他支持 `mcpServers` 的客户端。如果列表中没有 Claude Desktop，也可选用此项，将配置合并到 `claude_desktop_config.json` 中。

「高级选项」可更改可执行文件路径，也可在动态 HTTP MCP 可用时复制全库配置和远端 SSH 反向隧道命令。

桌面版已内置 MCP 服务。使用命令行时，将下方的可执行文件和知识库路径替换为实际绝对路径，再运行对应客户端的命令。macOS 版的可执行文件位于 `Wuwei.app/Contents/MacOS/Wuwei`。

```sh
claude mcp add wuwei -- "/path/to/wuwei" mcp -root "/path/to/notes"
codex mcp add wuwei -- "/path/to/wuwei" mcp -root "/path/to/notes"
```

也可以手动配置 stdio MCP。将以下示例中的可执行文件和知识库路径替换为实际绝对路径。`wuwei mcp` 同样接受 `-data`、`-model` 和 `-auto-vectors`。

**Codex** 使用 `~/.codex/config.toml`。

```toml
[mcp_servers.wuwei]
command = "/path/to/wuwei"
args = ["mcp", "-root", "/path/to/notes"]
```

**Claude Code** 使用 `~/.claude.json` 或项目的 `.mcp.json`，**Cursor** 使用 `~/.cursor/mcp.json` 或项目的 `.cursor/mcp.json`。其他支持 `mcpServers` 的客户端也可使用以下 JSON。若文件中已有 `mcpServers`，只需合并其中的 `wuwei` 条目。

```json
{
  "mcpServers": {
    "wuwei": {
      "command": "/path/to/wuwei",
      "args": ["mcp", "-root", "/path/to/notes"]
    }
  }
}
```

在「设置 → MCP」中点击「复制验证提示词」，新开会话并发送。也可以让 AI 先调用 `describe_schema` 读取知识库规则，再调用 `query_vault`（`{"mode":"graph_only","limit":5}`）列出笔记标题和路径。

| 工具 | 用途 |
| --- | --- |
| `describe_schema` | 首次查询或写入前传入 `{}`，获取当前规则、Frontmatter 示例、目录和共享视图。可用 `entity` 或 `relations` 单独查看规则。 |
| `query_vault` | 使用与 `POST /api/query` 相同的字段查询。可按名称运行视图，示例见[按项目查询共享视图](#按项目查询共享视图)。 |
| `read_note` | 按路径读取已索引的笔记和 `content_hash`。 |
| `inspect_graph` | 按 `center` 和可选的 `hops`、`limit` 与边过滤字段读取局部图。 |
| `lint_vault` | 使用 `wuwei lint` 的规则检查磁盘文件或预检内存草稿。 |
| `scaffold_note` | 按 Schema 校验并创建笔记，生成实体字段和受保护区块。 |
| `create_related_note` | 校验源笔记的哈希，创建新笔记并按指定方向写入关联。 |
| `create_note` | 使用与 `POST /api/note/create` 相同的字段创建笔记。 |
| `edit_note` | 使用与 `POST /api/note` 相同的字段编辑笔记。 |
| `batch_edit` | 在 `operations` 中组合 `create` 和 `edit`。每个路径只能出现一次，编辑需要 `expected_hash`。严格模式先校验整组草稿。 |
| `move_note` | 用 `expected_hash` 校验后重命名或移动笔记，并自动更新全库的双链、关系属性与相对 Markdown 链接。 |
| `archive_note` | 使用与 `POST /api/note/archive` 相同的字段归档笔记，不改写指向它的链接。 |
| `pack_context` | 使用与 `POST /api/context` 相同的字段打包上下文。 |
| `diagnose_vault` | 报告缺失、歧义、无效或越界链接，以及标题锚点异常、层级环路、无环关系中的环路、孤立笔记和指向已替代笔记的链接。每组含有 `total`，最多返回 `limit` 项。`limit` 默认为 100，可取 1–1,000。 |

`scaffold_note` 接受 `path`，以及可选的 `entity`、`title`、`parent` 和字符串值的 `properties`。它复用 `wuwei new` 的脚手架，创建成功后返回 `path`、`content_hash` 和 `updated`。若新笔记校验失败，会在写入前返回结构化的 `issues`。

先用 `read_note` 获取源笔记的 `content_hash`，将它作为 `expected_hash` 传给 `create_related_note`。例如，传入 `{"source":"Plan.md","expected_hash":"<content_hash>","path":"Summary.md","relation":"links_to","reverse":true,"body":"摘要正文"}`，会在新笔记末尾写入指向源笔记的双链。设为 `reverse: false` 则在源笔记末尾追加指向新笔记的链接。也可以指定已声明的关系名，以及可选的 `entity` 和字符串值的 `properties`。源笔记已更改时，先重新读取并检查内容再重试。

调用 `lint_vault` 时，传 `{}` 可检查整个库，只传 `path` 则返回归属于该文件的诊断。再传入完整的 `content`，即可在调用 `create_note` 或 `edit_note` 前预检新建或替换草稿。草稿可能影响其他笔记的链接，因此预检返回全库诊断。每条诊断包含 `path`、`line`、`code`、`message` 和 `warning`。lint 直接读取磁盘文件，索引失败后仍可调用。MCP 初始化会附上简短的 Schema 摘要。首次读写或查询前可用 `describe_schema` 获取完整契约。启用 `lint.enforce: true` 时，`create_note`、`edit_note` 和 `archive_note` 在写盘前校验，失败时返回结构化的 `issues`。相同的 HTTP 写入会返回 422。

严格模式会在内存中模拟归档，校验移动后的全库，并拦截会使原本已解析的笔记链接失效或指向其他文件的移动，包括 Markdown 链接和嵌入。归档不会自动改写引用。可先将路径引用改为移动后仍能唯一解析的文件名链接，再尝试归档。

如果外部修改未通过 lint，MCP `read_note` 可读取上次已索引的笔记，并用 `index_warning` 标明当前问题。用 `lint_vault` 检查磁盘版本，`edit_note` 仍会校验磁盘哈希和修复后的全库。全文编辑冲突时，先核对 `current_content` 和 `content_hash`，再合并修改。首次建索引就失败且没有可用快照时，需要先修复磁盘文件。

用 `lint_vault` 的 `drafts` 一次预检多篇笔记。键是库内相对路径，值是完整 Markdown。设 `incremental: true` 后只返回修改文件的问题及新引入的跨文件问题。诊断可包含 `field`、`actual`、`expected`、`rule_source` 和 `suggestions`。订阅 `wuwei://diagnostics` 或 `wuwei://diagnostics/Plan.md`，收到更新通知后重新读取资源。

严格模式下，如果无关的外部修改仍有错误，Wuwei 会将已校验的写入与上次通过的快照合并，再校验整个候选快照。只有规则版本一致且校验通过才发布这些写入，`read_note` 仍会带上 `index_warning`。批量写入失败时，Wuwei 会尝试回滚。若某个文件已被外部保存或替换，Wuwei 会保留该文件，并在有备份时报告备份路径。

桌面版的动态 HTTP MCP 会话在切库后可继续读取和订阅当前库。写入前需要重新连接并调用 `describe_schema`，切回原库也一样。设置中复制的全库配置会授予全库访问权限，请勿将它用于需要隔离的终端。

#### 设置 → MCP

在「全部支持的智能体」下选择工作组访问范围。默认提供卡片信息与正文。「仅卡片信息」会从服务端移除 `read_note`，保留 `inspect_workspace` 和工作组资源。「关闭」会停止提供工作组凭据和提示上下文。该设置仅针对工作组，独立工作流不会获得工作组凭据。

外部服务支持 Codex、Claude Code 和 Antigravity。选择「仅使用所选」后勾选服务，留空会排除所有用户配置中的服务。在 Codex 下还可按服务输入工具名，用逗号分隔。已有的工具限制仍然有效。列表读取本机用户配置中的服务名，不启动服务。远端按执行机器的同名配置匹配。Claude Code 和 Antigravity 将选中的服务定义放入临时配置，进程退出后清理。请只选可信的服务。

#### 设置 → Skill

为 Codex 或 Claude Code 选择「仅使用所选」「禁用所选」或「全部禁用」。列表扫描 Codex 用户目录下的 `skills`、用户及项目的 `.agents/skills` 和 Claude 的用户及项目 `.claude/skills` 中的直接子目录。启动时按执行机器和工作目录重新发现。内置、插件及其他目录的 Skill 不在扫描范围内。Claude Code 的「全部禁用」还会关闭斜杠命令。

#### 批量下发和删除配置

在 MCP 或 Skill 页面选择来源，修改或选用已有配置，点击「下发配置」。每一行对应全局或当前库的一个工作组，每一列对应默认配置或单个智能体。「全选工作组」仅选中该列的工作组，不勾选全局。下发会复制本页明确设置的选项，已有的同类选项会被覆盖。工作组访问权限只写入默认列，工具白名单只可下发到 Codex。未保存的修改也可下发。只有勾选「同时保存来源配置」才会同时保存来源的修改。

下发生成独立副本。展开「已配置的目标」并选择一项，点击「删除配置」并确认即可移除本页的覆盖。删除后按上级配置或默认行为启动，不会删除服务定义、Skill 文件或其他目标的覆盖。两页分别保存和删除。

优先级从低到高为全局、全局指定智能体、当前工作组、工作组指定智能体。工作流节点可分别覆盖对应智能体的全局设置，按本机库路径、工作流 ID、节点 ID 和智能体匹配，不写入 YAML。更改后请新开终端。自定义 Codex 筛选需要 Python 3.11 或更高版本。设置只控制 Wuwei 启动器和工作组接口，无法限制文件系统、其他 CLI、插件或项目额外加载的工具。

#### 工作组终端的只读上下文

在工作组新开的 Herdr Shell 中运行 `codex`、`claude` 或 `agy` 即可接入 `wuwei_workspace`，无需把设置中的全库 MCP 配置复制给它们。首次使用仍需完成各 CLI 自己的登录和信任确认。启动器需要执行端安装 Python 3.8 或更新版本，Windows 使用 `python.exe`，macOS 和 Linux 使用 `python3`。

- Codex 通过进程级配置读取 `WUWEI_MCP_URL` 和 `WUWEI_MCP_TOKEN`，并停用用户配置中名为 `wuwei`、`theforest` 或指向本机全库服务的条目。不要另外配置使用其他名字的全库工具，也不要占用 `wuwei_workspace` 这个名称。
- Claude Code 在本次会话使用专属 MCP 配置，默认不加载其他常规 MCP 配置。Antigravity CLI 使用独立进程、临时主目录及 stdio 桥接，沿用已有的 Antigravity 应用目录。它看不到通常主目录下的其他全局配置。
- 新终端的 PATH 优先使用 Wuwei 启动器。全局 PATH、Shell 初始化文件和项目配置都不会改动。请使用普通命令名，绝对路径、别名或自行重设 PATH 可能绕过启动器。工作组令牌不会写进启动参数或 MCP 文件。
- 对于通过标准 SSH 目标连接的远端 Linux 或 macOS，Wuwei 自动建立仅服务于该终端的反向转发。系统 OpenSSH 须已信任该主机，允许非交互登录和端口转发。自定义连接方式（via）或未提供 SSH 目标的主机仍需自行提供到同一端口的连接。

- 每轮先调用 `inspect_workspace`。它返回创建终端时绑定的工作组 ID、名称、当前笔记、卡片、内容哈希、本组终端和版本。切换前台工作组不会改变绑定。
- 订阅 `wuwei://workspace`。收到更新后重新读取资源，比较 `version` 和各卡片的 `content_hash`，按需用 `read_note` 读取发生变更的正文。未订阅的客户端需主动刷新。正文以最近成功保存并完成索引的版本为准。索引失败时暂停读取。
- 置顶或最小化仍算打开。卡片关闭后立即从下一次同步的允许列表中移除。若两个组都打开同一笔记，两个组都可以读取其共享正文。终端不能通过该接口遍历反向链接、全库查询或写入。
- 普通 PowerShell 可用 `Invoke-RestMethod -Uri $env:WUWEI_CONTEXT_URL -Headers @{Authorization="Bearer $env:WUWEI_MCP_TOKEN"}` 读取当前快照。界面每 30 秒刷新一次有效期，超过两分钟未收到同步时暂停提供上下文。
- 删除工作组、取消关联、结束终端、切库或退出应用都会使原绑定失效。旧终端或外部接入的进程不会自动换凭据，请在目标工作组新开终端。此机制限制 Wuwei 发放的上下文权限，无法撤回已读信息，也不限制操作系统文件权限、手动配置的其他工具或独立的全库工作流。

## 索引运行与开发

- Linux 和 macOS 通过 fsnotify 监听库，Windows 通过 `ReadDirectoryChangesW` 递归监听。各平台都会合并事件，普通编辑按路径和内容哈希核对，目录结构变化和事件溢出触发全量核对。Linux 和 macOS 可使用 `SIGTERM` 正常关闭。
- 笔记、链接、分块和向量共用带格式版本的 SQLite 缓存。Wuwei 使用 WAL、一个写连接和最多四个读连接，每个连接的页缓存目标约为 4 MiB。启动时从 SQLite 加载有序路径、图边、标签和类型化属性到内存。扫描成功提交后才会发布更新。缓存格式更新后会从 Markdown 重建索引。如需保留向量，运行中可使用 SQLite 的在线备份接口，也可在服务正常关闭并写回 WAL 后复制缓存。
- 数据库基线见 [001_base.sql](../internal/dbsql/sql/migrations/001_base.sql)。SQLite 查询和对应的 Go 字段映射在 [internal/dbsql](../internal/dbsql) 中一同维护。关键词索引由 [graph.go](../internal/index/graph.go) 在内存中构建，[query.go](../internal/index/query.go) 负责核对命中和排序。交叉构建时使用 `CGO_ENABLED=0` 并设置目标 `GOOS` 和 `GOARCH`。
- 每个已打开的库有 4,096 个缓存槽位，供符合条件的关键词和图查询使用。复用结果时会核对查询条件、上限和索引版本。Wuwei 最多缓存 64 个查询向量，每次语义检索都会对当前分块重新排名。[实时 grep](../internal/index/grep.go) 复用文件内容前会检查大小、修改时间和元数据变更时间。无法取得变更时间时会重读文件。
- 用 `go test ./...` 运行后端测试。已安装本机模型时，设置 `WUWEI_TEST_BGE_DIR` 后运行 `go test -count=1 ./internal/semantic` 可验证真实推理。
- 用 `go test ./internal/index -run '^$' -bench '^BenchmarkQuery$' -benchmem -benchtime=600ms -count=3` 运行[检索基准](../internal/index/benchmark_test.go)。基准生成一万篇笔记，计时范围为建索引后的 `Store.Query`。两项 `Repeated` 包含缓存命中，`Unique` 轮换标识符，`Scoped` 同时切换短语和目录。耗时不含网络传输和模型推理。
- 用 `go test ./internal/index -run '^$' -bench '^BenchmarkEditAndQuery$' -benchtime=11x -benchmem` 测量五万篇笔记中单篇正文改动后的表现。基准分别报告增量同步、首次关键词查询和首次实时 grep 的平均耗时，单位为微秒。
