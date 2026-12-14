package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"leaf.local/app/internal/workflow"
)

type workflowGraph struct {
	rules *Schema
	snap  *graphSnap
	mock  *workflow.State
}

func (g workflowGraph) Lookup(name string) (workflow.State, bool) {
	if g.mock != nil && g.mock.Path == name {
		return *g.mock, true
	}
	id, ok := g.snap.pathToID[name]
	if !ok {
		return workflow.State{}, false
	}
	d := &g.snap.docs[id]
	n := workflow.State{Path: name, Title: d.Title, Entity: d.Entity, Properties: map[string]string{}, Relations: map[string][]string{}}
	// Include untyped scalar keys as well as the schema's typed properties.
	p, _ := g.rules.parseFrontmatter(name, d.content, nil)
	for _, f := range p.fields {
		if f.value.Kind == yaml.ScalarNode {
			n.Properties[normalizeKey(f.key)] = f.value.Value
		}
	}
	for k, v := range d.properties {
		n.Properties[k] = fmt.Sprint(v)
	}
	for _, edge := range g.snap.out[name] {
		rel := edge.kind.Value().relation
		if !slices.Contains(n.Relations[rel], edge.target) {
			n.Relations[rel] = append(n.Relations[rel], edge.target)
		}
	}
	return n, true
}

func (g workflowGraph) Incoming(target, relation string) []string {
	var paths []string
	for _, edge := range g.snap.in[target] {
		if edge.kind.Value().relation == relation {
			paths = append(paths, edge.target)
		}
	}
	return paths
}

type workflowBatch struct {
	config workflow.WorkflowConfig
	graph  workflowGraph
	events []workflow.EntityChange
}

func (b *workflowBatch) load(p *scanPlan) {
	if b.graph.rules != nil && b.graph.rules.digest == p.schemaHash {
		return
	}
	b.graph.rules = p.rules
	b.config = workflow.WorkflowConfig{}
	// A broken optional file disables execution, never reconciliation.
	if raw, err := readWorkflowFile(p.dir); err == nil && len(raw) > 0 {
		if cfg, err := p.rules.parseWorkflows(raw); err == nil {
			b.config = cfg
		}
	}
}

func (b *workflowBatch) committed(p *scanPlan, before, after *graphSnap, paths []string) {
	if len(b.config.Workflows) == 0 || p.baseline.Root == "" || before.revision != p.baseline.GraphRevision {
		return
	}
	prior := workflowGraph{rules: p.rules, snap: before}
	b.graph.snap = after
	for _, name := range paths {
		ch := p.changes[name]
		if ch.hash == "" || ch.hash == ch.previous {
			continue
		}
		current, ok := b.graph.Lookup(name)
		if !ok {
			continue
		}
		old, exists := prior.Lookup(name)
		if exists && maps.Equal(old.Properties, current.Properties) {
			continue
		}
		b.events = append(b.events, workflow.EntityChange{State: current, Created: !exists, Previous: old.Properties})
	}
}

// Each Run supplies one complete trace, including all descendant events.
type workflowTrace struct {
	revision   int64
	path, hash string
	records    []workflow.WorkflowRecord
}

type workflowActivity struct {
	saveMu, mu sync.Mutex
	traces     []workflowTrace
}

func (a *workflowActivity) add(revision int64, name, hash string, records []workflow.WorkflowRecord) {
	const maxTraces = 50
	a.mu.Lock()
	defer a.mu.Unlock()
	a.traces = append(a.traces, workflowTrace{revision, name, hash, records})
	if len(a.traces) > maxTraces {
		a.traces = slices.Delete(a.traces, 0, len(a.traces)-maxTraces)
	}
}

func (a *workflowActivity) recent() []workflow.WorkflowRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	var total int
	for _, trace := range a.traces {
		total += len(trace.records)
	}
	out := make([]workflow.WorkflowRecord, 0, total)
	for _, trace := range a.traces {
		out = append(out, trace.records...)
	}
	return out
}

// WorkflowResults associates a response only with its own committed revision,
// including any descendants of that cause.
func (s *Store) WorkflowResults(after int64, name, hash string) []workflow.WorkflowRecord {
	a := &s.activity
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, trace := range slices.Backward(a.traces) {
		if trace.revision > after && trace.path == name && trace.hash == hash {
			return slices.Clone(trace.records)
		}
	}
	return nil
}

func HasWorkflows(root string) bool {
	info, err := os.Lstat(filepath.Join(root, WorkflowsFilename))
	return err == nil && info.Mode().IsRegular()
}

func (s *Store) runWorkflows(ctx context.Context, root string, b *workflowBatch, res *SyncResult) {
	initial := b.graph.snap
	apply := func(ctx context.Context, event workflow.EntityChange, a workflow.WorkflowAction, target string) ([]workflow.EntityChange, error) {
		var write EditResult
		var err error
		switch a.Type {
		case "exec":
			return nil, runWorkflowCommand(ctx, event, a.Command)
		case "scaffold":
			write, err = s.Scaffold(ctx, root, ScaffoldRequest{Path: target, Title: a.Title, Entity: a.Entity, Properties: a.Properties})
		case "set_property":
			id, ok := b.graph.snap.pathToID[target]
			if !ok {
				return nil, fmt.Errorf("unknown target %q", target)
			}
			write, err = s.setWorkflowProperty(ctx, root, &b.graph.snap.docs[id], a)
		default:
			return nil, fmt.Errorf("unsupported action %q", a.Type)
		}
		if err != nil || !write.Updated {
			return nil, err
		}
		child := workflowBatch{config: b.config, graph: b.graph}
		next, err := s.scan(ctx, root, []string{target}, false, &child)
		if len(next.Paths) > 0 {
			b.graph.snap = s.snap.Load()
			res.GraphRevision = next.GraphRevision
			res.TopologyChanged = res.TopologyChanged || next.TopologyChanged
			res.ChunksChanged = res.ChunksChanged || next.ChunksChanged
			res.ExternalChanges = res.ExternalChanges || next.ExternalChanges
			res.Paths = append(res.Paths, next.Paths...)
		}
		if slices.Contains(next.Paths, target) {
			err = nil
		}
		return child.events, err
	}
	for _, event := range b.events {
		plan := workflow.Run(ctx, b.config, event, &b.graph, apply)
		if len(plan.Actions) > 0 {
			hash := digest([]byte(initial.docs[initial.pathToID[event.Path]].content))
			s.activity.add(initial.revision, event.Path, hash, plan.Actions)
		}
	}
	slices.Sort(res.Paths)
	res.Paths = slices.Compact(res.Paths)
}

// Commands are disabled unless the operator pins this exact absolute binary
// outside the vault configuration. Never invoke a shell or interpolate argv.
func runWorkflowCommand(ctx context.Context, e workflow.EntityChange, command string) error {
	if !filepath.IsAbs(command) || command != os.Getenv("LEAF_WORKFLOW_EXEC") {
		return errors.New("exec disabled: set LEAF_WORKFLOW_EXEC to the exact absolute executable path")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, command)
	cmd.Stdin = strings.NewReader(string(raw))
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

func (s *Store) setWorkflowProperty(ctx context.Context, root string, d *docNode, a workflow.WorkflowAction) (EditResult, error) {
	dir, rules, err := openVault(root)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Close()
	p := rules.parseNote(d.Path, []byte(d.content), false)
	rule, _ := rules.propertyRule(p.entityRule, d.Path, a.Field)
	content, err := updateWorkflowField(d.content, a.Field, rule.scaffoldValue(a.Value))
	if err != nil || content == d.content {
		return EditResult{}, err
	}
	if !rules.Lint.Enforce {
		if err := s.checkDrafts(ctx, dir, rules, map[string]string{d.Path: content}); err != nil {
			return EditResult{}, err
		}
	}
	return s.EditNote(ctx, root, EditRequest{Path: d.Path, ExpectedHash: digest([]byte(d.content)), Content: &content})
}

func updateWorkflowField(raw, key string, value any) (string, error) {
	header, offset := frontmatter(raw)
	bom := ""
	if strings.HasPrefix(raw, "\uFEFF") {
		bom = "\uFEFF"
	}
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	if header != "" {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(header), &doc); err != nil {
			return "", err
		}
		if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
			return "", errors.New("expected frontmatter mapping")
		}
		mapping = doc.Content[0]
	} else if offset == len(bom) && strings.TrimSpace(strings.SplitN(raw[offset:], "\n", 2)[0]) == "---" {
		return "", errors.New("ambiguous frontmatter delimiter")
	}
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return "", err
	}
	found := false
	for i := 0; i < len(mapping.Content); i += 2 {
		if normalizeKey(mapping.Content[i].Value) != key {
			continue
		}
		prev := mapping.Content[i+1]
		if prev.Kind != yaml.ScalarNode || prev.Anchor != "" || found {
			return "", fmt.Errorf("expected one scalar %s", key)
		}
		if prev.Value == node.Value && prev.ShortTag() == node.ShortTag() {
			return raw, nil
		}
		node.HeadComment, node.LineComment, node.FootComment = prev.HeadComment, prev.LineComment, prev.FootComment
		mapping.Content[i+1] = &node
		found = true
	}
	if !found {
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &node)
	}
	out, err := yaml.Marshal(mapping)
	if err != nil {
		return "", err
	}
	head := "---\n" + string(out) + "---\n"
	if strings.Contains(raw, "\r\n") {
		head = strings.ReplaceAll(head, "\n", "\r\n")
	}
	return bom + head + raw[offset:], nil
}
