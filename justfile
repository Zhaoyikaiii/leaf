set windows-shell := ["cmd.exe", "/d", "/c"]

goarch := if arch() == "aarch64" { "arm64" } else if arch() == "x86_64" { "amd64" } else { arch() }

default: build

_ensure-hooks:
    @node scripts/ensure-hooks.cjs

# Install dependencies, the MyGo CLI and Rust lint components, and enable Git hooks.
setup: _ensure-hooks
    go mod download
    go install github.com/egoist/mygo/cmd/mygo@{{`go list -m -f "{{.Version}}" github.com/egoist/mygo`}}
    npm --prefix viewer ci
    cargo fetch --manifest-path hostd/Cargo.toml
    @node -e "const {execFileSync}=require('node:child_process'); try { execFileSync('rustup',['component','add','rustfmt','clippy'],{stdio:'inherit'}) } catch { console.warn('setup: rustup not found; ensure rustfmt and clippy are installed') }"

build: _ensure-hooks
    go build -o bin/wuwei{{ if os_family() == "windows" { ".exe" } else { "" } }} .

# Start the API and web viewer, optionally opening a vault.
web vault="": build
    npm --prefix viewer start -- "{{vault}}"

build-viewer:
    npm --prefix viewer run build

preview: build-viewer
    npm --prefix viewer run preview

# Include files moved in the working tree before their renames are staged.
fmt: (_gofmt "-w")

[positional-arguments]
[script("node")]
_gofmt mode:
    const {execFileSync} = require('node:child_process')
    const {existsSync} = require('node:fs')
    const files = execFileSync('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard', '--', '*.go'], {encoding: 'utf8'}).split('\0').filter(existsSync)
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

test-viewer:
    npm --prefix viewer test

fmt-rust:
    cargo fmt --manifest-path hostd/Cargo.toml --all

lint-rust:
    cargo fmt --manifest-path hostd/Cargo.toml --all -- --check
    cargo clippy --manifest-path hostd/Cargo.toml --no-default-features --all-targets -- -D warnings

lint: _ensure-hooks lint-go lint-viewer lint-rust

# Run the same staged checks as git commit.
pre-commit:
    @node scripts/pre-commit.cjs

test: _ensure-hooks
    go test ./...
    npm --prefix viewer test
    cargo test --manifest-path hostd/Cargo.toml --no-default-features
    node --test scripts/hooks.test.mjs

generate:
    go generate ./internal/dbsql

proto:
    cd proto && buf lint && buf generate

build-hostd:
    cargo build --manifest-path hostd/Cargo.toml --bin wuwei-hostd

build-hostd-release:
    cargo build --release --manifest-path hostd/Cargo.toml --bin wuwei-hostd

[windows]
build-hostd-linux:
    powershell.exe -NoProfile -Command "$zig = if ($env:ZIG) { $env:ZIG } elseif (Test-Path \"$env:LOCALAPPDATA\\wuwei-tools\\zig-x86_64-windows-0.16.0\\zig.exe\") { \"$env:LOCALAPPDATA\\wuwei-tools\\zig-x86_64-windows-0.16.0\\zig.exe\" } else { 'zig' }; $env:ZIG = $zig; $env:CRATE_CC_NO_DEFAULTS = '1'; $cc = (Resolve-Path scripts/zig-cc-linux-musl.cmd).Path; $ar = (Resolve-Path scripts/zig-ar-linux-musl.cmd).Path; $env:CC_x86_64_unknown_linux_musl = $cc; $env:AR_x86_64_unknown_linux_musl = $ar; $env:CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER = $cc; $env:CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_RUSTFLAGS = '-C link-self-contained=no'; cargo build --release --manifest-path hostd/Cargo.toml --target x86_64-unknown-linux-musl --bin wuwei-hostd; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; New-Item -ItemType Directory -Force bin/hostd-dist | Out-Null; Copy-Item -Force hostd/target/x86_64-unknown-linux-musl/release/wuwei-hostd bin/hostd-dist/wuwei-hostd-linux-x86_64"

[unix]
build-hostd-linux:
    cargo build --release --manifest-path hostd/Cargo.toml --target x86_64-unknown-linux-musl --bin wuwei-hostd
    mkdir -p bin/hostd-dist
    cp hostd/target/x86_64-unknown-linux-musl/release/wuwei-hostd bin/hostd-dist/wuwei-hostd-linux-x86_64

test-hostd:
    cargo test --manifest-path hostd/Cargo.toml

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
    open build/darwin-{{goarch}}/Wuwei.app{{ if args != "" { " --args " + args } else { "" } }}

[windows]
run *args: desktop
    start "" "build\windows-{{goarch}}\Wuwei.exe" {{args}}

[linux]
run *args: desktop
    ./build/linux-{{goarch}}/wuwei {{args}}

# MyGo dev serves viewer/dist-desktop from disk without running buildCommand.
dev:
    npm --prefix viewer run build:desktop
    mygo dev
