package index

import (
	"context"
	"maps"
	"os"
	"slices"
)

func Doctor(ctx context.Context, root string) ([]LintIssue, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return nil, err
	}
	notes, err := readVaultNotes(ctx, dir, rules)
	if err != nil {
		return nil, err
	}
	idx := noteDestinations(notes)
	connected := make(map[string]bool)
	for _, p := range notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, link := range p.note.Links {
			source, target, status := resolveDeclaration(idx, link)
			if status == "resolved" && source != "" && source != target {
				connected[source], connected[target] = true, true
			}
		}
	}
	var issues []LintIssue
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		if !connected[name] {
			issues = append(issues, LintIssue{Path: name, Line: 1, Warning: true, Code: "isolated", Message: "isolated note. Review whether it needs a link or can be archived."})
		}
	}
	return issues, ctx.Err()
}
