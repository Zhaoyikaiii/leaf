package index

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
	"wuwei.local/app/internal/workflow"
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
		if p.pendingArchives[name] > 0 {
			continue
		}
		ch := p.changes[name]
		if ch.hash == "" || ch.hash == ch.previous || isWorkflowArchive(ch.note) {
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

const workflowArchiveKey = "wuwei_workflow_archive"
const workflowArchiveComment = "# " + workflowArchiveKey + ": true"

func isWorkflowArchive(note parsed) bool {
	for _, f := range note.fields {
		if normalizeKey(f.key) == workflowArchiveKey && f.value != nil && f.value.ShortTag() == "!!bool" && strings.EqualFold(f.value.Value, "true") {
			return true
		}
	}
	// Strict schemas may disallow new keys. Recognize the reserved YAML
	// comment only inside the frontmatter, never in an agent's output.
	header, _ := frontmatter(note.note.Content)
	for line := range strings.Lines(header) {
		if strings.TrimRight(line, "\r\n") == workflowArchiveComment {
			return true
		}
	}
	return false
}

type WorkflowAgentResult struct {
	Terminal  string
	Output    string
	Track     func(update func(status, output, errMsg string, done bool))
	SetPaused func(context.Context, bool) error
	// TrackContext is the lifetime of a tracker that outlives its dispatch request.
	TrackContext context.Context
}

type WorkflowAgentRunner func(ctx context.Context, root string, event workflow.EntityChange, action workflow.WorkflowAction) (WorkflowAgentResult, error)

// Each Run supplies one complete trace, including all descendant events.
type workflowTrace struct {
	Revision int64                     `json:"revision,omitempty"`
	Path     string                    `json:"path,omitempty"`
	Hash     string                    `json:"hash,omitempty"`
	Owner    workflowOwner             `json:"owner,omitzero"`
	Records  []workflow.WorkflowRecord `json:"records"`
}

// Each live trace gets a distinct token, even for Stores sharing one PID.
type workflowOwner struct {
	PID      int    `json:"pid"`
	Instance string `json:"instance"`
}

var activeOwners sync.Map // workflowOwner.Instance -> *sql.DB (nil for standalone activities)

func (owner workflowOwner) alive() bool {
	if owner.PID != os.Getpid() {
		return owner.PID > 0 && workflowProcessAlive(owner.PID)
	}
	value, ok := activeOwners.Load(owner.Instance)
	if !ok {
		return false
	}
	// Store.Close closes the writer. If the pool has drained, distinguish a
	// closed Store from an idle pool without waiting for a connection.
	if db := value.(*sql.DB); db != nil && db.Stats().OpenConnections == 0 {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := db.PingContext(ctx); err != nil && !errors.Is(err, context.Canceled) {
			activeOwners.Delete(owner.Instance)
			return false
		}
	}
	return true
}

type localWorkflowOwner struct {
	id      string
	spans   int
	cleanup runtime.Cleanup
}

type workflowActivity struct {
	saveMu, mu      sync.Mutex
	root            string
	loaded          bool
	loadErr         error
	snapshot        fs.FileInfo
	traces          []workflowTrace
	version         uint64
	dirty           map[runKey]uint64
	owners          map[runKey]*localWorkflowOwner
	skipped         scheduleSkips
	unsavedSkips    scheduleSkips
	pendingSkips    map[scheduleSlot]*skipReservation
	pendingArchives map[string]int // guarded by Store.checkedMu with other checked writes
	agentRunner     WorkflowAgentRunner
	controls        map[runKey]func(context.Context, bool) error
}

type runKey struct {
	workflowID, cause, span string
}

func recordKey(r workflow.WorkflowRecord) runKey {
	return runKey{r.WorkflowID, r.CausationID, r.ID}
}

func (a *workflowActivity) markChanged(r workflow.WorkflowRecord) {
	if a.dirty == nil {
		a.dirty = make(map[runKey]uint64)
	}
	a.version++
	a.dirty[recordKey(r)] = a.version
}

// Only callbacks for live dispatches in this store can control an agent.
// Persisted records and terminal addresses supplied by clients cannot.
func (s *Store) SetWorkflowRunPaused(ctx context.Context, workflowID, cause, span string, paused bool) error {
	s.activity.mu.Lock()
	control := s.activity.controls[runKey{workflowID, cause, span}]
	s.activity.mu.Unlock()
	if control == nil {
		return fmt.Errorf("%w: workflow action is not running", ErrInvalidEdit)
	}
	err := control(ctx, paused)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrInvalidEdit) {
		return fmt.Errorf("%w: %v", ErrInvalidEdit, err)
	}
	return err
}

// The engine also reports blocks (e.g. max_depth) without a live terminal.
func liveWorkflowRecord(r workflow.WorkflowRecord) bool {
	return r.FinishedAt == "" && (r.Status == "running" || r.Status == "paused" || (r.Status == "blocked" && r.Terminal != ""))
}

func deadWorkflowTrace(tr workflowTrace) bool {
	return slices.ContainsFunc(tr.Records, liveWorkflowRecord) && !tr.Owner.alive()
}

// Recover the snapshot being read, never queue a cached recovery as a local
// edit. A later read under the writer lock may already contain a completion.
func normalizeDeadPeerRuns(traces []workflowTrace, snapshotTime func() time.Time) {
	var fallback string
	for _, tr := range traces {
		if !deadWorkflowTrace(tr) {
			continue
		}
		for i := range tr.Records {
			r := &tr.Records[i]
			if !liveWorkflowRecord(*r) {
				continue
			}
			if r.Time == "" && fallback == "" {
				// Give legacy spans without a start time a stable finish time
				// across projection and the next locked write.
				fallback = snapshotTime().UTC().Format(time.RFC3339Nano)
			}
			r.Status, r.FinishedAt = "stopped", cmp.Or(r.Time, fallback)
		}
	}
}

type persistedWorkflowState struct {
	Traces          []workflowTrace    `json:"traces"`
	Skipped         scheduleSkips      `json:"skipped,omitempty"`
	PendingSkips    scheduleSkips      `json:"pending_skips,omitempty"`
	Fired           map[string]int64   `json:"fired,omitempty"`
	Released        map[string][]int64 `json:"released,omitempty"`
	needsCompaction bool
}

func (state persistedWorkflowState) effectiveSkips() scheduleSkips {
	if len(state.PendingSkips) == 0 {
		return state.Skipped
	}
	skips := maps.Clone(state.PendingSkips)
	maps.Copy(skips, state.Skipped)
	return skips
}

const (
	workflowRunsLimit      = 16 << 20
	workflowMigrationLimit = 64 << 20
)

func readWorkflowState(root string) (persistedWorkflowState, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return persistedWorkflowState{}, err
	}
	defer dir.Close()
	return loadWorkflowState(dir)
}

func loadWorkflowState(dir *os.Root) (persistedWorkflowState, error) {
	var state persistedWorkflowState
	raw, err := readWorkflowSnapshot(dir, WorkflowRunsFilename, workflowMigrationLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.needsCompaction = len(raw) > workflowRunsLimit
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) > 0 && raw[0] == '{':
		err = json.Unmarshal(raw, &state)
	case len(raw) > 0 && raw[0] == '[': // Legacy trace array.
		err = json.Unmarshal(raw, &state.Traces)
	default:
		err = ErrInvalidEdit
	}
	if err != nil {
		// Unmarshal can populate part of a snapshot before reporting a type error.
		return persistedWorkflowState{}, err
	}
	if state.needsCompaction {
		if _, err := trimWorkflowState(&state); err != nil {
			return persistedWorkflowState{}, err
		}
	}
	normalizeDeadPeerRuns(state.Traces, func() time.Time {
		if info, err := dir.Stat(WorkflowRunsFilename); err == nil {
			return info.ModTime()
		}
		return time.Now()
	})
	return state, nil
}

// The JSON representation groups minutes by workflow. Older vaults stored
// a single RFC3339 string per workflow instead of an array.
type scheduleSkips map[scheduleSlot]bool

func (skips scheduleSkips) MarshalJSON() ([]byte, error) {
	grouped := make(map[string][]string)
	for slot := range skips {
		grouped[slot.id] = append(grouped[slot.id], time.Unix(slot.minute, 0).UTC().Format(time.RFC3339))
	}
	for _, minutes := range grouped {
		slices.Sort(minutes)
	}
	return json.Marshal(grouped)
}

func (skips *scheduleSkips) UnmarshalJSON(raw []byte) error {
	var grouped map[string]json.RawMessage
	if err := json.Unmarshal(raw, &grouped); err != nil {
		return err
	}
	slots := make(scheduleSkips)
	for id, value := range grouped {
		if value[0] == '"' {
			value = append(append([]byte{'['}, value...), ']')
		}
		var minutes []time.Time
		if err := json.Unmarshal(value, &minutes); err != nil {
			return err
		}
		for _, at := range minutes {
			slots[scheduleSlot{id, at.Truncate(time.Minute).Unix()}] = true
		}
	}
	*skips = slots
	return nil
}

func (a *workflowActivity) ensureLoaded(root string) {
	if strings.TrimSpace(root) == "" {
		return
	}
	// SaveWorkflows can request a view with saveMu already held. In that
	// case the next activity write will compact the file.
	if compact, err := a.load(root); err == nil && compact && a.saveMu.TryLock() {
		defer a.saveMu.Unlock()
		// Re-read under the interprocess lock before replacing the legacy file.
		if err := a.save(root, nil); err != nil {
			log.Printf("compact workflow activity: %v", err)
		}
	}
}

func sameWorkflowSnapshot(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	// A peer can atomically replace a snapshot with one of the same size
	// within a single filesystem timestamp interval.
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// Preserve local changes across peer writes and repairs of unreadable files.
func (a *workflowActivity) load(root string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refreshLocked(root)
}

func (a *workflowActivity) refreshLocked(root string) (bool, error) {
	var state persistedWorkflowState
	var info fs.FileInfo
	dir, err := os.OpenRoot(root)
	if err == nil {
		defer dir.Close()
		// Stat before reading so a concurrent rename cannot label an older
		// snapshot with the new file's identity. A missing file is cacheable.
		info, err = dir.Lstat(WorkflowRunsFilename)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		if err == nil && a.loaded && a.root == root && a.loadErr == nil && sameWorkflowSnapshot(a.snapshot, info) {
			return false, nil
		}
		if err == nil && info != nil {
			state, err = loadWorkflowState(dir)
		}
	}

	if a.root != root {
		if a.root != "" {
			a.unsavedSkips = nil
			for key := range a.owners {
				a.releaseOwner(key)
			}
		}
		a.traces, a.dirty, a.skipped = nil, nil, nil
	}
	a.root, a.loaded, a.loadErr = root, true, err
	if err != nil {
		return false, err
	}
	a.snapshot = info
	a.mergeChanges(&state)
	a.traces, a.skipped = state.Traces, state.effectiveSkips()
	return state.needsCompaction, nil
}

func (a *workflowActivity) persist(root string) {
	// Serialize snapshots as well as writes so an older trace update cannot
	// overwrite a more recent skip or completion.
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	if root != "" {
		if err := a.save(root, nil); err != nil {
			log.Printf("save workflow activity: %v", err)
		}
	}
}

// SetWorkflowAcknowledged reviews complete runs, including their child spans,
// in one snapshot. An unknown or live run rejects the entire batch.
func (s *Store) SetWorkflowAcknowledged(root string, causes []string, acknowledged bool) error {
	if root == "" || len(causes) == 0 {
		return ErrInvalidEdit
	}
	found := make(map[string]bool, len(causes))
	for _, cause := range causes {
		if strings.TrimSpace(cause) == "" {
			return ErrInvalidEdit
		}
		found[cause] = false
	}
	a := &s.activity
	a.ensureLoaded(root)
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	return a.save(root, func(state *persistedWorkflowState) error {
		for _, trace := range state.Traces {
			for i := range trace.Records {
				r := &trace.Records[i]
				if _, selected := found[r.CausationID]; !selected {
					continue
				}
				if liveWorkflowRecord(*r) {
					return ErrInvalidEdit
				}
				found[r.CausationID] = true
				r.Acknowledged = acknowledged
			}
		}
		for _, ok := range found {
			if !ok {
				return ErrInvalidEdit
			}
		}
		return nil
	})
}

// The state and follow-up locks keep a stable inode across transactions.
func lockWorkflowFile(dir *os.Root, name string) (func(), error) {
	return waitWorkflowLock(name, func() (func(), error) {
		return tryWorkflowLock(dir, name)
	})
}

func waitWorkflowLock(name string, try func() (func(), error)) (func(), error) {
	deadline := time.Now().Add(35 * time.Second)
	for delay := 2 * time.Millisecond; ; delay = min(50*time.Millisecond, delay*2) {
		unlock, err := try()
		if err != nil || unlock != nil {
			return unlock, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("lock %s: %w", name, os.ErrDeadlineExceeded)
		}
		time.Sleep(delay)
	}
}

// A busy lock returns (nil, nil) with no open handle left behind.
func tryWorkflowLock(dir *os.Root, name string) (func(), error) {
	if err := dir.MkdirAll(".wuwei", 0755); err != nil {
		return nil, err
	}
	if info, err := dir.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, ErrInvalidEdit
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := dir.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	ok, err := tryVaultLock(f)
	if !ok {
		f.Close()
		return nil, err
	}
	return func() {
		if err := errors.Join(unlockVaultFile(f), f.Close()); err != nil {
			log.Printf("release %s: %v", name, err)
		}
	}, nil
}

// Overlay only locally changed spans. A cached snapshot may predate another
// writer's review, a completion, or eviction of a whole trace.
func (a *workflowActivity) mergeChanges(state *persistedWorkflowState) {
	if len(a.dirty) == 0 {
		return
	}
	existing := make(map[runKey]*workflow.WorkflowRecord)
	for _, tr := range state.Traces {
		for i, r := range tr.Records {
			existing[recordKey(r)] = &tr.Records[i]
		}
	}
	for _, tr := range a.traces {
		var added []workflow.WorkflowRecord
		for _, r := range tr.Records {
			key := recordKey(r)
			if _, ok := a.dirty[key]; !ok {
				continue
			}
			if prev := existing[key]; prev != nil {
				r.Acknowledged = prev.Acknowledged
				*prev = r
			} else {
				added = append(added, r)
			}
		}
		if len(added) > 0 {
			tr.Records = added
			state.Traces = append(state.Traces, tr)
		}
	}
	state.Traces = limitWorkflowTraces(state.Traces)
}

func limitWorkflowTraces(traces []workflowTrace) []workflowTrace {
	const maxTraces = 50
	for len(traces) > maxTraces {
		oldest := slices.IndexFunc(traces, func(t workflowTrace) bool {
			return !slices.ContainsFunc(t.Records, liveWorkflowRecord)
		})
		if oldest < 0 {
			break
		}
		traces = slices.Delete(traces, oldest, oldest+1)
	}
	return traces
}

func marshalWorkflowState(state persistedWorkflowState) ([]byte, error) {
	// Do not shorten the in-memory prompt used for a later archive.
	state.Traces = slices.Clone(state.Traces)
	for i := range state.Traces {
		state.Traces[i].Records = slices.Clone(state.Traces[i].Records)
	}
	return trimWorkflowState(&state)
}

func workflowTextPrefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func workflowTextTail(text string, limit int) string {
	start := max(0, len(text)-limit)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}

func trimWorkflowState(state *persistedWorkflowState) ([]byte, error) {
	const maxPrompt = 32 << 10
	var promptBytes int
	var largePrompts []*string
	for _, tr := range state.Traces {
		for j := range tr.Records {
			r := &tr.Records[j]
			r.Output = workflowTextTail(r.Output, 128<<10)
			promptBytes += len(r.Action.Prompt)
			if len(r.Action.Prompt) > maxPrompt && (!liveWorkflowRecord(*r) || state.needsCompaction) {
				largePrompts = append(largePrompts, &r.Action.Prompt)
			}
		}
	}
	// Preserve the original prompts if the snapshot already fits. Avoid
	// encoding an unbounded history when the prompt bytes alone exceed it.
	var raw []byte
	var err error
	if promptBytes < workflowRunsLimit || len(largePrompts) == 0 {
		raw, err = json.Marshal(state)
		if err != nil || len(raw) <= workflowRunsLimit {
			return raw, err
		}
	}
	if len(largePrompts) > 0 {
		for _, prompt := range largePrompts {
			*prompt = workflowTextPrefix(*prompt, maxPrompt)
		}
		raw, err = json.Marshal(state)
		if err != nil || len(raw) <= workflowRunsLimit {
			return raw, err
		}
	}
	// Count encoded bytes (including escaping) without re-encoding the
	// entire log for each eviction. Keep live traces and schedule metadata.
	size := len(raw)
	state.Traces = slices.DeleteFunc(state.Traces, func(tr workflowTrace) bool {
		if size <= workflowRunsLimit || slices.ContainsFunc(tr.Records, liveWorkflowRecord) {
			return false
		}
		b, _ := json.Marshal(tr)
		size -= len(b) + 1
		return true
	})
	raw, err = json.Marshal(state)
	if len(raw) > workflowRunsLimit && state.needsCompaction {
		// Legacy traces may be entirely live (including crashed agents).
		// Budget their text before recovery so we retain the span identities
		// and leave space for metadata even with six-byte JSON escapes.
		var spans int
		for _, tr := range state.Traces {
			spans += len(tr.Records)
		}
		limit := workflowRunsLimit / max(1, spans) / (4 * 6)
		for _, tr := range state.Traces {
			for i := range tr.Records {
				r := &tr.Records[i]
				r.Output = workflowTextTail(r.Output, limit)
				r.Action.Prompt = workflowTextPrefix(r.Action.Prompt, limit)
				r.Error = workflowTextPrefix(r.Error, limit)
			}
		}
		raw, err = json.Marshal(state)
	}
	if len(raw) > workflowRunsLimit {
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrInvalidEdit, WorkflowRunsFilename, workflowRunsLimit)
	}
	return raw, err
}

// Caller holds saveMu across snapshot, write and any in-memory commit.
func (a *workflowActivity) save(root string, patch func(*persistedWorkflowState) error) error {
	a.mu.Lock()
	root = cmp.Or(root, a.root)
	loadErr, sameRoot := a.loadErr, root == a.root
	a.mu.Unlock()
	if strings.TrimSpace(root) == "" || !sameRoot {
		return ErrInvalidEdit
	}
	if loadErr != nil {
		if _, err := a.load(root); err != nil {
			return fmt.Errorf("load %s: %w", WorkflowRunsFilename, err)
		}
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	unlock, err := lockWorkflowFile(dir, ".wuwei/.workflow-state.lock")
	if err != nil {
		return err
	}
	defer unlock()
	state, err := loadWorkflowState(dir)
	if err != nil {
		return err
	}

	a.mu.Lock()
	version := a.version
	a.mergeChanges(&state)
	// Retry direct SkipScheduledRun writes before applying a claim.
	if len(a.unsavedSkips) > 0 {
		if state.Skipped == nil {
			state.Skipped = make(scheduleSkips)
		}
		maps.Copy(state.Skipped, a.unsavedSkips)
	}
	a.mu.Unlock()
	if patch != nil {
		if err := patch(&state); err != nil {
			return err
		}
	}
	raw, err := marshalWorkflowState(state)
	if err != nil {
		return err
	}
	tmp, err := stageNote(dir, WorkflowRunsFilename, string(raw), 0644)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	if err := dir.Rename(tmp, WorkflowRunsFilename); err != nil {
		return err
	}
	// The vault lock still excludes other writers. A failed stat simply
	// forces the next reader to refresh the snapshot.
	info, _ := dir.Lstat(WorkflowRunsFilename)

	// Publish reviews only after rename. Replay updates that streamed while
	// writing, leaving those changes dirty for the next save.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.root == root {
		maps.DeleteFunc(a.dirty, func(_ runKey, v uint64) bool { return v <= version })
		a.mergeChanges(&state)
		a.snapshot = info
		a.traces = state.Traces
		a.skipped = state.effectiveSkips()
		a.unsavedSkips = nil
	}
	return nil
}

func (s *Store) EnsureWorkflowStateLoaded(root string) {
	s.activity.ensureLoaded(root)
}

type scheduleSlot struct {
	id     string
	minute int64
}

type skipReservation struct {
	done   chan struct{}
	refs   int
	keep   bool
	init   sync.Once
	unlock func()
	err    error
}

// Only this slot's lock may span dispatch, so trackers and other schedules
// can still save the vault state.
func (slot scheduleSlot) lock(root string) (func(), error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	// Serialize opening and removing transient slot files, never dispatch.
	// This lets different minutes proceed independently without accumulating
	// a permanent file for every tick. No waiter keeps an old inode open.
	const guard = ".wuwei/.workflow-slots.lock"
	name := fmt.Sprintf(".wuwei/.workflow-slot-%s-%d.lock", digest([]byte(slot.id)), slot.minute)
	unlock, err := waitWorkflowLock(name, func() (func(), error) {
		release, err := tryWorkflowLock(dir, guard)
		if release == nil {
			return nil, err
		}
		defer release()
		return tryWorkflowLock(dir, name)
	})
	if err != nil {
		dir.Close()
		return nil, err
	}
	return func() {
		defer dir.Close()
		release, err := lockWorkflowFile(dir, guard)
		unlock()
		if err == nil {
			defer release()
			_ = dir.Remove(name)
		}
	}, nil
}

// ReserveSkippedSchedule records a skip before dispatch. A scheduler waits for
// the slot lock, then honors even an unpromoted skip if the owner disappeared
// or could not save the result. Only the last unsuccessful caller rolls back.
func (s *Store) ReserveSkippedSchedule(workflowID string, at time.Time) (func(commit bool) error, error) {
	if workflowID == "" || at.IsZero() {
		return nil, ErrInvalidEdit
	}
	a := &s.activity
	slot := scheduleSlot{workflowID, at.Truncate(time.Minute).Unix()}
	a.mu.Lock()
	root := a.root
	if root == "" {
		a.mu.Unlock()
		return nil, ErrInvalidEdit
	}
	if a.pendingSkips == nil {
		a.pendingSkips = make(map[scheduleSlot]*skipReservation)
	}
	p := a.pendingSkips[slot]
	if p == nil {
		p = &skipReservation{done: make(chan struct{})}
		a.pendingSkips[slot] = p
	}
	p.refs++
	a.mu.Unlock()
	p.init.Do(func() {
		p.unlock, p.err = slot.lock(root)
		if p.err != nil {
			return
		}
		a.saveMu.Lock()
		defer a.saveMu.Unlock()
		p.err = a.save(root, func(state *persistedWorkflowState) error {
			// Skips belong to the workflow and minute, even across cron edits.
			// Check the locked snapshot in case a peer won the slot first.
			for key := range state.Fired {
				id, _, _ := strings.Cut(key, "\x00")
				if id == slot.id && state.claimed(key, slot.minute) {
					return fmt.Errorf("%w: scheduled run already claimed", ErrInvalidEdit)
				}
			}
			// A previous dispatch may have failed to promote this slot.
			// Rolling back this attempt must not undo that reservation.
			p.keep = state.PendingSkips[slot]
			if state.PendingSkips == nil {
				state.PendingSkips = make(scheduleSkips)
			}
			state.PendingSkips[slot] = true
			return nil
		})
	})
	if p.err != nil {
		a.finishSkippedSchedule(root, slot, p, false)
		return nil, p.err
	}
	var once sync.Once
	var err error
	return func(commit bool) error {
		once.Do(func() {
			err = a.finishSkippedSchedule(root, slot, p, commit)
		})
		return err
	}, nil
}

func (a *workflowActivity) finishSkippedSchedule(root string, slot scheduleSlot, p *skipReservation, commit bool) error {
	// Serialize the reference count decision with promotion. Even a failed
	// promotion must prevent a later rollback from erasing the pending skip.
	a.saveMu.Lock()
	a.mu.Lock()
	p.keep = p.keep || commit
	p.refs--
	last := p.refs == 0
	if last {
		delete(a.pendingSkips, slot)
	}
	a.mu.Unlock()
	var err error
	if p.err == nil && (commit || (last && !p.keep)) {
		err = a.save(root, func(state *persistedWorkflowState) error {
			delete(state.PendingSkips, slot)
			if commit {
				if state.Skipped == nil {
					state.Skipped = make(scheduleSkips)
				}
				state.Skipped[slot] = true
			}
			return nil
		})
	}
	a.saveMu.Unlock()
	if last {
		if p.unlock != nil {
			p.unlock()
		}
		close(p.done)
	}
	return err
}

func (s *Store) SkipScheduledRun(workflowID string, at time.Time) {
	if err := s.commitSkippedSchedule(workflowID, at); err != nil {
		log.Printf("save workflow skip: %v", err)
	}
}

func (s *Store) commitSkippedSchedule(workflowID string, at time.Time) error {
	if workflowID == "" || at.IsZero() {
		return ErrInvalidEdit
	}
	a := &s.activity
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	if a.unsavedSkips == nil {
		a.unsavedSkips = make(scheduleSkips)
	}
	a.unsavedSkips[scheduleSlot{workflowID, at.Truncate(time.Minute).Unix()}] = true
	root := a.root
	a.mu.Unlock()
	if root != "" {
		return a.save(root, nil)
	}
	return nil
}

func (s *Store) skippedSchedules() map[string]time.Time {
	s.activity.mu.Lock()
	defer s.activity.mu.Unlock()
	// The UI exposes one upcoming minute. Older slots still belong to
	// delayed ticks and must not conceal the next reservation.
	now := time.Now()
	next := make(map[string]time.Time)
	for _, slots := range []scheduleSkips{s.activity.skipped, s.activity.unsavedSkips} {
		for slot := range slots {
			at := time.Unix(slot.minute, 0)
			if prev, ok := next[slot.id]; at.After(now) && (!ok || at.Before(prev)) {
				next[slot.id] = at
			}
		}
	}
	return next
}

// ClaimScheduledRun atomically records this tick and consumes any matching skip.
// Only the first scheduler, and only an unskipped slot, may dispatch.
func (s *Store) ClaimScheduledRun(root, workflowID, cron string, minuteKey int64) bool {
	if root == "" || workflowID == "" || cron == "" {
		return false
	}
	s.activity.ensureLoaded(root)
	return s.processSchedule(scheduleSlot{workflowID, minuteKey}, cron)
}

func (s *Store) ConsumeSkippedSchedule(workflowID string, minuteUnix int64) bool {
	return s.processSchedule(scheduleSlot{workflowID, minuteUnix}, "")
}

// Fired is the legacy high-water mark for a workflow and cron. Store just
// the exceptions so releasing any minute leaves all other claims intact.
func (state persistedWorkflowState) claimed(key string, minute int64) bool {
	last, ok := state.Fired[key]
	return ok && minute <= last && !slices.Contains(state.Released[key], minute)
}

func (state *persistedWorkflowState) claim(key string, minute int64) bool {
	if state.claimed(key, minute) {
		return false
	}
	if last, ok := state.Fired[key]; ok && minute <= last {
		// A retry closes its own exception without moving the watermark.
		minutes := state.Released[key]
		i := slices.Index(minutes, minute)
		if len(minutes) == 1 {
			delete(state.Released, key)
		} else {
			state.Released[key] = slices.Delete(minutes, i, i+1)
		}
		return true
	}
	if state.Fired == nil {
		state.Fired = make(map[string]int64)
	}
	state.Fired[key] = minute
	// Drop inactive or edited schedules together with their retry history.
	for k, at := range state.Fired {
		if at < minute-86400 {
			delete(state.Fired, k)
			delete(state.Released, k)
		}
	}
	return true
}

// ReleaseScheduledClaim reopens only the tick that never dispatched.
func (s *Store) ReleaseScheduledClaim(root, workflowID, cron string, minuteKey int64) error {
	a := &s.activity
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	err := a.save(root, func(state *persistedWorkflowState) error {
		key := workflowID + "\x00" + cron
		if !state.claimed(key, minuteKey) {
			return errScheduleAlreadyHandled
		}
		if state.Released == nil {
			state.Released = make(map[string][]int64)
		}
		// Bound abandoned retries. Older minutes remain protected by Fired.
		const maxReleased = 64
		minutes := append(state.Released[key], minuteKey)
		slices.Sort(minutes)
		state.Released[key] = minutes[max(0, len(minutes)-maxReleased):]
		return nil
	})
	if errors.Is(err, errScheduleAlreadyHandled) {
		return nil
	}
	return err
}

// Without a cron this only consumes a skip and reports whether it matched.
func (s *Store) processSchedule(slot scheduleSlot, cron string) bool {
	a := &s.activity
	a.mu.Lock()
	for p := a.pendingSkips[slot]; p != nil; p = a.pendingSkips[slot] {
		a.mu.Unlock()
		<-p.done
		a.mu.Lock()
	}
	root := a.root
	if root == "" {
		defer a.mu.Unlock()
		skipped := a.unsavedSkips[slot]
		delete(a.unsavedSkips, slot)
		return skipped
	}
	a.mu.Unlock()

	// Never hold saveMu while waiting for a manual run to persist its skip.
	unlock, err := slot.lock(root)
	if err != nil {
		log.Printf("acquire workflow schedule: %v", err)
		return false
	}
	defer unlock()
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	var skipped bool
	err = a.save(root, func(state *persistedWorkflowState) error {
		if cron != "" {
			// Legacy ID-only watermarks cover every cron for this workflow.
			if state.claimed(slot.id, slot.minute) || !state.claim(slot.id+"\x00"+cron, slot.minute) {
				return errScheduleAlreadyHandled
			}
		}
		if state.Skipped[slot] || state.PendingSkips[slot] {
			skipped = true
			delete(state.Skipped, slot)
			delete(state.PendingSkips, slot)
		} else if cron == "" {
			return errScheduleAlreadyHandled
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, errScheduleAlreadyHandled) {
			log.Printf("persist workflow schedule: %v", err)
		}
		return false
	}
	if cron == "" {
		return skipped
	}
	return !skipped
}

var errScheduleAlreadyHandled = errors.New("workflow schedule already handled")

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

func (a *workflowActivity) registerOwner(db *sql.DB, records []workflow.WorkflowRecord) workflowOwner {
	local := &localWorkflowOwner{id: rand.Text()}
	if a.owners == nil {
		a.owners = make(map[runKey]*localWorkflowOwner)
	}
	for _, r := range records {
		if liveWorkflowRecord(r) {
			a.owners[recordKey(r)] = local
			local.spans++
		}
	}
	activeOwners.Store(local.id, db)
	// A tracker may disappear without a final callback during shutdown.
	local.cleanup = runtime.AddCleanup(local, func(id string) { activeOwners.Delete(id) }, local.id)
	return workflowOwner{PID: os.Getpid(), Instance: local.id}
}

func (a *workflowActivity) releaseOwner(key runKey) {
	if local := a.owners[key]; local != nil {
		delete(a.owners, key)
		local.spans--
		if local.spans == 0 {
			activeOwners.Delete(local.id)
			local.cleanup.Stop()
		}
	}
}

func (a *workflowActivity) add(root string, revision int64, name, hash string, records []workflow.WorkflowRecord) {
	a.addTrace(root, workflowTrace{Revision: revision, Path: name, Hash: hash, Records: records}, nil)
}

func (a *workflowActivity) addTrace(root string, trace workflowTrace, db *sql.DB, agents ...trackedAgent) {
	a.ensureLoaded(root)
	a.mu.Lock()
	a.root = cmp.Or(root, a.root)
	a.loaded = true
	// Publish controls and the corresponding running records in one critical section.
	for _, agent := range agents {
		if agent.res.SetPaused != nil {
			if a.controls == nil {
				a.controls = make(map[runKey]func(context.Context, bool) error)
			}
			a.controls[agent.key] = agent.res.SetPaused
		}
	}
	// Tracking can start before the caller has finished encoding the initial plan.
	trace.Records = slices.Clone(trace.Records)
	if slices.ContainsFunc(trace.Records, liveWorkflowRecord) {
		trace.Owner = a.registerOwner(db, trace.Records)
	}
	a.traces = append(a.traces, trace)
	a.traces = limitWorkflowTraces(a.traces)
	if a.root != "" {
		for _, r := range trace.Records {
			a.markChanged(r)
		}
	}
	persistRoot := a.root
	a.mu.Unlock()
	for _, agent := range agents {
		agent.res.Track(agent.update)
	}
	a.persist(persistRoot)
}

func (a *workflowActivity) updateRecord(key runKey, done bool, patch func(*workflow.WorkflowRecord)) (workflow.WorkflowRecord, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if done {
		delete(a.controls, key)
		a.releaseOwner(key)
	}
	for ti := len(a.traces) - 1; ti >= 0; ti-- {
		for ri := range a.traces[ti].Records {
			rec := &a.traces[ti].Records[ri]
			if rec.CausationID == key.cause && (key.span == "" || rec.ID == key.span) && (key.workflowID == "" || rec.WorkflowID == key.workflowID) {
				patch(rec)
				if !liveWorkflowRecord(*rec) {
					a.releaseOwner(recordKey(*rec))
				}
				if a.root != "" {
					a.markChanged(*rec)
				}
				return *rec, a.root, true
			}
		}
	}
	return workflow.WorkflowRecord{}, "", false
}

func (s *Store) UpdateWorkflowRecord(causationID, recordID string, patch func(*workflow.WorkflowRecord)) bool {
	_, _, ok := s.activity.updateRecord(runKey{cause: causationID, span: recordID}, false, patch)
	return ok
}

func (a *workflowActivity) recent() []workflow.WorkflowRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.ContainsFunc(a.traces, deadWorkflowTrace) {
		// A peer may have saved a normal completion since our last load.
		// Prefer it to inferring a crash from the cached running record.
		if a.root != "" {
			_, _ = a.refreshLocked(a.root)
		}
		snapshotTime := time.Now
		if a.snapshot != nil {
			snapshotTime = a.snapshot.ModTime
		}
		normalizeDeadPeerRuns(a.traces, snapshotTime)
	}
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
	workflowID  string
	causationID string
	actionID    string
	res         WorkflowAgentResult
}

type trackedAgent struct {
	key    runKey
	res    WorkflowAgentResult
	update func(status, output, errMsg string, done bool)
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

func shouldArchiveWorkflowRecord(rule workflow.WorkflowRule, rec workflow.WorkflowRecord) bool {
	if rule.Mode == "preview" || rule.Record == nil || strings.TrimSpace(rule.Record.Note) == "" {
		return false
	}
	switch rec.Status {
	case "planned", "preview", "running", "stopped":
		return false
	}
	return true
}

func (s *Store) archiveWorkflowRunNote(ctx context.Context, root string, rule workflow.WorkflowRule, rec workflow.WorkflowRecord) string {
	if ctx.Err() != nil || strings.TrimSpace(root) == "" || !shouldArchiveWorkflowRecord(rule, rec) {
		return ""
	}
	ioCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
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
	if allowProp(workflowArchiveKey) {
		fm.Content = append(fm.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: workflowArchiveKey},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"},
		)
	}

	fmBytes, err := yaml.Marshal(fm)
	if err != nil {
		return ""
	}
	var body strings.Builder
	body.WriteString("---\n")
	body.Write(fmBytes)
	if !allowProp(workflowArchiveKey) {
		body.WriteString(workflowArchiveComment + "\n")
	}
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
	// CreateNote reserves a name exclusively, including across concurrent runs.
	for n := 1; n <= 99; n++ {
		name := baseName + ".md"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.md", baseName, n)
		}
		notePath := path.Join(folder, name)
		batch, res, err := s.createWorkflowArchive(ioCtx, root, notePath, content)
		if errors.Is(err, ErrNoteExists) {
			continue
		}
		if err != nil {
			return ""
		}
		// A strict-lint scan can commit unrelated transitions. They belong
		// to the caller's lifetime, independent of the archive I/O deadline.
		cancel()
		if len(batch.events) > 0 {
			s.runWorkflows(ctx, root, &batch, &res)
		}
		return notePath
	}
	return ""
}

func (s *Store) createWorkflowArchive(ctx context.Context, root, name, content string) (workflowBatch, SyncResult, error) {
	a := &s.activity
	s.checkedMu.Lock()
	if a.pendingArchives == nil {
		a.pendingArchives = make(map[string]int)
	}
	a.pendingArchives[name]++
	s.checkedMu.Unlock()
	defer func() {
		s.checkedMu.Lock()
		defer s.checkedMu.Unlock()
		a.pendingArchives[name]--
		if a.pendingArchives[name] == 0 {
			delete(a.pendingArchives, name)
		}
	}()

	var batch workflowBatch
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: name, Content: &content}); err != nil {
		return batch, SyncResult{}, err
	}
	res, _ := s.scan(ctx, root, []string{name}, false, &batch)
	return batch, res, nil
}

// attachDispatchedAgents binds each successful dispatch to one span, publishes
// the entire trace, and starts its trackers before any synchronous note writes.
func (s *Store) attachDispatchedAgents(ctx context.Context, root string, cfg workflow.WorkflowConfig, trace workflowTrace, dispatched []dispatchedAgent) {
	var pending []trackedAgent
	matched := make([]bool, len(trace.Records))
	for _, d := range dispatched {
		// Non-scheduled events may omit WorkflowID. Apply and the plan use
		// the same order, including successful agents with no output.
		for i := range trace.Records {
			rec := &trace.Records[i]
			if matched[i] || rec.Action.Type != "agent_prompt" || rec.Status != "applied" || rec.Error != "" ||
				rec.Action.ID != d.actionID || rec.CausationID != d.causationID || (d.workflowID != "" && rec.WorkflowID != d.workflowID) {
				continue
			}
			matched[i] = true
			rec.Terminal = cmp.Or(d.res.Terminal, rec.Terminal)
			rec.Output = cmp.Or(d.res.Output, rec.Output)
			if d.res.Track != nil {
				rec.Status = "running"
				rec.DurationMS = 0
				rule, _ := workflowRuleByID(cfg, rec.WorkflowID)
				pending = append(pending, s.workflowTracker(ctx, root, rule, *rec, d.res))
			}
			break
		}
	}

	s.activity.addTrace(root, trace, s.db, pending...)
	seenSync := map[[2]string]bool{}
	for i := range trace.Records {
		rec := &trace.Records[i]
		key := [2]string{rec.CausationID, rec.WorkflowID}
		if seenSync[key] {
			continue
		}
		rule, ok := workflowRuleByID(cfg, rec.WorkflowID)
		if !ok || !shouldArchiveWorkflowRecord(rule, *rec) {
			continue
		}
		seenSync[key] = true
		if s.archiveWorkflowRecord(ctx, root, rule, rec) {
			s.activity.persist(root)
		}
	}
}

func (s *Store) workflowTracker(ctx context.Context, root string, rule workflow.WorkflowRule, rec workflow.WorkflowRecord, res WorkflowAgentResult) trackedAgent {
	ctx = cmp.Or(res.TrackContext, ctx)
	key := runKey{rec.WorkflowID, rec.CausationID, rec.ID}
	started, err := time.Parse(time.RFC3339Nano, rec.Time)
	if err != nil {
		started = time.Now()
	}
	var lastStatus string
	update := func(status, output, errMsg string, done bool) {
		var shouldPersist bool
		updated, persistRoot, ok := s.activity.updateRecord(key, done, func(r *workflow.WorkflowRecord) {
			r.Status = cmp.Or(status, r.Status)
			r.Output = cmp.Or(output, r.Output)
			if errMsg != "" || r.Status == "running" || r.Status == "applied" {
				r.Error = errMsg
			}
			r.DurationMS = time.Since(started).Milliseconds()
			if done && r.FinishedAt == "" {
				r.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
			shouldPersist = done || r.Status != lastStatus
			lastStatus = r.Status
		})
		if !ok {
			return
		}
		if done && updated.Status != "stopped" && ctx.Err() == nil && updated.NotePath == "" {
			s.archiveWorkflowRecord(ctx, root, rule, &updated)
		}
		if shouldPersist {
			s.activity.persist(persistRoot)
		}
	}
	return trackedAgent{key: key, res: res, update: update}
}

func (s *Store) archiveWorkflowRecord(ctx context.Context, root string, rule workflow.WorkflowRule, rec *workflow.WorkflowRecord) bool {
	notePath := s.archiveWorkflowRunNote(ctx, root, rule, *rec)
	if notePath == "" {
		return false
	}
	rec.NotePath = notePath
	return s.UpdateWorkflowRecord(rec.CausationID, rec.ID, func(r *workflow.WorkflowRecord) { r.NotePath = notePath })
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
			if runErr == nil {
				dispatched = append(dispatched, dispatchedAgent{workflowID: event.WorkflowID, causationID: event.CausationID, actionID: a.ID, res: out})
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
			hash := digest([]byte(initial.docs[initial.pathToID[event.Path]].content))
			trace := workflowTrace{Revision: initial.revision, Path: event.Path, Hash: hash, Records: plan.Actions}
			s.attachDispatchedAgents(ctx, root, b.config, trace, dispatched)
		}
	}
	slices.Sort(res.Paths)
	res.Paths = slices.Compact(res.Paths)
}

func (s *Store) RunScheduledWorkflow(ctx context.Context, root, workflowID string, at time.Time) (workflow.WorkflowPlan, error) {
	return s.runScheduledWorkflow(ctx, root, workflowID, "", at, false)
}

// RunScheduledWorkflowForCron checks the trigger against the same snapshot
// used to dispatch its actions. A tick may have waited on a reservation.
func (s *Store) RunScheduledWorkflowForCron(ctx context.Context, root, workflowID, expectedCron string, at time.Time) (workflow.WorkflowPlan, error) {
	return s.runScheduledWorkflow(ctx, root, workflowID, expectedCron, at, false)
}

// RunWorkflowNow dispatches one saved schedule without changing its automatic trigger.
func (s *Store) RunWorkflowNow(ctx context.Context, root, workflowID string, at time.Time) (workflow.WorkflowPlan, error) {
	return s.runScheduledWorkflow(ctx, root, workflowID, "", at, true)
}

func (s *Store) runScheduledWorkflow(ctx context.Context, root, workflowID, expectedCron string, at time.Time, manual bool) (workflow.WorkflowPlan, error) {
	if err := ctx.Err(); err != nil {
		return workflow.WorkflowPlan{}, err
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (workflow.WorkflowPlan, error) {
		var empty workflow.WorkflowPlan
		raw, err := readWorkflowFile(dir)
		if err != nil {
			return empty, err
		}
		cfg, err := rules.parseWorkflows(raw)
		if err != nil {
			return empty, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
		}
		var title string
		for i, r := range cfg.Workflows {
			if r.ID == workflowID && r.Trigger.Type == "schedule" {
				if expectedCron != "" && (r.Trigger.Cron != expectedCron || (r.Enabled != nil && !*r.Enabled)) {
					return empty, fmt.Errorf("%w: schedule changed for %q", ErrInvalidEdit, workflowID)
				}
				title = cmp.Or(r.Name, r.ID)
				if manual {
					cfg.Workflows[i].Enabled = nil
				}
				break
			}
		}
		if title == "" {
			return empty, fmt.Errorf("%w: unknown scheduled workflow %q", ErrInvalidEdit, workflowID)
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
		var started bool
		var dispatchErr error
		apply := func(ctx context.Context, ev workflow.EntityChange, a workflow.WorkflowAction, _ string) ([]workflow.EntityChange, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			switch a.Type {
			case "agent_prompt":
				fn := s.workflowAgentRunner()
				if fn == nil {
					return nil, errors.New("agent runner unavailable")
				}
				out, runErr := fn(ctx, root, ev, a)
				if runErr == nil || !errors.Is(runErr, ctx.Err()) {
					started = true
				} else {
					dispatchErr = runErr
				}
				if runErr == nil {
					dispatched = append(dispatched, dispatchedAgent{workflowID: ev.WorkflowID, causationID: ev.CausationID, actionID: a.ID, res: out})
				}
				return nil, runErr
			case "exec":
				started = true
				return nil, runWorkflowCommand(ctx, ev, a.Command)
			default:
				return nil, fmt.Errorf("unsupported scheduled action %q", a.Type)
			}
		}
		plan := workflow.Run(ctx, cfg, event, graph, apply)
		// Cancellation may also wrap a delivery error. Preserve both the
		// original error and action records for the scheduler's retry decision.
		if expectedCron != "" && !started && ctx.Err() != nil {
			return plan, cmp.Or(dispatchErr, ctx.Err())
		}
		if manual {
			for i := range plan.Actions {
				plan.Actions[i].Trigger = "manual: " + workflowID
			}
		}
		if len(plan.Actions) > 0 {
			trace := workflowTrace{Revision: snap.revision, Path: WorkflowsFilename, Hash: digest(raw), Records: plan.Actions}
			s.attachDispatchedAgents(ctx, root, cfg, trace, dispatched)
		}
		return plan, nil
	})
}

// Commands are disabled unless the operator pins this exact absolute binary
// outside the vault configuration. Never invoke a shell or interpolate argv.
func runWorkflowCommand(ctx context.Context, e workflow.EntityChange, command string) error {
	if !filepath.IsAbs(command) || command != os.Getenv("WUWEI_WORKFLOW_EXEC") {
		return errors.New("exec disabled: set WUWEI_WORKFLOW_EXEC to the exact absolute executable path")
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
