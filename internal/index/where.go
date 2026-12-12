package index

import (
	"cmp"
	"maps"
	"slices"
)

type propertyPredicate struct {
	key, op string
	value   any
}

func (p propertyPredicate) matches(properties map[string]any) bool {
	v, ok := properties[p.key]
	if !ok {
		return false // Missing keys also fail ne.
	}
	switch p.op {
	case "eq":
		return v == p.value
	case "ne":
		return v != p.value
	}
	// Ordered rules normalize dates to fixed-width UTC strings.
	var d int
	switch x := v.(type) {
	case float64:
		d = cmp.Compare(x, p.value.(float64))
	case string:
		d = cmp.Compare(x, p.value.(string))
	default:
		return false
	}
	return d < 0 && (p.op == "lt" || p.op == "lte") ||
		d > 0 && (p.op == "gt" || p.op == "gte") ||
		d == 0 && (p.op == "gte" || p.op == "lte")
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
			// JSON stores numeric values as float64. Schema validation
			// restricts integers to the exactly representable range.
			if n, ok := operand.(int64); ok {
				operand = float64(n)
			}
			filters = append(filters, propertyPredicate{key, op, operand})
		}
	}
	return filters, nil
}
