set windows-shell := ["cmd.exe", "/d", "/c"]

go_bin := env("GO", "go")
go := if os_family() == "windows" { "call \"" + go_bin + "\"" } else { "\"" + go_bin + "\"" }

default: setup

# Build and install the pure Go Leaf CLI.
[working-directory: 'cli']
setup:
    {{go}} install ./cmd/leaf

# Generate the Ent graph model code.
[working-directory: 'cli']
generate:
    {{go}} generate ./ent

# Run all unit and end-to-end tests.
[working-directory: 'cli']
test *args:
    {{go}} test ./... {{args}}

# Pull upstream changes, update the local SQLite index, and refresh the board.
sync *args:
    {{go}} run -C cli ./cmd/leaf sync {{args}}

# Print MCP client configuration snippets.
mcp-config:
    {{go}} run -C cli ./cmd/leaf mcp config
