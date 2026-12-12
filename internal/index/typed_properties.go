package index

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// PropertyRule describes a scalar frontmatter field. Defaults are written
// by scaffolding only; reading or reindexing a note never invents a value.
type PropertyRule struct {
	Type        string    `yaml:"type" json:"type"`
	Values      []string  `yaml:"values" json:"values,omitempty"`
	Min         *float64  `yaml:"min" json:"min,omitempty"`
	Max         *float64  `yaml:"max" json:"max,omitempty"`
	DefaultNode yaml.Node `yaml:"default" json:"-"`
	Default     any       `yaml:"-" json:"-"`
}

func (s *Schema) compilePropertyMap(raw map[string]PropertyRule, owner string) (map[string]PropertyRule, error) {
	rules := make(map[string]PropertyRule, len(raw))
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		key := normalizeKey(name)
		r := raw[name]
		_, duplicate := rules[key]
		_, relation := s.relations[key]
		if key == "" || duplicate || relation || key == "entity" || key == "tags" || key == "tree_scope" {
			if owner != "" {
				return nil, fmt.Errorf("entity %q: empty, duplicate, reserved or conflicting property name %q", owner, name)
			}
			return nil, fmt.Errorf("empty, duplicate, reserved or conflicting property name %q", name)
		}
		if err := r.validate(); err != nil {
			if owner != "" {
				return nil, fmt.Errorf("entity %q property %q: %w", owner, key, err)
			}
			return nil, fmt.Errorf("property %q: %w", key, err)
		}
		if r.DefaultNode.Kind != 0 {
			v, err := r.fromYAML(&r.DefaultNode)
			if err != nil {
				if owner != "" {
					return nil, fmt.Errorf("entity %q property %q default: %w", owner, key, err)
				}
				return nil, fmt.Errorf("property %q default: %w", key, err)
			}
			r.Default = v
			r.DefaultNode = yaml.Node{}
		}
		rules[key] = r
		s.allowedKeys[key] = true
	}
	return rules, nil
}

func mergeQueryProperty(merged map[string]PropertyRule, owner, key string, rule PropertyRule) error {
	if existing, ok := merged[key]; ok {
		if existing.Type != rule.Type {
			return fmt.Errorf("%s property %q type %q conflicts with %q", owner, key, rule.Type, existing.Type)
		}
		if existing.Type == "enum" {
			union := slices.Clone(existing.Values)
			for _, v := range rule.Values {
				if !slices.Contains(union, v) {
					union = append(union, v)
				}
			}
			existing.Values = union
		}
		if existing.Min != nil && rule.Min != nil && *rule.Min < *existing.Min {
			v := *rule.Min
			existing.Min = &v
		} else if rule.Min == nil {
			existing.Min = nil
		}
		if existing.Max != nil && rule.Max != nil && *rule.Max > *existing.Max {
			v := *rule.Max
			existing.Max = &v
		} else if rule.Max == nil {
			existing.Max = nil
		}
		merged[key] = existing
		return nil
	}
	merged[key] = rule
	return nil
}

func (s *Schema) compileProperties() error {
	rules, err := s.compilePropertyMap(s.Properties, "")
	if err != nil {
		return err
	}
	s.Properties = rules

	merged := maps.Clone(rules)
	if merged == nil {
		merged = make(map[string]PropertyRule)
	}
	for i := range s.scopedProperties {
		sp := &s.scopedProperties[i]
		compiled, err := s.compilePropertyMap(sp.properties, sp.dir+"/"+schemaFilename)
		if err != nil {
			return err
		}
		sp.properties = compiled
		for key, rule := range compiled {
			if err := mergeQueryProperty(merged, sp.dir+"/"+schemaFilename, key, rule); err != nil {
				return err
			}
		}
	}
	for i := range s.Entities {
		e := &s.Entities[i]
		if len(e.Properties) == 0 {
			continue
		}
		owner := "entity " + e.Entity
		if e.ScopeDir != "" {
			owner = e.ScopeDir + "/" + schemaFilename + " entity " + e.Entity
		}
		ep, err := s.compilePropertyMap(e.Properties, owner)
		if err != nil {
			return err
		}
		e.Properties = ep
		for key, rule := range ep {
			if err := mergeQueryProperty(merged, owner, key, rule); err != nil {
				return err
			}
		}
	}
	s.queryProperties = merged
	return nil
}

func (s *Schema) hasTypedProperty(key string) bool {
	_, ok := s.queryProperties[key]
	return ok
}

func (s *Schema) propertyRule(entityRule *EntityRule, notePath, key string) (PropertyRule, bool) {
	if entityRule != nil {
		if r, ok := entityRule.Properties[key]; ok {
			return r, true
		}
	}
	for _, sp := range s.scopedProperties {
		if pathInDir(notePath, sp.dir) {
			if r, ok := sp.properties[key]; ok {
				return r, true
			}
		}
	}
	r, ok := s.Properties[key]
	return r, ok
}

func (r PropertyRule) validate() error {
	switch r.Type {
	case "integer", "number", "string", "boolean", "date", "datetime":
		if len(r.Values) != 0 {
			return fmt.Errorf("values requires type enum")
		}
	case "enum":
		if len(r.Values) == 0 {
			return fmt.Errorf("enum requires values")
		}
		seen := make(map[string]bool)
		for _, v := range r.Values {
			if strings.TrimSpace(v) == "" || seen[v] {
				return fmt.Errorf("empty or repeated enum value %q", v)
			}
			seen[v] = true
		}
	default:
		return fmt.Errorf("unsupported type %q", r.Type)
	}
	for _, bound := range []*float64{r.Min, r.Max} {
		if bound == nil {
			continue
		}
		if r.Type != "number" && r.Type != "integer" {
			return fmt.Errorf("min and max require number or integer")
		}
		if math.IsInf(*bound, 0) || math.IsNaN(*bound) || r.Type == "integer" && !safeInteger(*bound) {
			return fmt.Errorf("invalid %s bound %v", r.Type, *bound)
		}
	}
	if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
		return fmt.Errorf("min exceeds max")
	}
	return nil
}

// HTTP and MCP decode JSON numbers into float64. Preserve equality and
// ordering across both transports by rejecting unsafe integer values.
func safeInteger(v float64) bool { return math.Trunc(v) == v && math.Abs(v) < 1<<53 }

// Fixed precision permits chronological SQLite comparisons as UTF-8 strings.
const propertyInstant = "2006-01-02T15:04:05.000000000Z"

func (r PropertyRule) normalize(value any, checkBounds bool) (any, error) {
	text, isText := value.(string)
	switch r.Type {
	case "string":
		if isText {
			return text, nil
		}
	case "enum":
		if isText && slices.Contains(r.Values, text) {
			return text, nil
		}
		return nil, fmt.Errorf("expected one of %q", r.Values)
	case "boolean":
		if b, ok := value.(bool); ok {
			return b, nil
		}
	case "integer", "number":
		var n float64
		switch x := value.(type) {
		case int:
			n = float64(x)
		case int64:
			n = float64(x)
		case uint64:
			n = float64(x)
		case float64:
			n = x
		default:
			return nil, fmt.Errorf("expected %s", r.Type)
		}
		if math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, fmt.Errorf("expected finite %s", r.Type)
		}
		if r.Type == "integer" && !safeInteger(n) {
			return nil, fmt.Errorf("expected integer with absolute value below 2^53")
		}
		if checkBounds {
			if r.Min != nil && n < *r.Min {
				return nil, fmt.Errorf("minimum is %g", *r.Min)
			}
			if r.Max != nil && n > *r.Max {
				return nil, fmt.Errorf("maximum is %g", *r.Max)
			}
		}
		if r.Type == "integer" {
			return int64(n), nil
		}
		return n, nil
	case "date":
		if _, err := time.Parse(time.DateOnly, text); err == nil {
			return text, nil
		}
		return nil, fmt.Errorf("expected date YYYY-MM-DD")
	case "datetime":
		t, err := time.Parse(time.RFC3339Nano, text)
		if err != nil || t.UTC().Year() < 0 || t.UTC().Year() > 9999 {
			return nil, fmt.Errorf("expected RFC3339 datetime with time zone")
		}
		return t.UTC().Format(propertyInstant), nil
	}
	return nil, fmt.Errorf("expected %s", r.Type)
}

func (r PropertyRule) fromYAML(node *yaml.Node) (any, error) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return nil, fmt.Errorf("expected a scalar %s in frontmatter", r.Type)
	}
	if node.ShortTag() == "!!timestamp" && (r.Type == "date" || r.Type == "datetime") {
		return r.normalize(node.Value, true)
	}
	var v any
	if err := node.Decode(&v); err != nil {
		return nil, err
	}
	return r.normalize(v, true)
}

// CLI and MCP scaffold arguments are strings. Emit actual YAML scalars
// for typed properties and leave invalid input for the usual lint report.
func (r PropertyRule) scaffoldValue(text string) any {
	switch r.Type {
	case "integer":
		if v, err := strconv.ParseInt(text, 10, 64); err == nil {
			return v
		}
	case "number":
		if v, err := strconv.ParseFloat(text, 64); err == nil {
			return v
		}
	case "boolean":
		if text == "true" || text == "false" {
			return text == "true"
		}
	}
	return text
}

func (r PropertyRule) example() string {
	if r.Default != nil {
		return fmt.Sprint(r.Default)
	}
	switch r.Type {
	case "enum":
		return r.Values[0]
	case "number", "integer":
		if bound := cmp.Or(r.Min, r.Max); bound != nil {
			return strconv.FormatFloat(*bound, 'f', -1, 64)
		}
		return "0"
	case "boolean":
		return "true"
	case "date":
		return "2026-01-01"
	case "datetime":
		return "2026-01-01T00:00:00Z"
	default:
		return "example"
	}
}

func formatPropertySpec(k string, r PropertyRule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s", k, r.Type)
	if len(r.Values) > 0 {
		fmt.Fprintf(&b, " %q", r.Values)
	}
	if r.Min != nil {
		fmt.Fprintf(&b, " min=%g", *r.Min)
	}
	if r.Max != nil {
		fmt.Fprintf(&b, " max=%g", *r.Max)
	}
	if r.Default != nil {
		fmt.Fprintf(&b, " default=%v", r.Default)
	}
	return b.String()
}

func (s *Schema) writeProperties(out *strings.Builder) {
	if len(s.Properties) == 0 {
		return
	}
	out.WriteString("Typed frontmatter keys support query where filters (scalar equality, eq, ne, and gt/gte/lt/lte for numbers and dates). Defaults apply only to scaffolded notes.\n")
	for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
		fmt.Fprintf(out, "- %s\n", formatPropertySpec(k, s.Properties[k]))
	}
}
