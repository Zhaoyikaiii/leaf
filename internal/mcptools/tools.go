// Package mcptools defines the tools registered by the Leaf stdio server.
// Unknown tools must never be eligible for automatic permission grants.
package mcptools

import "strings"

const Server = "leaf"

var read = [...]string{"describe_schema", "query_vault", "pack_context", "diagnose_vault", "read_note", "inspect_graph", "lint_vault"}
var write = [...]string{"create_note", "scaffold_note", "create_related_note", "edit_note", "move_note", "archive_note"}

func Names() []string {
	return append(read[:len(read):len(read)], write[:]...)
}

func Summary() string { return strings.Join(Names(), ", ") }

func Classify(name string) (known, readOnly bool) {
	for _, tool := range read {
		if tool == name {
			return true, true
		}
	}
	for _, tool := range write {
		if tool == name {
			return true, false
		}
	}
	return false, false
}
