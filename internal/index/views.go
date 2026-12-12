package index

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const ViewsFilename = ".leaf/views.yaml"

func ValidateViews(root string) error {
	dir, rules, err := openVault(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err := rules.readViews(dir); err != nil {
		return fmt.Errorf("%s: %w", ViewsFilename, err)
	}
	return nil
}

// ViewRule defines a reusable vault-level saved query shared in .leaf/views.yaml.
type ViewRule struct {
	Name              string         `yaml:"name" json:"name"`
	Description       string         `yaml:"description,omitempty" json:"description,omitempty"`
	Anchor            string         `yaml:"anchor,omitempty" json:"anchor,omitempty"`
	Direction         string         `yaml:"direction,omitempty" json:"direction,omitempty"`
	Relation          string         `yaml:"relation,omitempty" json:"relation,omitempty"`
	TreeScope         string         `yaml:"tree_scope,omitempty" json:"tree_scope,omitempty"`
	MaxDepth          int            `yaml:"max_depth,omitempty" json:"max_depth,omitempty"`
	Entity            string         `yaml:"entity,omitempty" json:"entity,omitempty"`
	Folder            string         `yaml:"folder,omitempty" json:"folder,omitempty"`
	Tags              []string       `yaml:"tags,omitempty" json:"tags,omitempty"`
	Where             map[string]any `yaml:"where,omitempty" json:"where,omitempty"`
	Query             string         `yaml:"q,omitempty" json:"q,omitempty"`
	IncludeSuperseded bool           `yaml:"include_superseded,omitempty" json:"include_superseded,omitempty"`
	Ancestors         bool           `yaml:"ancestors,omitempty" json:"ancestors,omitempty"`
}

// 共享视图只在读取工作区时加载。视图错误独立显示，不参与笔记校验和索引版本计算。
func (s *Schema) workspaceViews(dir *os.Root) ([]ViewRule, string) {
	views, err := s.readViews(dir)
	if err != nil {
		return []ViewRule{}, fmt.Sprintf("%s: %v", ViewsFilename, err)
	}
	return views, ""
}

func (s *Schema) readViews(dir *os.Root) ([]ViewRule, error) {
	stat, err := dir.Lstat(ViewsFilename)
	if errors.Is(err, fs.ErrNotExist) {
		return []ViewRule{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	file, err := dir.Open(ViewsFilename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var doc struct {
		Views []ViewRule `yaml:"views"`
	}
	dec := yaml.NewDecoder(file)
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && err != io.EOF {
		return nil, err
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	if doc.Views == nil {
		return []ViewRule{}, nil
	}
	if err := s.compileViews(doc.Views); err != nil {
		return nil, err
	}
	return doc.Views, nil
}

// yaml.v3 会把未加引号的日期解析为 time.Time。查询接口使用日期或带时区的时间字符串。
func viewValue(rule PropertyRule, v any) any {
	if t, ok := v.(time.Time); ok {
		if rule.Type == "date" {
			return t.Format(time.DateOnly)
		}
		return t.Format(time.RFC3339Nano)
	}
	return v
}

func (s *Schema) compileViews(views []ViewRule) error {
	seen := make(map[string]bool, len(views))
	for i := range views {
		v := &views[i]
		v.Name = strings.TrimSpace(v.Name)
		v.Description = strings.TrimSpace(v.Description)
		v.Anchor = strings.TrimPrefix(strings.TrimSpace(v.Anchor), "/")
		v.Direction = normalizeKey(v.Direction)
		v.Relation = normalizeKey(v.Relation)
		v.TreeScope = strings.TrimSpace(v.TreeScope)
		v.Entity = normalizeKey(v.Entity)
		v.Folder = strings.Trim(strings.TrimSpace(v.Folder), "/")
		v.Query = strings.TrimSpace(v.Query)
		if v.Name == "" || seen[v.Name] {
			return fmt.Errorf("empty or duplicate view name %q", v.Name)
		}
		seen[v.Name] = true
		if v.Direction != "" {
			switch v.Direction {
			case "self", "ancestors", "descendants", "siblings", "outgoing", "incoming", "neighbors":
			default:
				return fmt.Errorf("view %q: unknown direction %q", v.Name, v.Direction)
			}
		}
		if v.Folder != "" && (len(s.folders) == 0 || !validFolder(v.Folder)) {
			return fmt.Errorf("view %q: invalid or disabled folder %q", v.Name, v.Folder)
		}
		if v.MaxDepth < 0 {
			return fmt.Errorf("view %q: max_depth must be non-negative", v.Name)
		}
		if v.Entity != "" && !slices.Contains(s.entityNames, v.Entity) {
			return fmt.Errorf("view %q: unknown entity %q", v.Name, v.Entity)
		}
		for ti, tag := range v.Tags {
			v.Tags[ti] = strings.TrimPrefix(strings.TrimSpace(tag), "#")
		}
		if len(v.Where) > 0 {
			normalized := make(map[string]any, len(v.Where))
			for rawKey, cond := range v.Where {
				key := normalizeKey(rawKey)
				if !s.hasTypedProperty(key) {
					return fmt.Errorf("view %q: where references undeclared property %q", v.Name, rawKey)
				}
				if _, exists := normalized[key]; exists {
					return fmt.Errorf("view %q: duplicate where property %q", v.Name, key)
				}
				if opMap, ok := cond.(map[string]any); ok {
					cleanOps := make(map[string]any, len(opMap))
					for op, val := range opMap {
						op = normalizeKey(op)
						if _, exists := cleanOps[op]; exists {
							return fmt.Errorf("view %q: duplicate comparison %q", v.Name, op)
						}
						cleanOps[op] = viewValue(s.queryProperties[key], val)
					}
					normalized[key] = cleanOps
				} else {
					normalized[key] = viewValue(s.queryProperties[key], cond)
				}
			}
			if _, err := propertyPredicates(s.queryProperties, normalized); err != nil {
				return fmt.Errorf("view %q: %w", v.Name, err)
			}
			v.Where = normalized
		}
	}
	return nil
}
