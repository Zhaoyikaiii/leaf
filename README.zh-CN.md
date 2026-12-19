# Wuwei

[English](README.md) · [使用参考](docs/reference.zh-CN.md)

用 Wuwei 直接打开任意 Markdown 文件夹或 Obsidian 知识库，在无限画布上沿双链展开笔记，并排读写。

**100% 本地 Markdown，兼容 Obsidian，零锁定。** 笔记留在原文件夹，无需导入，随时可以用 Obsidian 或其他编辑器继续写作。搜索索引保存在库外，可随时从原文件重建。

## 快速开始

一条命令即可安装并启动最新桌面版（无需安装 Go、Node.js 或 Rust）：

**macOS（Homebrew，Apple 芯片）**

```sh
brew install --cask Zhaoyikaiii/wuwei/wuwei && open -a Wuwei
```

**Windows（PowerShell，x64）**

```powershell
irm https://raw.githubusercontent.com/Zhaoyikaiii/wuwei/main/scripts/install.ps1 | iex
```

**Linux（x64） / macOS 无 Homebrew（Shell）**

```sh
curl -fsSL https://raw.githubusercontent.com/Zhaoyikaiii/wuwei/main/scripts/install.sh | sh
```

也可以前往 [GitHub Releases](https://github.com/Zhaoyikaiii/wuwei/releases) 手动下载压缩包解压运行。

启动后：

1. **在欢迎页选择知识库**。点击「打开 Markdown 或 Obsidian 文件夹…」使用已有笔记，在「新建知识库」中从 4 套模板任选一套，或点击「体验 CS329Z 示例库」。
2. **按需接入 AI**。在「设置 → MCP」选择客户端，点击「一键写入配置」。若没有这个按钮，也可以[复制接入命令或配置](docs/reference.zh-CN.md#mcp)。

在示例库中选择「快捷视图 → 待开始讲次」，依次打开「Agent Architecture」和「History of Agents」。按 `⌥T`（Windows/Linux 为 `Alt+T`）即可平铺对照阅读，或在右侧卡片标题栏开启「设为标签阅读区」用顶部标签切换多篇笔记。

![Wuwei 深色画布上平铺的 CS329Z 课程大纲与图文讲义](docs/images/wuwei-canvas-dark.jpg)

## 核心功能

- **无限画布与标签阅读区**　沿链接和反向链接展开笔记，平铺对照阅读。可将任意笔记卡片[设为标签阅读区](docs/reference.zh-CN.md#标签阅读区)。例如，把大纲留在左侧，让新打开的笔记都进入右侧同一张卡片，点击顶部标签切换，或拆成独立卡片。
- **开箱即用的模板**　从[个人知识库](examples/Personal/README.md)、[项目与任务工作区](examples/Workspace/README.md)、[科研与实验](examples/research)或 [CS329Z 课程学习](examples/CS329Z/README.md)起步。已有文件夹无需配置即可打开。
- **共享视图与 Schema 约束**　在搜索中点击「[保存为共享视图](docs/reference.zh-CN.md#保存和共享)」，直接将筛选条件写入 `.wuwei/views.yaml`，无需手写 YAML。AI 可通过 MCP 运行同一查询，按 `schema.yaml` 中的规则校验修改。
- **高级工作台模式**　默认界面专注阅读、写作、搜索与 MCP。在「设置 → 外观」开启「高级工作台模式」，即可使用工作流设计器、Herdr 终端与远端机器管理。
- **一键接入 AI（MCP）**　在「设置 → MCP」为 Claude Code、Codex、Cursor 或 Claude Desktop 一键写入配置，Wuwei 会自动备份原配置。也可通过[命令行接入](docs/reference.zh-CN.md#mcp)。

![浅色界面中的快捷视图与学习进度、掌握度和复习标记等 Schema 属性](docs/images/wuwei-schema-light.jpg)

## 从源码运行与开发

安装 [go.mod](go.mod) 指定的 Go 版本、Node.js 24、Rust 和 [just](https://github.com/casey/just)。在仓库根目录运行以下命令，即可在[本地网页版](http://127.0.0.1:5173/)体验示例库。

```sh
just setup
just web examples/CS329Z
```

用 `just fmt` 格式化 Go 代码，`just lint` 做静态检查，`just test` 运行测试。桌面版开发见[构建桌面版](docs/reference.zh-CN.md#构建桌面版)。
