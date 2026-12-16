package index

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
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
	if b == nil || (b.graph.rules != nil && b.graph.rules.digest == p.schemaHash) {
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
	if b == nil || len(b.config.Workflows) == 0 || p.baseline.Root == "" || before.revision != p.baseline.GraphRevision {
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

type WorkflowAgentResult struct {
	Terminal string
	Output   string
	Track    func(update func(status, output, errMsg string, done bool))
}

type WorkflowAgentRunner func(ctx context.Context, root string, event workflow.EntityChange, action workflow.WorkflowAction) (WorkflowAgentResult, error)

// Each Run supplies one complete trace, including all descendant events.
type workflowTrace struct {
	Revision int64                     `json:"revision,omitempty"`
	Path     string                    `json:"path,omitempty"`
	Hash     string                    `json:"hash,omitempty"`
	Records  []workflow.WorkflowRecord `json:"records"`
}

type workflowActivity struct {
	saveMu, mu  sync.Mutex
	root        string
	loaded      bool
	traces      []workflowTrace
	skipped     map[string]time.Time
	agentRunner WorkflowAgentRunner
}

type persistedWorkflowState struct {
	Traces  []workflowTrace   `json:"traces"`
	Skipped map[string]string `json:"skipped,omitempty"`
}

func (a *workflowActivity) ensureLoaded(root string) {
	if strings.TrimSpace(root) == "" {
		return
	}
	a.mu.Lock()
	if a.loaded && a.root == root {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	dir, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer dir.Close()
	raw, err := dir.ReadFile(WorkflowRunsFilename)
	var loaded []workflowTrace
	var loadedSkipped map[string]time.Time
	if err == nil && len(raw) > 0 {
		trimmed := strings.TrimSpace(string(raw))
		if strings.HasPrefix(trimmed, "{") {
			var state persistedWorkflowState
			if json.Unmarshal(raw, &state) == nil {
				loaded = state.Traces
				if len(state.Skipped) > 0 {
					loadedSkipped = make(map[string]time.Time, len(state.Skipped))
					cutoff := time.Now().Truncate(time.Minute)
					for id, ts := range state.Skipped {
						if at, parseErr := time.Parse(time.RFC3339, ts); parseErr == nil && !at.Before(cutoff) {
							loadedSkipped[id] = at.Truncate(time.Minute)
						}
					}
				}
			}
		} else {
			_ = json.Unmarshal(raw, &loaded)
		}
	}
	// Any live run from a previous process cannot still be streaming into this Store.
	for ti := range loaded {
		for ri := range loaded[ti].Records {
			rec := &loaded[ti].Records[ri]
			if (rec.Status == "running" || rec.Status == "blocked") && rec.FinishedAt == "" {
				rec.Status = "stopped"
				rec.FinishedAt = cmp.Or(rec.Time, time.Now().UTC().Format(time.RFC3339Nano))
			}
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.loaded || a.root != root {
		changedRoot := a.root != root
		a.root = root
		a.loaded = true
		if len(loaded) > 0 {
			a.traces = loaded
		} else if changedRoot {
			a.traces = nil
		}
		if len(loadedSkipped) > 0 {
			if a.skipped == nil || changedRoot {
				a.skipped = loadedSkipped
			} else {
				for id, at := range loadedSkipped {
					if _, exists := a.skipped[id]; !exists {
						a.skipped[id] = at
					}
				}
			}
		} else if changedRoot {
			a.skipped = nil
		}
	}
}

func (a *workflowActivity) persist(root string) {
	// Serialize snapshots as well as writes so an older trace update cannot
	// overwrite a more recent skip or completion.
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	if strings.TrimSpace(root) == "" {
		root = a.root
	}
	if strings.TrimSpace(root) == "" {
		a.mu.Unlock()
		return
	}
	snapshot := make([]workflowTrace, len(a.traces))
	for i, tr := range a.traces {
		recs := make([]workflow.WorkflowRecord, len(tr.Records))
		for j, r := range tr.Records {
			const maxOutputBytes = 128 * 1024
			if len(r.Output) > maxOutputBytes {
				r.Output = r.Output[len(r.Output)-maxOutputBytes:]
			}
			recs[j] = r
		}
		snapshot[i] = workflowTrace{Revision: tr.Revision, Path: tr.Path, Hash: tr.Hash, Records: recs}
	}
	var skippedOut map[string]string
	if len(a.skipped) > 0 {
		cutoff := time.Now().Truncate(time.Minute)
		skippedOut = make(map[string]string, len(a.skipped))
		for id, at := range a.skipped {
			if !at.Before(cutoff) {
				skippedOut[id] = at.Truncate(time.Minute).Format(time.RFC3339)
			}
		}
		if len(skippedOut) == 0 {
			skippedOut = nil
		}
	}
	a.mu.Unlock()

	raw, err := json.Marshal(persistedWorkflowState{Traces: snapshot, Skipped: skippedOut})
	if err != nil {
		return
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer dir.Close()
	if err := dir.MkdirAll(".leaf", 0755); err != nil {
		return
	}
	tmp, err := stageNote(dir, WorkflowRunsFilename, string(raw), 0644)
	if err != nil {
		return
	}
	defer dir.Remove(tmp)
	_ = dir.Rename(tmp, WorkflowRunsFilename)
}

func (s *Store) EnsureWorkflowStateLoaded(root string) {
	s.activity.ensureLoaded(root)
}

func (s *Store) SkipScheduledRun(workflowID string, at time.Time) {
	if workflowID == "" || at.IsZero() {
		return
	}
	s.activity.mu.Lock()
	if s.activity.skipped == nil {
		s.activity.skipped = map[string]time.Time{}
	}
	s.activity.skipped[workflowID] = at.Truncate(time.Minute)
	persistRoot := s.activity.root
	s.activity.mu.Unlock()
	if persistRoot != "" {
		s.activity.persist(persistRoot)
	}
}

func (s *Store) skippedSchedules() map[string]time.Time {
	s.activity.mu.Lock()
	defer s.activity.mu.Unlock()
	// A view may be read before the scheduler has processed a delayed tick.
	// Only ConsumeSkippedSchedule can retire a skip for that tick.
	return maps.Clone(s.activity.skipped)
}

func (s *Store) ConsumeSkippedSchedule(workflowID string, minuteUnix int64) bool {
	s.activity.mu.Lock()
	at, ok := s.activity.skipped[workflowID]
	if !ok {
		s.activity.mu.Unlock()
		return false
	}
	consumed := false
	changed := false
	if at.Truncate(time.Minute).Unix() == minuteUnix {
		delete(s.activity.skipped, workflowID)
		consumed = true
		changed = true
	} else if at.Truncate(time.Minute).Unix() < minuteUnix {
		delete(s.activity.skipped, workflowID)
		changed = true
	}
	persistRoot := s.activity.root
	s.activity.mu.Unlock()
	if changed && persistRoot != "" {
		s.activity.persist(persistRoot)
	}
	return consumed
}

func (s *Store) SetWorkflowAgentRunner(fn WorkflowAgentRunner) {
	s.activity.mu.Lock()
	defer s.activity.mu.Unlock()
	s.activity.agentRunner = fn
}

func (s *Store) workflowAgentRunner() WorkflowAgentRunner {
	s.activity.mu.Lock()
	defer s.activity.mu.Unlock()
	return s.activity.agentRunner
}

func (a *workflowActivity) add(root string, revision int64, name, hash string, records []workflow.WorkflowRecord) {
	const maxTraces = 50
	a.ensureLoaded(root)
	a.mu.Lock()
	a.root = cmp.Or(root, a.root)
	a.loaded = true
	a.traces = append(a.traces, workflowTrace{Revision: revision, Path: name, Hash: hash, Records: records})
	if len(a.traces) > maxTraces {
		a.traces = slices.Delete(a.traces, 0, len(a.traces)-maxTraces)
	}
	persistRoot := a.root
	a.mu.Unlock()
	a.persist(persistRoot)
}

func (a *workflowActivity) updateRecord(causationID, recordID string, patch func(*workflow.WorkflowRecord)) (workflow.WorkflowRecord, string, bool) {
	a.mu.Lock()
	for ti := len(a.traces) - 1; ti >= 0; ti-- {
		for ri := range a.traces[ti].Records {
			rec := &a.traces[ti].Records[ri]
			if rec.CausationID == causationID && (recordID == "" || rec.ID == recordID) {
				patch(rec)
				copyRec := *rec
				persistRoot := a.root
				a.mu.Unlock()
				return copyRec, persistRoot, true
			}
		}
	}
	a.mu.Unlock()
	return workflow.WorkflowRecord{}, "", false
}

func (s *Store) UpdateWorkflowRecord(causationID, recordID string, patch func(*workflow.WorkflowRecord)) bool {
	_, _, ok := s.activity.updateRecord(causationID, recordID, patch)
	return ok
}

func (a *workflowActivity) recent() []workflow.WorkflowRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	var total int
	for _, trace := range a.traces {
		total += len(trace.Records)
	}
	out := make([]workflow.WorkflowRecord, 0, total)
	for _, trace := range a.traces {
		out = append(out, trace.Records...)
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
		if trace.Revision > after && trace.Path == name && trace.Hash == hash {
			return slices.Clone(trace.Records)
		}
	}
	return nil
}

func HasWorkflows(root string) bool {
	info, err := os.Lstat(filepath.Join(root, WorkflowsFilename))
	return err == nil && info.Mode().IsRegular()
}

type dispatchedAgent struct {
	causationID string
	actionID    string
	res         WorkflowAgentResult
}

func workflowRuleByID(cfg workflow.WorkflowConfig, id string) (workflow.WorkflowRule, bool) {
	for _, r := range cfg.Workflows {
		if r.ID == id {
			return r, true
		}
	}
	return workflow.WorkflowRule{}, false
}

var (
	wfArchiveSlugRe   = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	wfArchiveRuleRe   = regexp.MustCompile(`^[─━═\-_]{4,}$`)
	wfArchiveStepRe   = regexp.MustCompile(`^(?:○\s*Thought\b|●\s*(?:Ran|Explored|Called|Read|Edited|Updated|Created|Wrote|Deleted|Searched|Used|Found|Checked|Listed)\b)`)
	wfArchiveFooterRe = regexp.MustCompile(`^(?:[>›❯?]$|\?\s*for shortcuts|esc to cancel|↑/↓\s*Navigate|Gemini\s+\d+.*·\s*(?:low|medium|high|max))`)
)

func cleanWorkflowArchiveOutput(output string) string {
	raw := strings.TrimSpace(output)
	if raw == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	end := len(lines)
	for end > 0 {
		t := strings.TrimSpace(lines[end-1])
		if t == "" || wfArchiveRuleRe.MatchString(t) || wfArchiveFooterRe.MatchString(t) {
			end--
			continue
		}
		break
	}
	lines = lines[:end]
	start := -1
	for i, l := range lines {
		if wfArchiveStepRe.MatchString(strings.TrimSpace(l)) {
			start = i
			break
		}
	}
	if start < 0 {
		for i, l := range lines {
			if strings.Contains(l, "Antigravity CLI") || strings.Contains(l, "Claude Code") || strings.Contains(l, "Codex") {
				for j := i + 1; j < len(lines); j++ {
					if wfArchiveRuleRe.MatchString(strings.TrimSpace(lines[j])) {
						start = j + 1
						break
					}
				}
				break
			}
		}
	}
	if start > 0 && start < len(lines) {
		lines = lines[start:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func workflowStatusLabel(status string) string {
	switch status {
	case "applied":
		return "已完成"
	case "failed", "error":
		return "执行失败"
	case "blocked":
		return "已阻止"
	case "stopped":
		return "已停止"
	case "preview":
		return "预览"
	default:
		return status
	}
}

func formatWorkflowDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := (ms + 500) / 1000
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	return fmt.Sprintf("%dm %ds", sec/60, sec%60)
}

func (s *Store) archiveWorkflowRunNote(ctx context.Context, root string, rule workflow.WorkflowRule, rec workflow.WorkflowRecord) string {
	if rule.Record == nil || strings.TrimSpace(rule.Record.Note) == "" || strings.TrimSpace(root) == "" {
		return ""
	}
	if rec.Status == "preview" || rec.Status == "running" {
		return ""
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return ""
	}
	defer dir.Close()

	targetNote := filepath.ToSlash(strings.TrimSpace(rule.Record.Note))
	relation := cmp.Or(strings.TrimSpace(rule.Record.Relation), "belongs_to")
	folder := strings.Trim(filepath.ToSlash(strings.TrimSpace(rule.Record.Folder)), "/")
	if folder == "" {
		parentDir := path.Dir(targetNote)
		sub := "runs"
		if strings.TrimSpace(rule.Record.Entity) == "evidence" {
			sub = "evidence"
		}
		if parentDir == "." || parentDir == "" {
			folder = sub
		} else {
			folder = path.Join(parentDir, sub)
		}
	}
	runTime, err := time.Parse(time.RFC3339Nano, rec.Time)
	if err != nil {
		runTime = time.Now()
	}
	localTime := runTime.Local()
	slug := strings.Trim(wfArchiveSlugRe.ReplaceAllString(rule.ID, "-"), "-")
	if slug == "" {
		slug = "workflow"
	}
	baseName := fmt.Sprintf("%s-%s", localTime.Format("2006-01-02-150405"), slug)
	notePath := ""
	for n := 1; n <= 99; n++ {
		name := baseName + ".md"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.md", baseName, n)
		}
		cand := path.Join(folder, name)
		if _, statErr := dir.Lstat(cand); errors.Is(statErr, os.ErrNotExist) {
			notePath = cand
			break
		}
	}
	if notePath == "" {
		return ""
	}

	linkTarget := strings.TrimSuffix(targetNote, ".md")
	fm := &yaml.Node{Kind: yaml.MappingNode}
	addKV := func(k, v string) {
		if k == "" || v == "" {
			return
		}
		fm.Content = append(fm.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v},
		)
	}
	if entity := strings.TrimSpace(rule.Record.Entity); entity != "" {
		addKV("kind", entity)
		for _, er := range rules.Entities {
			if er.Entity == entity {
				if p, ok := er.Properties["status"]; ok && p.Default != nil && fmt.Sprint(p.Default) != "" {
					addKV("status", fmt.Sprint(p.Default))
				} else if slices.Contains(er.RequiredKeys, "status") {
					addKV("status", "draft")
				}
				break
			}
		}
	}
	allowProp := func(k string) bool {
		return !rules.Lint.Enforce || len(rules.allowedKeys) == 0 || rules.allowedKeys[k]
	}
	if _, ok := rules.relations[relation]; ok || !rules.Lint.Enforce {
		addKV(relation, fmt.Sprintf("[[%s]]", linkTarget))
	}
	if allowProp("workflow_id") {
		addKV("workflow_id", rule.ID)
	}
	if allowProp("execution_status") {
		addKV("execution_status", rec.Status)
	}
	if allowProp("created") {
		addKV("created", localTime.Format("2006-01-02"))
	}

	fmBytes, err := yaml.Marshal(fm)
	if err != nil {
		return ""
	}
	var body strings.Builder
	body.WriteString("---\n")
	body.Write(fmBytes)
	body.WriteString("---\n\n")
	fmt.Fprintf(&body, "# %s · %s\n\n", cmp.Or(rule.Name, rule.ID), localTime.Format("2006-01-02 15:04"))
	fmt.Fprintf(&body, "- **状态**：%s", workflowStatusLabel(rec.Status))
	if dur := formatWorkflowDuration(rec.DurationMS); dur != "" {
		fmt.Fprintf(&body, " · **耗时**：%s", dur)
	}
	if rec.Target != "" {
		fmt.Fprintf(&body, " · **目标**：`%s`", rec.Target)
	}
	if rec.Trigger != "" {
		fmt.Fprintf(&body, " · **触发**：`%s`", rec.Trigger)
	}
	body.WriteString("\n")
	fmt.Fprintf(&body, "- **关联实体**：[[%s]]\n", linkTarget)
	if rec.Terminal != "" {
		fmt.Fprintf(&body, "- **终端**：`%s`\n", rec.Terminal)
	}
	if rec.Error != "" {
		body.WriteString("\n## 错误信息\n\n")
		body.WriteString(strings.TrimSpace(rec.Error))
		body.WriteString("\n")
	}
	if cleaned := cleanWorkflowArchiveOutput(rec.Output); cleaned != "" {
		body.WriteString("\n## 执行记录\n\n")
		body.WriteString(cleaned)
		body.WriteString("\n")
	}
	if prompt := strings.TrimSpace(rec.Action.Prompt); prompt != "" {
		body.WriteString("\n<details>\n<summary>执行提示词</summary>\n\n```text\n")
		body.WriteString(prompt)
		body.WriteString("\n```\n\n</details>\n")
	}
	content := body.String()
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: notePath, Content: &content}); err != nil {
		return ""
	}
	_, _ = s.scan(ctx, root, []string{notePath}, false, nil)
	return notePath
}

func (s *Store) attachDispatchedAgents(root string, cfg workflow.WorkflowConfig, plan *workflow.WorkflowPlan, dispatched []dispatchedAgent) func() {
	type bound struct {
		causationID string
		recordID    string
		workflowID  string
		started     time.Time
		track       func(update func(status, output, errMsg string, done bool))
	}
	var pending []bound
	trackedIDs := map[string]bool{}
	for _, d := range dispatched {
		for i := range plan.Actions {
			rec := &plan.Actions[i]
			if rec.Action.ID != d.actionID || (d.causationID != "" && rec.CausationID != d.causationID) || rec.Error != "" {
				continue
			}
			if d.res.Terminal != "" {
				rec.Terminal = d.res.Terminal
			}
			if d.res.Output != "" {
				rec.Output = d.res.Output
			}
			if d.res.Track != nil {
				rec.Status = "running"
				rec.DurationMS = 0
				started, err := time.Parse(time.RFC3339Nano, rec.Time)
				if err != nil {
					started = time.Now()
				}
				trackedIDs[rec.ID] = true
				pending = append(pending, bound{
					causationID: rec.CausationID,
					recordID:    rec.ID,
					workflowID:  rec.WorkflowID,
					started:     started,
					track:       d.res.Track,
				})
			}
			break
		}
	}
	// Archive any synchronous records that already completed without async tracking.
	var syncToArchive []workflow.WorkflowRecord
	seenSync := map[string]bool{}
	for _, rec := range plan.Actions {
		if trackedIDs[rec.ID] || rec.Status == "running" || rec.Status == "preview" {
			continue
		}
		key := rec.CausationID + ":" + rec.WorkflowID
		if seenSync[key] {
			continue
		}
		if rule, ok := workflowRuleByID(cfg, rec.WorkflowID); ok && rule.Record != nil && strings.TrimSpace(rule.Record.Note) != "" {
			seenSync[key] = true
			syncToArchive = append(syncToArchive, rec)
		}
	}

	return func() {
		for _, rec := range syncToArchive {
			if rule, ok := workflowRuleByID(cfg, rec.WorkflowID); ok {
				archiveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				notePath := s.archiveWorkflowRunNote(archiveCtx, root, rule, rec)
				cancel()
				if notePath != "" {
					if _, persistRoot, updated := s.activity.updateRecord(rec.CausationID, rec.ID, func(r *workflow.WorkflowRecord) {
						r.NotePath = notePath
					}); updated {
						s.activity.persist(cmp.Or(persistRoot, root))
					}
				}
			}
		}
		for _, p := range pending {
			p := p
			var lastStatus string
			p.track(func(status, output, errMsg string, done bool) {
				updatedRec, persistRoot, ok := s.activity.updateRecord(p.causationID, p.recordID, func(rec *workflow.WorkflowRecord) {
					if status != "" {
						rec.Status = status
					}
					if output != "" {
						rec.Output = output
					}
					if errMsg != "" {
						rec.Error = errMsg
					}
					rec.DurationMS = time.Since(p.started).Milliseconds()
					if done && rec.FinishedAt == "" {
						rec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
					}
				})
				if !ok {
					return
				}
				shouldPersist := done || updatedRec.Status != lastStatus
				lastStatus = updatedRec.Status
				if done && updatedRec.NotePath == "" {
					if rule, found := workflowRuleByID(cfg, p.workflowID); found && rule.Record != nil && strings.TrimSpace(rule.Record.Note) != "" {
						archiveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						notePath := s.archiveWorkflowRunNote(archiveCtx, root, rule, updatedRec)
						cancel()
						if notePath != "" {
							_, persistRoot, _ = s.activity.updateRecord(p.causationID, p.recordID, func(rec *workflow.WorkflowRecord) {
								rec.NotePath = notePath
							})
							shouldPersist = true
						}
					}
				}
				if shouldPersist {
					s.activity.persist(cmp.Or(persistRoot, root))
				}
			})
		}
	}
}

func (s *Store) runWorkflows(ctx context.Context, root string, b *workflowBatch, res *SyncResult) {
	initial := b.graph.snap
	var dispatched []dispatchedAgent
	apply := func(ctx context.Context, event workflow.EntityChange, a workflow.WorkflowAction, target string) ([]workflow.EntityChange, error) {
		var write EditResult
		var err error
		switch a.Type {
		case "agent_prompt":
			fn := s.workflowAgentRunner()
			if fn == nil {
				return nil, errors.New("agent runner unavailable")
			}
			out, runErr := fn(ctx, root, event, a)
			if runErr == nil && (out.Terminal != "" || out.Output != "" || out.Track != nil) {
				dispatched = append(dispatched, dispatchedAgent{causationID: event.CausationID, actionID: a.ID, res: out})
			}
			return nil, runErr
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
		dispatched = nil
		plan := workflow.Run(ctx, b.config, event, &b.graph, apply)
		if len(plan.Actions) > 0 {
			startTracking := s.attachDispatchedAgents(root, b.config, &plan, dispatched)
			hash := digest([]byte(initial.docs[initial.pathToID[event.Path]].content))
			s.activity.add(root, initial.revision, event.Path, hash, plan.Actions)
			startTracking()
		}
	}
	slices.Sort(res.Paths)
	res.Paths = slices.Compact(res.Paths)
}

func (s *Store) RunScheduledWorkflow(ctx context.Context, root, workflowID string, at time.Time) (workflow.WorkflowPlan, error) {
	return withVault(root, func(dir *os.Root, rules *Schema) (workflow.WorkflowPlan, error) {
		var empty workflow.WorkflowPlan
		raw, err := readWorkflowFile(dir)
		if err != nil || len(raw) == 0 {
			return empty, err
		}
		cfg, err := rules.parseWorkflows(raw)
		if err != nil {
			return empty, err
		}
		var title string
		for _, r := range cfg.Workflows {
			if r.ID == workflowID {
				title = cmp.Or(r.Name, r.ID)
				break
			}
		}
		if title == "" {
			return empty, fmt.Errorf("unknown scheduled workflow %q", workflowID)
		}
		snap, err := s.ensureFresh(ctx)
		if err != nil {
			return empty, err
		}
		graph := &workflowGraph{snap: snap, rules: rules}
		event := workflow.EntityChange{
			State: workflow.State{
				Path:       WorkflowsFilename,
				Title:      title,
				Properties: map[string]string{"date": at.Format("2006-01-02"), "time": at.Format("15:04")},
			},
			Scheduled:  true,
			WorkflowID: workflowID,
		}
		var dispatched []dispatchedAgent
		apply := func(ctx context.Context, ev workflow.EntityChange, a workflow.WorkflowAction, _ string) ([]workflow.EntityChange, error) {
			switch a.Type {
			case "agent_prompt":
				fn := s.workflowAgentRunner()
				if fn == nil {
					return nil, errors.New("agent runner unavailable")
				}
				out, runErr := fn(ctx, root, ev, a)
				if runErr == nil && (out.Terminal != "" || out.Output != "" || out.Track != nil) {
					dispatched = append(dispatched, dispatchedAgent{causationID: ev.CausationID, actionID: a.ID, res: out})
				}
				return nil, runErr
			case "exec":
				return nil, runWorkflowCommand(ctx, ev, a.Command)
			default:
				return nil, fmt.Errorf("unsupported scheduled action %q", a.Type)
			}
		}
		plan := workflow.Run(ctx, cfg, event, graph, apply)
		if len(plan.Actions) > 0 {
			startTracking := s.attachDispatchedAgents(root, cfg, &plan, dispatched)
			s.activity.add(root, snap.revision, WorkflowsFilename, digest(raw), plan.Actions)
			startTracking()
		}
		return plan, nil
	})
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
