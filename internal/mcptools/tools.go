package mcptools

import "strings"

const Server = "leaf"

var (
	read  = [...]string{"describe_schema", "query_vault", "pack_context", "diagnose_vault", "read_note", "inspect_graph", "lint_vault", "inspect_workspace"}
	write = [...]string{"create_note", "scaffold_note", "create_related_note", "edit_note", "batch_edit", "move_note", "archive_note", "manage_workspace_group"}
)

func Names() []string { return append(read[:len(read):len(read)], write[:]...) }
func Summary() string { return strings.Join(Names(), ", ") }
func Classify(name string) (known, readOnly bool) {
	for _, t := range read {
		if t == name {
			return true, true
		}
	}
	for _, t := range write {
		if t == name {
			return true, false
		}
	}
	return false, false
}
