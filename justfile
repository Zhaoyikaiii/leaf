set windows-shell := ["cmd.exe", "/d", "/c"]

goarch := if arch() == "aarch64" { "arm64" } else if arch() == "x86_64" { "amd64" } else { arch() }

default: build

build:
    go build -o bin/leaf{{ if os_family() == "windows" { ".exe" } else { "" } }} .

lint:
    npm --prefix viewer run lint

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
