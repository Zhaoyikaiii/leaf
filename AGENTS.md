# Leaf backend

Leaf indexes a caller-selected Markdown directory. Treat Markdown files as source data and keep generated SQLite files in a separate cache. Use the module at the repository root for builds and tests.

The schema is in `ent/schema`. Regenerate it with `go generate ./ent` after schema changes. Run `go test ./...` before shipping. The HTTP contract and local model configuration are in `README.md`. The browser client is maintained separately in leaf-viewer.
