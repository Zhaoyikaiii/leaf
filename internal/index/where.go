package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"leaf.local/app/internal/dbsql"
)

type propertyPredicate struct {
	Key   string `json:"key"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

func propertyPredicates(rules map[string]PropertyRule, where map[string]any) ([]propertyPredicate, error) {
	var filters []propertyPredicate
	seen := make(map[string]bool)
	for _, field := range slices.Sorted(maps.Keys(where)) {
		key := normalizeKey(field)
		rule, ok := rules[key]
		if !ok {
			return nil, invalid("where: undeclared property %q", field)
		}
		if seen[key] {
			return nil, invalid("where: duplicate property %q", field)
		}
		seen[key] = true
		comparisons, ok := where[field].(map[string]any)
		if !ok {
			comparisons = map[string]any{"eq": where[field]}
		}
		if len(comparisons) == 0 {
			return nil, invalid("where.%s requires a value or comparison", key)
		}
		for _, op := range slices.Sorted(maps.Keys(comparisons)) {
			switch op {
			case "eq", "ne":
			case "lt", "lte", "gt", "gte":
				switch rule.Type {
				case "integer", "number", "date", "datetime":
				default:
					return nil, invalid("where.%s: %s is not ordered", key, rule.Type)
				}
			default:
				return nil, invalid("where.%s: unknown comparison %q", key, op)
			}
			operand, err := rule.normalize(comparisons[op], false)
			if err != nil {
				return nil, invalid("where.%s.%s: %v", key, op, err)
			}
			filters = append(filters, propertyPredicate{key, op, operand})
		}
	}
	return filters, nil
}

// Validate against the same committed schema as the indexed values. An
// unaccepted disk edit must not change the meaning of a running query.
func (s *Store) propertyPaths(ctx context.Context, where map[string]any) (map[string]bool, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	schema, err := q.PropertySchema(ctx)
	if err != nil {
		return nil, err
	}
	var rules map[string]PropertyRule
	if err := json.Unmarshal([]byte(schema), &rules); err != nil {
		return nil, err
	}
	filters, err := propertyPredicates(rules, where)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(filters)
	if err != nil {
		return nil, err
	}
	paths, err := q.PathsWithProperties(ctx, string(raw))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	matches := make(map[string]bool, len(paths))
	for _, p := range paths {
		matches[p] = true
	}
	return matches, nil
}
