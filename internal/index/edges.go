package index

import (
	"database/sql"
	"encoding/json"
)

const (
	relationLinksTo    = "links_to"
	relationParent     = "parent"
	relationSupersedes = "supersedes"
)

// EdgeFilter matches canonical relation names and schema hierarchy rule names.
// Each include list is optional. Exclusions take precedence.
type EdgeFilter struct {
	IncludeRelations   []string `json:"include_relations,omitempty" jsonschema:"Only use these canonical relation names"`
	ExcludeRelations   []string `json:"exclude_relations,omitempty" jsonschema:"Skip these canonical relation names"`
	IncludeHierarchies []string `json:"include_hierarchies,omitempty" jsonschema:"Only use these schema hierarchy rule names"`
	ExcludeHierarchies []string `json:"exclude_hierarchies,omitempty" jsonschema:"Skip these schema hierarchy rule names"`
	IsHierarchy        *bool    `json:"is_hierarchy,omitempty" jsonschema:"Filter by whether an edge defines a hierarchy"`
}

func (f EdgeFilter) active() bool {
	return len(f.IncludeRelations)+len(f.ExcludeRelations)+len(f.IncludeHierarchies)+len(f.ExcludeHierarchies) > 0 || f.IsHierarchy != nil
}

type edgeMatch func(edgeKind) bool

func (m edgeMatch) allows(kind edgeKind) bool {
	return m == nil || m(kind)
}

func (m edgeMatch) inTree(scope string) edgeMatch {
	if scope == "" {
		return m
	}
	return func(kind edgeKind) bool {
		return kind.scope == scope && m.allows(kind)
	}
}

func (f EdgeFilter) matcher() edgeMatch {
	if !f.active() {
		return nil
	}
	set := func(names []string) map[string]bool {
		out := make(map[string]bool, len(names))
		for _, name := range names {
			out[name] = true
		}
		return out
	}
	relations, excludedRelations := set(f.IncludeRelations), set(f.ExcludeRelations)
	hierarchies, excludedHierarchies := set(f.IncludeHierarchies), set(f.ExcludeHierarchies)
	return func(kind edgeKind) bool {
		return (f.IsHierarchy == nil || kind.isHierarchy == *f.IsHierarchy) &&
			(len(relations) == 0 || relations[kind.relation]) && !excludedRelations[kind.relation] &&
			(len(hierarchies) == 0 || hierarchies[kind.hierarchy]) && !excludedHierarchies[kind.hierarchy]
	}
}

func (f EdgeFilter) sqlArg() (sql.NullString, error) {
	if !f.active() {
		return sql.NullString{}, nil
	}
	raw, err := json.Marshal(f)
	return sql.NullString{String: string(raw), Valid: err == nil}, err
}
