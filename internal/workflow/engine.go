package workflow

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

type State struct {
	Path       string              `json:"path"`
	Title      string              `json:"title"`
	Entity     string              `json:"entity"`
	Properties map[string]string   `json:"properties"`
	Relations  map[string][]string `json:"relations"`
}

type EntityChange struct {
	State
	Created      bool              `json:"created"`
	Scheduled    bool              `json:"scheduled,omitempty"`
	WorkflowID   string            `json:"workflow_id,omitempty"`
	Previous     map[string]string `json:"previous,omitempty"`
	CausationID  string            `json:"causation_id"`
	ParentSpanID string            `json:"parent_span_id,omitempty"`
	Depth        int               `json:"depth"`
}

// Graph reads accepted notes only. A writer returns changes from the next
// committed revision. The engine never calls a writer during simulation.
type Graph interface {
	Lookup(string) (State, bool)
	Incoming(target, relation string) []string
}
type Apply func(context.Context, EntityChange, WorkflowAction, string) ([]EntityChange, error)

type WorkflowRecord struct {
	ID           string         `json:"id,omitempty"`
	ParentID     string         `json:"parent_id,omitempty"`
	WorkflowID   string         `json:"workflow_id"`
	CausationID  string         `json:"causation_id"`
	Depth        int            `json:"depth"`
	Path         string         `json:"path"`
	Trigger      string         `json:"trigger,omitempty"`
	Target       string         `json:"target,omitempty"`
	Action       WorkflowAction `json:"action"`
	Status       string         `json:"status"`
	Error        string         `json:"error,omitempty"`
	Terminal     string         `json:"terminal,omitempty"`
	Output       string         `json:"output,omitempty"`
	NotePath     string         `json:"note_path,omitempty"`
	Time         string         `json:"time"`
	FinishedAt   string         `json:"finished_at,omitempty"`
	Acknowledged bool           `json:"acknowledged,omitempty"`
	DurationMS   int64          `json:"duration_ms,omitempty"`
}

type WorkflowPlan struct {
	Matched []string         `json:"matched"`
	Actions []WorkflowRecord `json:"actions"`
}

func matches(r WorkflowRule, e EntityChange) bool {
	t := r.Trigger
	if t.Type == "schedule" {
		return e.Scheduled && (e.WorkflowID == "" || e.WorkflowID == r.ID)
	}
	if e.Scheduled || t.Entity != e.Entity {
		return false
	}
	if t.Type == "created" {
		return e.Created
	}
	key := cmp.Or(t.Field, "status")
	from, to := e.Previous[key], e.Properties[key]
	return !e.Created && from != to && (t.From == "" || from == t.From) && (t.To == "" || to == t.To)
}

func passes(g *WorkflowGuard, e State, graph Graph) bool {
	if g == nil {
		return true
	}
	key := cmp.Or(g.Field, "status")
	if g.Type == "property" {
		return e.Properties[key] == g.Value
	}
	paths := e.Relations[g.Relation]
	kind := g.Entity
	if g.Type == "all_siblings" {
		if len(paths) != 1 {
			return false
		}
		kind = cmp.Or(kind, e.Entity)
		paths = graph.Incoming(paths[0], g.Relation)
	}
	found := false
	for _, p := range paths {
		other, ok := graph.Lookup(p)
		if !ok || (kind != "" && other.Entity != kind) {
			continue
		}
		found = true
		if other.Properties[key] != g.Value {
			return false
		}
	}
	return found
}

func resolve(a WorkflowAction, e EntityChange, g Graph) (WorkflowAction, string, error) {
	target := e.Path
	if a.Via != "" {
		paths := e.Relations[a.Via]
		if len(paths) != 1 {
			return a, "", fmt.Errorf("expected one %s target, got %d", a.Via, len(paths))
		}
		target = paths[0]
		if n, ok := g.Lookup(target); !ok || (a.TargetEntity != "" && n.Entity != a.TargetEntity) {
			return a, target, fmt.Errorf("missing or incompatible %s target", a.Via)
		}
	}
	now := time.Now()
	dateStr := cmp.Or(e.Properties["date"], now.Format("2006-01-02"))
	timeStr := cmp.Or(e.Properties["time"], now.Format("15:04"))
	render := strings.NewReplacer(
		"{{title}}", e.Title,
		"{{path}}", e.Path,
		"{{entity}}", e.Entity,
		"{{target}}", target,
		"{{status}}", e.Properties["status"],
		"{{date}}", dateStr,
		"{{time}}", timeStr,
	)
	a.Prompt = render.Replace(a.Prompt)
	if a.Type == "agent_prompt" && strings.TrimSpace(a.Agent) != "" {
		if m := strings.TrimSpace(a.Machine); m != "" {
			target = m + " · " + strings.TrimSpace(a.Agent)
		} else {
			target = strings.TrimSpace(a.Agent)
		}
	}
	if a.Type == "scaffold" {
		a.Title = render.Replace(cmp.Or(a.Title, "{{title}} - "+a.Entity))
		a.Properties = maps.Clone(a.Properties)
		if a.Properties == nil {
			a.Properties = map[string]string{}
		}
		if strings.ContainsAny(target, "[]|#\r\n") {
			return a, target, fmt.Errorf("cannot link to %q", target)
		}
		a.Properties[a.Relation] = "[[/" + target + "]]"
		name := strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < 32 || strings.ContainsRune("/\\:*?\"<>|#[]", r) {
				return '-'
			}
			return r
		}, a.Title))
		if name == "" {
			return a, target, fmt.Errorf("empty scaffold title")
		}
		target = path.Join(a.Folder, name+".md")
	}
	return a, target, nil
}

// Run processes one cause breadth first. A repeat of the same rule and
// transition within this cause cannot re-enter, even through another entity.
func Run(ctx context.Context, config WorkflowConfig, root EntityChange, graph Graph, apply Apply) WorkflowPlan {
	plan := WorkflowPlan{Matched: []string{}, Actions: []WorkflowRecord{}}
	root.CausationID = cmp.Or(root.CausationID, rand.Text())
	queue := []EntityChange{root}
	seen := map[[4]string]bool{}
	spanSeq := 0
	for len(queue) > 0 && ctx.Err() == nil {
		e := queue[0]
		queue = queue[1:]
		for _, r := range config.Workflows {
			if (r.Enabled != nil && !*r.Enabled) || !matches(r, e) || !passes(r.Guard, e.State, graph) {
				continue
			}
			key := cmp.Or(r.Trigger.Field, "status")
			id := [4]string{r.ID, e.Path, e.Previous[key], e.Properties[key]}
			if seen[id] {
				continue
			}
			seen[id] = true
			if !slices.Contains(plan.Matched, r.ID) {
				plan.Matched = append(plan.Matched, r.ID)
			}
			steps, err := r.steps()
			if err != nil {
				continue
			} // Invalid configurations are rejected at load time.
			trigger := "created"
			if e.Scheduled {
				trigger = "schedule: " + r.Trigger.Cron
			} else if !e.Created {
				trigger = fmt.Sprintf("%s: %s → %s", key, cmp.Or(e.Previous[key], "∅"), cmp.Or(e.Properties[key], "∅"))
			}
			ruleSpans := map[string]string{}
			failed := map[string]bool{}
			for _, s := range steps {
				if failed[s.parent] {
					failed[s.action.ID] = true
					continue
				}
				a, target, err := resolve(s.action, e, graph)
				spanSeq++
				rec := WorkflowRecord{
					ID: "s" + strconv.Itoa(spanSeq), ParentID: cmp.Or(ruleSpans[s.parent], e.ParentSpanID),
					WorkflowID: r.ID, CausationID: e.CausationID, Depth: e.Depth,
					Path: e.Path, Trigger: trigger, Target: target, Action: a,
					Time: time.Now().UTC().Format(time.RFC3339Nano), Status: "planned",
				}
				ruleSpans[a.ID] = rec.ID
				switch {
				case len(plan.Actions) >= 256:
					rec.Status, rec.Error = "blocked", "action limit reached"
					plan.Actions = append(plan.Actions, rec)
					return plan
				case e.Depth >= cmp.Or(config.MaxDepth, DefaultDepth):
					rec.Status, rec.Error = "blocked", "max_depth reached"
				case err != nil:
					rec.Status, rec.Error = "failed", err.Error()
				case apply == nil || r.Mode == "preview":
				case a.Type == "agent_prompt" && strings.TrimSpace(a.Agent) == "":
					rec.Status = "hint"
				default:
					started := time.Now()
					dispatch := e
					if a.Type == "agent_prompt" {
						dispatch.WorkflowID = r.ID
					}
					next, err := apply(ctx, dispatch, a, target)
					rec.DurationMS = time.Since(started).Milliseconds()
					rec.Status = "applied"
					if err != nil {
						rec.Status, rec.Error = "failed", err.Error()
					}
					for _, child := range next {
						child.Depth, child.CausationID, child.ParentSpanID = e.Depth+1, e.CausationID, rec.ID
						queue = append(queue, child)
					}
				}
				failed[a.ID] = rec.Error != ""
				plan.Actions = append(plan.Actions, rec)
			}
		}
	}
	return plan
}
