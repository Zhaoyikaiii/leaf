package index

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"

	"gopkg.in/yaml.v3"
	"leaf.local/app/internal/workflow"
)

const WorkflowsFilename = ".leaf/workflows.yaml"

type WorkflowView struct {
	MaxDepth    int                       `json:"max_depth,omitempty"`
	Workflows   []workflow.WorkflowRule   `json:"workflows"`
	YAML        string                    `json:"yaml"`
	ContentHash string                    `json:"content_hash"`
	Error       string                    `json:"error,omitempty"`
	Recent      []workflow.WorkflowRecord `json:"recent"`
}

type WorkflowSave struct {
	Root         string                  `json:"root,omitempty"`
	ExpectedHash string                  `json:"expected_hash,omitempty"`
	YAML         string                  `json:"yaml,omitempty"`
	MaxDepth     int                     `json:"max_depth,omitempty"`
	Workflows    []workflow.WorkflowRule `json:"workflows,omitempty"`
}

type WorkflowSimulation struct {
	Root       string            `json:"root,omitempty"`
	YAML       string            `json:"yaml,omitempty"`
	Path       string            `json:"path,omitempty"`
	Entity     string            `json:"entity,omitempty"`
	Type       string            `json:"type,omitempty"`
	Field      string            `json:"field,omitempty"`
	From       string            `json:"from,omitempty"`
	To         string            `json:"to,omitempty"`
	Properties map[string]string `json:"properties,omitempty"`
}

func readWorkflowFile(dir *os.Root) ([]byte, error) {
	info, err := dir.Lstat(WorkflowsFilename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("%s must be a regular file up to 1 MiB", WorkflowsFilename)
	}
	return dir.ReadFile(WorkflowsFilename)
}

func (s *Schema) parseWorkflows(raw []byte) (workflow.WorkflowConfig, error) {
	var c workflow.WorkflowConfig
	if len(raw) == 0 {
		return workflow.WorkflowConfig{Workflows: []workflow.WorkflowRule{}}, nil
	}
	if err := decodeSingleYAML(WorkflowsFilename, raw, &c); err != nil {
		return c, err
	}
	if c.Workflows == nil {
		return c, errors.New("expected a workflows list")
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	for _, r := range c.Workflows {
		if err := s.validateWorkflow(r); err != nil {
			return c, fmt.Errorf("workflow %q: %w", r.ID, err)
		}
	}
	return c, nil
}

func (s *Schema) workflowField(entity, key string, values ...string) error {
	_, isRel := s.relations[key]
	if isRel || key == "kind" || !fieldName.MatchString(key) || normalizeKey(key) != key || !s.allowedKeys[key] {
		return fmt.Errorf("unknown property %q", key)
	}
	// A rule may span multiple local schemas. Check against all applicable
	// definitions here and against the specific note again on write.
	var defs []PropertyRule
	useGlobal := entity == ""
	for _, e := range s.Entities {
		if entity != "" && e.Entity != entity {
			continue
		}
		if p, ok := e.Properties[key]; ok {
			defs = append(defs, p)
		} else {
			useGlobal = true
		}
	}
	if p, ok := s.Properties[key]; ok && (useGlobal || len(defs) == 0) {
		defs = append(defs, p)
	}
	for _, scope := range s.scopedProperties {
		if p, ok := scope.Properties[key]; ok {
			defs = append(defs, p)
		}
	}
	for _, v := range values {
		if v != "" && len(defs) > 0 && !slices.ContainsFunc(defs, func(p PropertyRule) bool {
			_, err := p.normalize(p.scaffoldValue(v), true)
			return err == nil
		}) {
			if entity != "" {
				key = entity + "." + key
			}
			return fmt.Errorf("invalid %s value %q", key, v)
		}
	}
	return nil
}

func (s *Schema) validateWorkflow(r workflow.WorkflowRule) error {
	t := r.Trigger
	if !slices.Contains(s.entityNames, t.Entity) {
		return fmt.Errorf("unknown trigger entity %q", t.Entity)
	}
	if t.Type != "created" {
		if err := s.workflowField(t.Entity, cmp.Or(t.Field, "status"), t.From, t.To); err != nil {
			return err
		}
	}
	if g := r.Guard; g != nil {
		entity := g.Entity
		if g.Type != "all_related" {
			entity = cmp.Or(entity, t.Entity)
		}
		if g.Type == "property" && entity != t.Entity {
			return fmt.Errorf("property guard must check the trigger entity")
		}
		if entity != "" && !slices.Contains(s.entityNames, entity) {
			return fmt.Errorf("unknown guard entity %q", entity)
		}
		if g.Relation != "" {
			rel, ok := s.relations[g.Relation]
			if !ok || !allowsEntity(rel.From, t.Entity) || (g.Type == "all_siblings" && !allowsEntity(rel.From, entity)) || (g.Type == "all_related" && entity != "" && !allowsEntity(rel.To, entity)) {
				return fmt.Errorf("invalid guard relation %q", g.Relation)
			}
		}
		if err := s.workflowField(entity, cmp.Or(g.Field, "status"), g.Value); err != nil {
			return err
		}
	}
	for _, a := range r.Actions {
		target := t.Entity
		if a.Via != "" {
			rel, ok := s.relations[a.Via]
			target = a.TargetEntity
			if target == "" && len(rel.To) == 1 {
				target = rel.To[0]
			}
			if !ok || !allowsEntity(rel.From, t.Entity) || (target != "" && (!slices.Contains(s.entityNames, target) || !allowsEntity(rel.To, target))) {
				return fmt.Errorf("invalid target via %q", a.Via)
			}
		}
		switch a.Type {
		case "scaffold":
			rel, ok := s.relations[a.Relation]
			if !ok || !slices.Contains(s.entityNames, a.Entity) || !allowsEntity(rel.From, a.Entity) || (target != "" && !allowsEntity(rel.To, target)) {
				return fmt.Errorf("invalid scaffold entity or relation %q → %q", a.Entity, a.Relation)
			}
			if a.Folder != "" && (!validEntry(a.Folder) || s.IsIgnored(a.Folder+"/note.md")) {
				return fmt.Errorf("invalid folder %q", a.Folder)
			}
			for key, v := range a.Properties {
				if err := s.workflowField(a.Entity, key, v); err != nil {
					return err
				}
			}
		case "set_property":
			if err := s.workflowField(target, a.Field, a.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) Workflows(root string) (WorkflowView, error) {
	return withVault(root, func(dir *os.Root, rules *Schema) (WorkflowView, error) {
		raw, err := readWorkflowFile(dir)
		config, parseErr := rules.parseWorkflows(raw)
		view := WorkflowView{MaxDepth: config.MaxDepth, Workflows: config.Workflows, YAML: string(raw), ContentHash: digest(raw), Recent: s.activity.recent()}
		if err = cmp.Or(err, parseErr); err != nil {
			view.Error = err.Error()
			// Preserve the source for repair even if the partially decoded
			// document contains non-JSON values such as a NaN coordinate.
			view.Workflows = []workflow.WorkflowRule{}
		}
		return view, nil
	})
}

func (s *Store) SaveWorkflows(root string, req WorkflowSave) (WorkflowView, error) {
	if req.Root != "" && req.Root != root {
		return WorkflowView{}, ErrInvalidEdit
	}
	raw := []byte(req.YAML)
	if req.YAML == "" {
		if req.Workflows == nil {
			return WorkflowView{}, fmt.Errorf("%w: supply yaml or workflows", ErrInvalidEdit)
		}
		var err error
		cfg := workflow.WorkflowConfig{MaxDepth: req.MaxDepth, Workflows: req.Workflows}
		if err := cfg.Validate(); err != nil {
			return WorkflowView{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
		}
		raw, err = yaml.Marshal(cfg)
		if err != nil {
			return WorkflowView{}, err
		}
	} else if req.Workflows != nil || req.MaxDepth != 0 {
		return WorkflowView{}, fmt.Errorf("%w: supply only one workflow format", ErrInvalidEdit)
	}
	s.activity.saveMu.Lock()
	defer s.activity.saveMu.Unlock()
	dir, rules, err := openVault(root)
	if err != nil {
		return WorkflowView{}, err
	}
	defer dir.Close()
	if len(raw) > 1<<20 {
		return WorkflowView{}, fmt.Errorf("%w: workflows exceed 1 MiB", ErrInvalidEdit)
	}
	if _, err := rules.parseWorkflows(raw); err != nil {
		return WorkflowView{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
	}
	current, err := readWorkflowFile(dir)
	if err != nil {
		return WorkflowView{}, err
	}
	if req.ExpectedHash != "" && req.ExpectedHash != digest(current) {
		return WorkflowView{}, &HashConflict{Path: WorkflowsFilename, ContentHash: digest(current)}
	}
	if err := dir.MkdirAll(".leaf", 0755); err != nil {
		return WorkflowView{}, err
	}
	tmp, err := stageNote(dir, WorkflowsFilename, string(raw), 0644)
	if err != nil {
		return WorkflowView{}, err
	}
	defer dir.Remove(tmp)
	if err := dir.Rename(tmp, WorkflowsFilename); err != nil {
		return WorkflowView{}, err
	}
	return s.Workflows(root)
}

func (s *Store) SimulateWorkflow(ctx context.Context, root string, req WorkflowSimulation) (workflow.WorkflowPlan, error) {
	if req.Root != "" && req.Root != root {
		return workflow.WorkflowPlan{}, ErrInvalidEdit
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (workflow.WorkflowPlan, error) {
		var empty workflow.WorkflowPlan
		raw := []byte(req.YAML)
		if len(raw) > 1<<20 {
			return empty, fmt.Errorf("%w: workflows exceed 1 MiB", ErrInvalidEdit)
		}
		if req.YAML == "" {
			var err error
			if raw, err = readWorkflowFile(dir); err != nil {
				return empty, err
			}
		}
		cfg, err := rules.parseWorkflows(raw)
		if err != nil {
			return empty, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
		}
		snap, err := s.ensureFresh(ctx)
		if err != nil {
			return empty, err
		}
		graph := &workflowGraph{snap: snap, rules: rules}
		n, found := graph.Lookup(req.Path)
		if !found {
			if req.Entity == "" || (req.Path != "" && validateNotePath(req.Path) != nil) {
				return empty, fmt.Errorf("%w: supply a known path or an entity", ErrInvalidEdit)
			}
			name := cmp.Or(req.Path, "Example.md")
			n = workflow.State{Path: name, Title: stem(path.Base(name)), Entity: req.Entity, Properties: map[string]string{}}
		}
		if (req.Entity != "" && req.Entity != n.Entity) || !slices.Contains(rules.entityNames, n.Entity) || !slices.Contains([]string{"", "transition", "created"}, req.Type) {
			return empty, fmt.Errorf("%w: invalid simulation entity or type", ErrInvalidEdit)
		}
		field := cmp.Or(req.Field, "status")
		e := workflow.EntityChange{State: n, Created: req.Type == "created", Previous: maps.Clone(n.Properties)}
		maps.Copy(e.Properties, req.Properties)
		if req.From != "" {
			e.Previous[field] = req.From
		}
		if req.To != "" {
			e.Properties[field] = req.To
		}
		if !e.Created {
			if !found && req.To == "" && req.Properties[field] == "" {
				return empty, fmt.Errorf("%w: missing transition destination", ErrInvalidEdit)
			}
			if err := rules.workflowField(n.Entity, field, req.From, req.To); err != nil {
				return empty, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
			}
		}
		graph.mock = &e.State
		return workflow.Run(ctx, cfg, e, graph, nil), nil
	})
}
