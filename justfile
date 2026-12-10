set windows-shell := ["cmd.exe", "/d", "/c"]

go_bin := env("GO", "go")
go := if os_family() == "windows" { "call \"" + go_bin + "\"" } else { "\"" + go_bin + "\"" }

default: setup

# 构建并安装 leaf 命令行工具（纯 Go，无需 CGO）
[working-directory: 'cli']
setup:
    {{go}} install ./cmd/leaf

# 仅生成 Ent 图模型代码
[working-directory: 'cli']
generate:
    {{go}} generate ./ent

# 运行全部单元测试与端到端测试
[working-directory: 'cli']
test *args:
    {{go}} test ./... {{args}}

# 拉取上游更新、增量同步本机 SQLite 索引并刷新看板
sync *args:
    {{go}} run -C cli ./cmd/leaf sync {{args}}

# 输出可直接粘贴的 MCP 客户端配置
mcp-config:
    {{go}} run -C cli ./cmd/leaf mcp config
