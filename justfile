set windows-shell := ["cmd.exe", "/d", "/c"]

default: build

build:
    go build -o bin/leaf{{ if os_family() == "windows" { ".exe" } else { "" } }} .

test:
    go test ./...
    npm --prefix viewer test

generate:
    go generate ./internal/dbsql

desktop:
    mygo build -skip-dmg
