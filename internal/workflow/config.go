// Package workflow evaluates entity changes independently of storage, indexing and lint.
package workflow

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const DefaultDepth = 5

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/+-]{0,127}$`)

// ValidModelID is shared by workflow validation and command construction.
func ValidModelID(model string) bool { return modelID.MatchString(model) }

type WorkflowConfig struct {
	MaxDepth  int            `yaml:"max_depth,omitempty" json:"max_depth,omitempty"`
	Workflows []WorkflowRule `yaml:"workflows" json:"workflows"`
}

type WorkflowRule struct {
	ID          string                `yaml:"id" json:"id"`
	Name        string                `yaml:"name,omitempty" json:"name,omitempty"`
	Description string                `yaml:"description,omitempty" json:"description,omitempty"`
	Enabled     *bool                 `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Mode        string                `yaml:"mode,omitempty" json:"mode,omitempty"`
	Trigger     WorkflowTrigger       `yaml:"trigger" json:"trigger"`
	Guard       *WorkflowGuard        `yaml:"guard,omitempty" json:"guard,omitempty"`
	Record      *WorkflowRecordTarget `yaml:"record,omitempty" json:"record,omitempty"`
	Actions     []WorkflowAction      `yaml:"actions" json:"actions"`
	UI          *WorkflowLayout       `yaml:"ui,omitempty" json:"ui,omitempty"`
}

type WorkflowRecordTarget struct {
	Note     string `yaml:"note,omitempty" json:"note,omitempty"`
	Relation string `yaml:"relation,omitempty" json:"relation,omitempty"`
	Folder   string `yaml:"folder,omitempty" json:"folder,omitempty"`
	Entity   string `yaml:"entity,omitempty" json:"entity,omitempty"`
}

type WorkflowTrigger struct {
	Type   string `yaml:"type,omitempty" json:"type,omitempty"`
	Entity string `yaml:"entity,omitempty" json:"entity,omitempty"`
	Field  string `yaml:"field,omitempty" json:"field,omitempty"`
	From   string `yaml:"from,omitempty" json:"from,omitempty"`
	To     string `yaml:"to,omitempty" json:"to,omitempty"`
	Cron   string `yaml:"cron,omitempty" json:"cron,omitempty"`
}

type WorkflowGuard struct {
	Type     string `yaml:"type" json:"type"`
	Relation string `yaml:"relation,omitempty" json:"relation,omitempty"`
	Entity   string `yaml:"entity,omitempty" json:"entity,omitempty"`
	Field    string `yaml:"field,omitempty" json:"field,omitempty"`
	Value    string `yaml:"value" json:"value"`
}

type WorkflowAction struct {
	ID           string            `yaml:"id,omitempty" json:"id,omitempty"`
	Type         string            `yaml:"type" json:"type"`
	Via          string            `yaml:"via,omitempty" json:"via,omitempty"`
	TargetEntity string            `yaml:"target_entity,omitempty" json:"target_entity,omitempty"`
	Entity       string            `yaml:"entity,omitempty" json:"entity,omitempty"`
	Relation     string            `yaml:"relation,omitempty" json:"relation,omitempty"`
	Title        string            `yaml:"title,omitempty" json:"title,omitempty"`
	Folder       string            `yaml:"folder,omitempty" json:"folder,omitempty"`
	Properties   map[string]string `yaml:"properties,omitempty" json:"properties,omitempty"`
	Field        string            `yaml:"field,omitempty" json:"field,omitempty"`
	Value        string            `yaml:"value,omitempty" json:"value,omitempty"`
	Prompt       string            `yaml:"prompt,omitempty" json:"prompt,omitempty"`
	Machine      string            `yaml:"machine,omitempty" json:"machine,omitempty"`
	Agent        string            `yaml:"agent,omitempty" json:"agent,omitempty"`
	Model        string            `yaml:"model,omitempty" json:"model,omitempty"`
	Cwd          string            `yaml:"cwd,omitempty" json:"cwd,omitempty"`
	Permission   string            `yaml:"permission,omitempty" json:"permission,omitempty"`
	Command      string            `yaml:"command,omitempty" json:"command,omitempty"`
}

type WorkflowLayout struct {
	Positions map[string]WorkflowPoint `yaml:"positions,omitempty" json:"positions,omitempty"`
	Edges     []WorkflowEdge           `yaml:"edges,omitempty" json:"edges,omitempty"`
}
type WorkflowPoint struct {
	X float64 `yaml:"x" json:"x"`
	Y float64 `yaml:"y" json:"y"`
}
type WorkflowEdge struct {
	From string `yaml:"from" json:"from"`
	To   string `yaml:"to" json:"to"`
}

func (c WorkflowConfig) Validate() error {
	if c.MaxDepth < 0 || c.MaxDepth > 32 {
		return fmt.Errorf("max_depth must be between 1 and 32 (default %d)", DefaultDepth)
	}
	seen := map[string]bool{}
	for _, r := range c.Workflows {
		if strings.TrimSpace(r.ID) == "" || seen[r.ID] {
			return fmt.Errorf("empty or duplicate workflow id %q", r.ID)
		}
		seen[r.ID] = true
		if err := r.validate(); err != nil {
			return fmt.Errorf("workflow %q: %w", r.ID, err)
		}
	}
	return nil
}

func (r WorkflowRule) validate() error {
	if !slices.Contains([]string{"", "auto", "preview"}, r.Mode) {
		return fmt.Errorf("invalid mode %q", r.Mode)
	}
	t := r.Trigger
	if !slices.Contains([]string{"", "transition", "created", "schedule"}, t.Type) {
		return fmt.Errorf("expected a transition, created, or schedule trigger")
	}
	if t.Type == "schedule" {
		if t.Entity != "" || t.Field != "" || t.From != "" || t.To != "" {
			return fmt.Errorf("schedule trigger only takes a cron expression")
		}
		if _, err := ParseCron(t.Cron); err != nil {
			return err
		}
		if r.Guard != nil {
			return fmt.Errorf("schedule trigger cannot use an entity guard")
		}
	} else {
		if t.Cron != "" {
			return fmt.Errorf("cron is only valid for schedule triggers")
		}
		if t.Entity == "" {
			return fmt.Errorf("expected an entity and a transition or created trigger")
		}
		if t.Type == "created" && (t.From != "" || t.To != "" || t.Field != "") {
			return fmt.Errorf("created cannot have a field or transition")
		}
	}
	if g := r.Guard; g != nil {
		aggregate := g.Type == "all_siblings" || g.Type == "all_related"
		if (!aggregate && g.Type != "property") || g.Value == "" || aggregate != (g.Relation != "") {
			return fmt.Errorf("invalid guard type, value or relation")
		}
	}
	if r.Record != nil {
		if strings.TrimSpace(r.Record.Note) == "" && (strings.TrimSpace(r.Record.Relation) != "" || strings.TrimSpace(r.Record.Folder) != "" || strings.TrimSpace(r.Record.Entity) != "") {
			return fmt.Errorf("record target requires a linked entity note")
		}
	}
	if len(r.Actions) == 0 {
		return fmt.Errorf("at least one action is required")
	}
	for _, a := range r.Actions {
		if a.TargetEntity != "" && a.Via == "" {
			return fmt.Errorf("target_entity requires via")
		}
		if t.Type == "schedule" && (a.Via != "" || a.Type == "scaffold" || a.Type == "set_property") {
			return fmt.Errorf("schedule trigger supports agent_prompt and exec actions")
		}
		if a.Type != "scaffold" && (a.Relation != "" || a.Entity != "" || a.Folder != "" || a.Title != "" || len(a.Properties) > 0) {
			return fmt.Errorf("%s cannot use scaffold options, use via for a related target", a.Type)
		}
		if (a.Type != "set_property" && (a.Field != "" || a.Value != "")) || (a.Type != "agent_prompt" && (a.Prompt != "" || a.Machine != "" || a.Agent != "" || a.Model != "" || a.Cwd != "" || a.Permission != "")) || (a.Type != "exec" && a.Command != "") {
			return fmt.Errorf("options do not match action %q", a.Type)
		}
		switch a.Type {
		case "scaffold":
			if a.Entity == "" || a.Relation == "" {
				return fmt.Errorf("scaffold requires entity and relation")
			}
			if _, dup := a.Properties[a.Relation]; dup {
				return fmt.Errorf("duplicate scaffold relation %q", a.Relation)
			}
		case "set_property":
			if a.Field == "" || a.Value == "" {
				return fmt.Errorf("set_property requires field and value")
			}
		case "agent_prompt":
			if strings.TrimSpace(a.Prompt) == "" {
				return fmt.Errorf("empty prompt")
			}
			if a.Model != "" && !ValidModelID(a.Model) {
				return fmt.Errorf("invalid model %q", a.Model)
			}
			if (strings.TrimSpace(a.Machine) != "" || strings.TrimSpace(a.Model) != "" || strings.TrimSpace(a.Cwd) != "" || strings.TrimSpace(a.Permission) != "") && strings.TrimSpace(a.Agent) == "" {
				return fmt.Errorf("machine, model, cwd or permission requires agent")
			}
			if !slices.Contains([]string{"", "ask", "yolo"}, a.Permission) {
				return fmt.Errorf("invalid permission %q", a.Permission)
			}
		case "exec":
			if a.Command == "" {
				return fmt.Errorf("empty command")
			}
		default:
			return fmt.Errorf("unknown action %q", a.Type)
		}
	}
	_, err := r.steps()
	return err
}

type step struct {
	action WorkflowAction
	parent string
}

// Without a layout actions are independent branches in declaration order.
// Explicit connections define prerequisites. The guard gates the entire rule.
func (r WorkflowRule) steps() ([]step, error) {
	start := "trigger"
	if r.Guard != nil {
		start = "guard"
	}
	actions := map[string]WorkflowAction{}
	var edges []WorkflowEdge
	for i, a := range r.Actions {
		a.ID = cmp.Or(a.ID, "action-"+strconv.Itoa(i+1))
		if a.ID == "trigger" || a.ID == "guard" || actions[a.ID].ID != "" {
			return nil, fmt.Errorf("reserved or duplicate action id %q", a.ID)
		}
		actions[a.ID] = a
		edges = append(edges, WorkflowEdge{start, a.ID})
	}
	if r.UI != nil {
		for id, p := range r.UI.Positions {
			if (id != "trigger" && id != start && actions[id].ID == "") || !(math.Abs(p.X) <= 1e6 && math.Abs(p.Y) <= 1e6) {
				return nil, fmt.Errorf("invalid position for %q", id)
			}
		}
		if r.UI.Edges != nil {
			edges = r.UI.Edges
			if start == "guard" {
				i := slices.Index(edges, WorkflowEdge{"trigger", "guard"})
				if i < 0 {
					return nil, fmt.Errorf("connect trigger to guard")
				}
				edges = append(slices.Clone(edges[:i]), edges[i+1:]...)
			}
		}
	}
	children := map[string][]string{}
	seen := map[string]bool{}
	for _, e := range edges {
		if seen[e.To] || actions[e.To].ID == "" || (e.From != start && actions[e.From].ID == "") {
			return nil, fmt.Errorf("invalid or duplicate connection %q → %q", e.From, e.To)
		}
		seen[e.To] = true
		children[e.From] = append(children[e.From], e.To)
	}
	queue := []string{start}
	var result []step
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, id := range children[parent] {
			result = append(result, step{actions[id], parent})
			queue = append(queue, id)
		}
	}
	if len(result) != len(actions) {
		return nil, fmt.Errorf("connect every action to the trigger without cycles")
	}
	return result, nil
}
