set windows-shell := ["cmd.exe", "/d", "/c"]

goarch := if arch() == "aarch64" { "arm64" } else if arch() == "x86_64" { "amd64" } else { arch() }

default: build

# Install dependencies and enable this clone's Git hooks.
setup:
    go mod download
    npm --prefix viewer ci
    git config --local core.hooksPath .githooks

build:
    go build -o bin/leaf{{ if os_family() == "windows" { ".exe" } else { "" } }} .

# Start the API and web viewer, optionally opening a vault.
web vault="": build
    npm --prefix viewer start -- "{{vault}}"

build-viewer:
    npm --prefix viewer run build

preview: build-viewer
    npm --prefix viewer run preview

# Format tracked Go files without touching vendored frontend dependencies.
fmt: (_gofmt "-w")

[positional-arguments]
[script("node")]
_gofmt mode:
    const {execFileSync} = require('node:child_process')
    const files = execFileSync('git', ['ls-files', '-z', '--', '*.go'], {encoding: 'utf8'}).split('\0').filter(Boolean)
    if (!files.length) process.exit(0)
    const pending = execFileSync('gofmt', [process.argv[2], ...files], {encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit']})
    if (pending) {
      console.error(pending + 'Run just fmt to format these files.')
      process.exitCode = 1
    }

lint-go: (_gofmt "-l")
    go vet ./...

lint-viewer:
    npm --prefix viewer run lint

lint: lint-go lint-viewer

# Run the same staged checks as git commit.
pre-commit:
    @node scripts/pre-commit.cjs

test:
    go test ./...
    npm --prefix viewer test

generate:
    go generate ./internal/dbsql

[macos]
desktop:
    mygo build -skip-dmg

[windows]
desktop:
    mygo build -skip-installer

[linux]
desktop:
    mygo build

[macos]
run *args: desktop
    open build/darwin-{{goarch}}/Leaf.app{{ if args != "" { " --args " + args } else { "" } }}

[windows]
run *args: desktop
    start "" "build\windows-{{goarch}}\Leaf.exe" {{args}}

[linux]
run *args: desktop
    ./build/linux-{{goarch}}/leaf {{args}}

dev:
    mygo dev
