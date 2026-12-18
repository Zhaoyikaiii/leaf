# Wuwei

Wuwei 是面向大型本地 Markdown 知识库的 AI 协同阅读与无限画布工作台。

![Wuwei 深色画布上平铺的 CS329Z 课程大纲与图文讲义](docs/images/wuwei-canvas-dark.jpg)

- **平铺阅读**　沿链接和反向链接展开笔记，按 `⌥ T` 或 `Alt+T` 在 WebGL2 画布上平铺笔记与课件。
- **Schema 约束**　用 `schema.yaml` 定义笔记类型、必填属性和关系，AI 可通过 MCP 读取规则并校验修改。
- **混合检索**　结合全文与本地语义检索，按属性、目录或关联跳数缩小范围。
- **共享视图**　在侧栏查看正在学习或待复习的讲次，AI 也能通过 MCP 运行同一份查询。

![浅色界面中的快捷视图与学习进度、掌握度和复习标记等 Schema 属性](docs/images/wuwei-schema-light.jpg)

## 快速开始

安装 Go、Node.js 24、Rust 和 `just` 后，在仓库根目录运行以下命令。

```sh
just setup
just web examples/CS329Z
```

打开 [Wuwei](http://127.0.0.1:5173/)，选择「快捷视图 → 待开始讲次」。[Stanford CS329Z 示例库](examples/CS329Z/README.md) 收录 15 篇课程笔记，11 讲的初始进度均为 0%。[`schema.yaml`](examples/CS329Z/schema.yaml) 定义学习进度属性，[`.wuwei/views.yaml`](examples/CS329Z/.wuwei/views.yaml) 提供 6 个快捷视图。

## 接入 AI（MCP）

桌面版打开「设置 → MCP」，选择客户端，即可一键复制当前知识库的接入命令或配置。

使用命令行时，在仓库根目录运行第一行构建 Wuwei，再运行对应客户端的命令。可将 `$PWD/examples/CS329Z` 换成任意本地目录的绝对路径。

```sh
CGO_ENABLED=0 go build -o bin/wuwei .
claude mcp add wuwei -- "$PWD/bin/wuwei" mcp -root "$PWD/examples/CS329Z"
codex mcp add wuwei -- "$PWD/bin/wuwei" mcp -root "$PWD/examples/CS329Z"
```

新开会话，让 AI 先调用 `describe_schema` 读取规则，再用 `query_vault` 列出几篇笔记，验证连接。详见 [MCP 配置与工具参考](docs/reference.zh-CN.md#mcp)。

[使用参考](docs/reference.zh-CN.md) · [English](README.md)

用 `just fmt` 格式化代码，`just lint` 做静态检查，`just test` 运行测试。
