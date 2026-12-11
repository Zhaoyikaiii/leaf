// Package workflow builds task context and keeps workflow Markdown and its index in sync.
package workflow

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"theforest/cli/ent/note"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
)

type TaskContextBundle struct {
	Target             model.NoteSummary              `json:"target"`
	TargetHeadings     []model.HeadingSummary         `json:"target_headings"`
	Project            *model.NoteSummary             `json:"project"`
	Kanban             *model.NoteSummary             `json:"kanban"`
	Sprint             *model.NoteSummary             `json:"sprint"`
	SprintsInKanban    []model.NoteSummary            `json:"sprints_in_kanban"`
	TasksInSprint      []model.NoteSummary            `json:"tasks_in_sprint"`
	Rules              []model.NoteSummary            `json:"rules"`
	LatestHandoff      *model.NoteDetail              `json:"latest_handoff"`
	Handoffs           []model.NoteSummary            `json:"handoffs"`
	Evidence           []model.NoteSummary            `json:"evidence"`
	Approvals          []model.NoteSummary            `json:"approvals"`
	Dependencies       []model.NoteSummary            `json:"dependencies"`
	RelatedNotes       []model.NoteSummary            `json:"related_notes"`
	RecommendedNotes   []model.SemanticRecommendation `json:"recommended_notes,omitempty"`
	SuggestedNextFiles []string                       `json:"suggested_next_files"`
}

type RecordEvidenceInput struct {
	TaskID    string   `json:"task_id"`
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Producer  string   `json:"producer"`
	Command   string   `json:"command"`
	Result    string   `json:"result"`
	Summary   string   `json:"summary"`
	Output    string   `json:"output"`
	Artifacts []string `json:"artifacts"`
}

type CreateHandoffInput struct {
	TaskID      string   `json:"task_id"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	FromAgent   string   `json:"from_agent"`
	ToAgent     string   `json:"to_agent"`
	Completed   []string `json:"completed"`
	Blockers    []string `json:"blockers"`
	NextSteps   []string `json:"next_steps"`
	NextFiles   []string `json:"next_files"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type RequestApprovalInput struct {
	TaskID      string   `json:"task_id"`
	Reviewer    string   `json:"reviewer"`
	Summary     string   `json:"summary"`
	EvidenceIDs []string `json:"evidence_ids"`
	Checklist   []string `json:"checklist"`
}

type ApprovalDecisionInput struct {
	TaskOrApprovalID string `json:"task_or_approval_id"`
	Decision         string `json:"decision"`
	ReviewRevision   string `json:"review_revision,omitempty"`
	Reviewer         string `json:"reviewer"`
	Comment          string `json:"comment"`
	UpdateTaskStatus bool   `json:"update_task_status"`
}

type MutationResult struct {
	AutoApproved bool             `json:"auto_approved,omitempty"`
	NoteID       string           `json:"note_id"`
	RelPath      string           `json:"rel_path"`
	Kind         model.NodeKind   `json:"kind"`
	Sync         model.SyncReport `json:"sync"`
}

type NoteContentResult struct {
	Note    model.NoteSummary `json:"note"`
	Section *string           `json:"section"`
	Content string            `json:"content"`
}

func getNote(ctx context.Context, st *store.Store, identifier string) (*model.NoteDetail, error) {
	n, err := st.GetNote(ctx, identifier)
	if err == nil && n == nil {
		err = fmt.Errorf("note %q not found", identifier)
	}
	return n, err
}

// ReadNoteContent reads the working copy, including any edits made after indexing.
func ReadNoteContent(ctx context.Context, vaultRoot string, st *store.Store, identifier string, section string) (NoteContentResult, error) {
	n, err := getNote(ctx, st, identifier)
	if err != nil {
		return NoteContentResult{}, err
	}
	raw, err := readVaultFile(vaultRoot, n.RelPath)
	if err != nil {
		return NoteContentResult{}, err
	}
	result := NoteContentResult{Note: n.NoteSummary, Content: string(raw)}
	if section != "" {
		content, found, err := parser.ExtractSection(result.Content, section)
		if err != nil {
			return NoteContentResult{}, err
		}
		if !found {
			return NoteContentResult{}, fmt.Errorf("section %q not found in %s", section, n.RelPath)
		}
		result.Section, result.Content = &section, content
	}
	return result, nil
}

// linkedNotes selects actual edge endpoints by record key. Display IDs can be duplicated.
// Iterating the graph's nodes retains path order and deduplicates parallel edges.
func linkedNotes(g model.GraphResult, relation model.RelationKind, kind model.NodeKind, outgoing bool) []model.NoteSummary {
	keys := make(map[string]bool)
	for _, edge := range g.Edges {
		from, to := edge.FromKey, edge.ToKey
		if !outgoing {
			from, to = to, from
		}
		if edge.Relation == relation && from == g.Root.RecordKey && from != to {
			keys[to] = true
		}
	}
	result := []model.NoteSummary{}
	for _, n := range g.Nodes {
		if keys[n.RecordKey] && n.Kind == kind {
			result = append(result, n)
		}
	}
	return result
}

func firstNote(notes []model.NoteSummary) *model.NoteSummary {
	if len(notes) == 0 {
		return nil
	}
	return &notes[0]
}

func latestHandoff(ctx context.Context, st *store.Store, handoffs []model.NoteSummary) (*model.NoteDetail, error) {
	if len(handoffs) == 0 {
		return nil, nil
	}
	// Summaries arrive in path order, so the later path wins a tie.
	var latest time.Time
	var winner string
	for _, h := range handoffs {
		date := model.WorkflowDate(h.Kind, h.CreatedAt, h.UpdatedAt, h.Headings, h.Summary)
		if winner == "" || !date.Before(latest) {
			latest, winner = date, h.RelPath
		}
	}
	return getNote(ctx, st, winner)
}

// BuildTaskContext gathers a task, sprint or kanban's immediate neighbors and latest handoff.
func BuildTaskContext(ctx context.Context, st *store.Store, identifier string) (TaskContextBundle, error) {
	g, err := st.GraphNeighbors(ctx, identifier, 1)
	if err != nil {
		return TaskContextBundle{}, err
	}
	switch g.Root.Kind {
	case model.NodeKindTask, model.NodeKindSprint, model.NodeKindKanban:
	default:
		return TaskContextBundle{}, fmt.Errorf("expected a task, sprint or kanban, %q is %s", identifier, g.Root.Kind)
	}
	b := TaskContextBundle{
		Target: g.Root, TargetHeadings: g.Root.Headings,
		Project:         firstNote(linkedNotes(g, model.RelationBelongsTo, model.NodeKindProject, true)),
		Kanban:          firstNote(linkedNotes(g, model.RelationBelongsTo, model.NodeKindKanban, true)),
		Sprint:          firstNote(linkedNotes(g, model.RelationBelongsTo, model.NodeKindSprint, true)),
		SprintsInKanban: []model.NoteSummary{},
		TasksInSprint:   []model.NoteSummary{},
		Rules:           linkedNotes(g, model.RelationGovernedBy, model.NodeKindRule, true),
		Handoffs:        linkedNotes(g, model.RelationHandedOffBy, model.NodeKindHandoff, true),
		Evidence:        linkedNotes(g, model.RelationEvidencedBy, model.NodeKindEvidence, true),
		Approvals:       linkedNotes(g, model.RelationReviewedBy, model.NodeKindApproval, true),
		Dependencies:    linkedNotes(g, model.RelationDependsOn, model.NodeKindTask, true),
		RelatedNotes:    []model.NoteSummary{},
	}
	switch g.Root.Kind {
	case model.NodeKindKanban:
		b.SprintsInKanban = linkedNotes(g, model.RelationBelongsTo, model.NodeKindSprint, false)
	case model.NodeKindSprint:
		b.TasksInSprint = linkedNotes(g, model.RelationBelongsTo, model.NodeKindTask, false)
	}
	b.LatestHandoff, err = latestHandoff(ctx, st, b.Handoffs)
	if err != nil {
		return TaskContextBundle{}, err
	}
	listed := map[string]bool{g.Root.RecordKey: true}
	for _, n := range []*model.NoteSummary{b.Project, b.Kanban, b.Sprint} {
		if n != nil {
			listed[n.RecordKey] = true
		}
	}
	for _, group := range [][]model.NoteSummary{b.SprintsInKanban, b.TasksInSprint, b.Rules, b.Handoffs, b.Evidence, b.Approvals, b.Dependencies} {
		for _, n := range group {
			listed[n.RecordKey] = true
		}
	}
	for _, n := range g.Nodes {
		if !listed[n.RecordKey] {
			b.RelatedNotes = append(b.RelatedNotes, n)
			listed[n.RecordKey] = true
		}
	}
	if g.Root.Kind == model.NodeKindTask {
		b.RecommendedNotes, err = st.RecommendNotes(ctx, g.Root, listed)
		if err != nil {
			return TaskContextBundle{}, err
		}
	}
	seen := make(map[string]bool)
	suggest := func(p string) {
		if !seen[p] {
			seen[p] = true
			b.SuggestedNextFiles = append(b.SuggestedNextFiles, p)
		}
	}
	if b.LatestHandoff != nil {
		for _, p := range b.LatestHandoff.NextFiles {
			suggest(p)
		}
	}
	for _, n := range b.Approvals {
		if n.Decision != nil && *n.Decision == model.ApprovalPending {
			suggest(n.RelPath)
		}
	}
	suggest(g.Root.RelPath)
	return b, nil
}

func taskGraph(ctx context.Context, st *store.Store, identifier string) (model.GraphResult, error) {
	g, err := st.GraphNeighbors(ctx, identifier, 1)
	if err == nil && g.Root.Kind != model.NodeKindTask {
		err = fmt.Errorf("%q is not a task", identifier)
	}
	return g, err
}

func readVaultFile(vaultRoot, rel string) ([]byte, error) {
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(filepath.FromSlash(rel))
}

// A user may have edited the body since indexing. Use that body, but refuse
// to change a note that now identifies a different entity or task.
func readCurrent(root string, keys model.FrontmatterKeys, n model.NoteSummary) (string, error) {
	raw, err := readVaultFile(root, n.RelPath)
	if err != nil {
		return "", err
	}
	if parser.SHA256Hex(raw) != n.ContentHash {
		current, err := parser.ParseMarkdown(n.RelPath, string(raw), keys)
		if err != nil {
			return "", err
		}
		if current.NoteID != n.NoteID || current.Kind != n.Kind || !sameString(current.Task, n.Task) {
			return "", fmt.Errorf("identity or task link changed in %s; sync the vault and retry", n.RelPath)
		}
	}
	return string(raw), nil
}

func sameString(a, b *string) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

type evidenceSet struct {
	notes  []model.NoteSummary
	passed []model.NoteSummary
	failed bool
}

func resolveEvidence(ctx context.Context, root string, keys model.FrontmatterKeys, st *store.Store, g model.GraphResult, ids []string, checkResults bool) (evidenceSet, error) {
	var evidence []model.NoteSummary
	if len(ids) == 0 {
		evidence = linkedNotes(g, model.RelationEvidencedBy, model.NodeKindEvidence, true)
	} else {
		seen := make(map[string]bool)
		for _, id := range ids {
			n, err := getNote(ctx, st, id)
			if err != nil {
				return evidenceSet{}, fmt.Errorf("resolve evidence: %w", err)
			}
			if n.Kind != model.NodeKindEvidence {
				return evidenceSet{}, fmt.Errorf("%q is %s, expected evidence", id, n.Kind)
			}
			if !seen[n.RecordKey] {
				evidence = append(evidence, n.NoteSummary)
				seen[n.RecordKey] = true
			}
		}
	}
	set := evidenceSet{notes: evidence}
	for _, n := range evidence {
		raw, err := readCurrent(root, keys, n)
		if err != nil {
			return evidenceSet{}, err
		}
		if checkResults {
			result, err := parser.EvidenceResult(raw, keys.ResultKey)
			if err != nil {
				return evidenceSet{}, fmt.Errorf("read evidence %s: %w", n.RelPath, err)
			}
			switch result {
			case "passed":
				set.passed = append(set.passed, n)
			case "failed", "fail", "error":
				set.failed = true
			}
		}
	}
	return set, nil
}

// IDs make portable frontmatter references. If an ID has multiple owners or is
// interpreted as another note's path by the index, use the specific vault path.
func workflowRefs(ctx context.Context, st *store.Store, notes []model.NoteSummary) ([]string, error) {
	ids := make([]string, len(notes))
	paths := make([]string, len(notes))
	for i, n := range notes {
		ids[i], paths[i] = n.NoteID, parser.NormalizeRelPath(n.NoteID)
	}
	rows, err := st.Ent().Note.Query().Where(note.Or(note.NoteIDIn(ids...), note.RelPathIn(paths...))).
		Select(note.FieldNoteID, note.FieldRelPath).All(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	occupied := make(map[string]bool)
	for _, row := range rows {
		counts[row.NoteID]++
		occupied[row.RelPath] = true
	}
	for i, id := range ids {
		if counts[id] > 1 || (occupied[paths[i]] && paths[i] != notes[i].RelPath) ||
			strings.HasPrefix(id, "[[") || strings.HasPrefix(id, "./") || strings.HasPrefix(id, "../") {
			ids[i] = notes[i].RelPath
		}
	}
	return ids, nil
}

func numberedSibling(ctx context.Context, root string, st *store.Store, task model.NoteSummary, kind model.NodeKind, prefix, id string) (string, string, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", "", err
	}
	defer dir.Close()
	if id != "" {
		id = strings.TrimSpace(id)
		if id == "" {
			return "", "", errors.New("note ID is blank")
		}
		n, err := st.GetNote(ctx, id)
		if err != nil {
			return "", "", err
		}
		if n != nil {
			return "", "", fmt.Errorf("note ID %q is already in use", id)
		}
	}
	for i := 1; ; i++ {
		rel := path.Join(path.Dir(task.RelPath), fmt.Sprintf("%s-%02d.md", kind, i))
		_, err := dir.Lstat(filepath.FromSlash(rel))
		if err == nil {
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", "", err
		}
		if id != "" {
			return id, rel, nil
		}
		candidate := fmt.Sprintf("%s-%s-%02d", prefix, task.NoteID, i)
		n, err := st.GetNote(ctx, candidate)
		if err != nil {
			return "", "", err
		}
		if n == nil {
			return candidate, rel, nil
		}
	}
}

func siblingFields(keys model.FrontmatterKeys, taskRef string, kind model.NodeKind, id, title string) map[string]any {
	return map[string]any{
		keys.KindKey: kind, keys.IDKey: id, keys.TaskKey: taskRef, keys.TagsKey: []string{string(kind)}, keys.TitleKey: title,
	}
}

func newDocument(fields map[string]any, body string) (string, error) {
	header, err := yaml.Marshal(fields)
	if err != nil {
		return "", err
	}
	return "---\n" + string(header) + "---\n" + body, nil
}

func writeList(body *strings.Builder, heading, prefix string, items []string) {
	fmt.Fprintf(body, "\n## %s\n\n", heading)
	for _, item := range items {
		fmt.Fprintf(body, "%s%s\n", prefix, item)
	}
}

// Both paths are vault-relative. Escape each segment so spaces, literal '#',
// parentheses and percent signs survive a Markdown/URL round trip.
func noteLink(from string, to model.NoteSummary) (string, error) {
	rel, err := filepath.Rel(filepath.Dir(filepath.FromSlash(from)), filepath.FromSlash(to.RelPath))
	if err != nil {
		return "", err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	// A colon in the first segment could otherwise look like a URL scheme.
	escapeReserved := strings.NewReplacer("&", "%26", ":", "%3A")
	for i, part := range parts {
		parts[i] = escapeReserved.Replace(url.PathEscape(part))
	}
	label := strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(to.NoteID)
	return fmt.Sprintf("[%s](%s)", label, strings.Join(parts, "/")), nil
}

func writeNoteLinks(body *strings.Builder, heading, from string, notes []model.NoteSummary) error {
	links := make([]string, 0, len(notes))
	for _, n := range notes {
		link, err := noteLink(from, n)
		if err != nil {
			return err
		}
		links = append(links, link)
	}
	writeList(body, heading, "- ", links)
	return nil
}

type fileEdit struct {
	relPath string
	before  *string // nil means create exclusively
	after   string
}

// Replace existing files via a sibling temporary file. A short write or a
// failed close leaves the original version intact.
func replaceFile(root *os.Root, filename, before, after string) error {
	info, err := root.Lstat(filename)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filename)
	}
	tmpName := filepath.Join(filepath.Dir(filename), ".workflow-"+rand.Text()+".tmp")
	tmp, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(tmpName)
	if err = tmp.Chmod(info.Mode().Perm()); err == nil {
		_, err = io.WriteString(tmp, after)
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	current, err := root.ReadFile(filename)
	if err != nil {
		return err
	}
	if string(current) != before {
		return fmt.Errorf("concurrent edit to %s", filename)
	}
	return root.Rename(tmpName, filename)
}

func (edit fileEdit) apply(root *os.Root) error {
	filename := filepath.FromSlash(edit.relPath)
	if edit.before != nil {
		return replaceFile(root, filename, *edit.before, edit.after)
	}
	f, err := root.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, edit.after)
	if err := errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, root.Remove(filename))
	}
	return nil
}

func (edit fileEdit) restore(root *os.Root) error {
	filename := filepath.FromSlash(edit.relPath)
	if edit.before != nil {
		return replaceFile(root, filename, edit.after, *edit.before)
	}
	current, err := root.ReadFile(filename)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(current) != edit.after {
		return fmt.Errorf("concurrent edit to %s", filename)
	}
	return root.Remove(filename)
}

func saveAndSync(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store, id string, kind model.NodeKind, edits ...fileEdit) (MutationResult, error) {
	report, err := applyAndSync(ctx, root, cfg, st, edits)
	if err != nil {
		if !errors.Is(err, store.ErrIndexCommitted) {
			return MutationResult{}, err
		}
		err = fmt.Errorf("%s saved to %s: %w", id, edits[0].relPath, err)
	}
	return MutationResult{NoteID: id, RelPath: edits[0].relPath, Kind: kind, Sync: report}, err
}

func applyAndSync(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store, edits []fileEdit) (model.SyncReport, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return model.SyncReport{}, err
	}
	defer dir.Close()
	applied := 0
	for _, edit := range edits {
		if err = ctx.Err(); err != nil {
			break
		}
		if err = edit.apply(dir); err != nil {
			break
		}
		applied++
	}
	if err == nil {
		var report model.SyncReport
		report, err = st.SyncVault(ctx, root, cfg, false)
		if err == nil || errors.Is(err, store.ErrIndexCommitted) {
			return report, err
		}
	}
	// Only failures before commit roll back the index. Restore just the files
	// this operation applied, even if the caller's context has been cancelled.
	for _, edit := range slices.Backward(edits[:applied]) {
		if restoreErr := edit.restore(dir); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore %s: %w", edit.relPath, restoreErr))
		}
	}
	return model.SyncReport{}, err
}

func timestamp() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// RecordEvidence writes a numbered evidence note alongside its task.
func RecordEvidence(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, in RecordEvidenceInput) (MutationResult, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, vaultRoot)
	if err != nil {
		return MutationResult{}, err
	}
	defer unlock()

	g, err := taskGraph(ctx, st, in.TaskID)
	if err != nil {
		return MutationResult{}, err
	}
	task, keys := g.Root, cfg.Schema.Frontmatter
	if _, err := readCurrent(vaultRoot, keys, task); err != nil {
		return MutationResult{}, err
	}
	id, rel, err := numberedSibling(ctx, vaultRoot, st, task, model.NodeKindEvidence, "EV", in.ID)
	if err != nil {
		return MutationResult{}, err
	}
	refs, err := workflowRefs(ctx, st, []model.NoteSummary{task})
	if err != nil {
		return MutationResult{}, err
	}
	title := in.Title
	if title == "" {
		title = "Verification evidence for " + task.NoteID
	}
	fields := siblingFields(keys, refs[0], model.NodeKindEvidence, id, title)
	now := timestamp()
	fields[keys.CreatedAtKey] = now
	fields[keys.ProducerKey], fields[keys.CommandKey] = in.Producer, in.Command
	fields[keys.ResultKey], fields[keys.ArtifactsKey] = in.Result, in.Artifacts
	var body strings.Builder
	fmt.Fprintf(&body, "\n# %s\n\n## Summary\n\n%s\n", title, in.Summary)
	fmt.Fprintf(&body, "\n- Recorded at: %s\n- Run by: %s\n- Result: %s\n", now, in.Producer, in.Result)
	if in.Command != "" {
		fmt.Fprintf(&body, "\n## Command\n\n    %s\n", strings.ReplaceAll(in.Command, "\n", "\n    "))
	}
	if in.Output != "" {
		body.WriteString("\n## Output\n\n")
		// An indented code block can also contain output with Markdown fences.
		for line := range strings.SplitSeq(strings.TrimSuffix(in.Output, "\n"), "\n") {
			fmt.Fprintf(&body, "    %s\n", line)
		}
	}
	if len(in.Artifacts) != 0 {
		writeList(&body, "Artifacts", "- ", in.Artifacts)
	}
	content, err := newDocument(fields, body.String())
	if err != nil {
		return MutationResult{}, err
	}
	return saveAndSync(ctx, vaultRoot, cfg, st, id, model.NodeKindEvidence, fileEdit{relPath: rel, after: content})
}

// CreateHandoff records the task's progress and links to the evidence available to the next agent.
func CreateHandoff(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, in CreateHandoffInput) (MutationResult, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, vaultRoot)
	if err != nil {
		return MutationResult{}, err
	}
	defer unlock()

	g, err := taskGraph(ctx, st, in.TaskID)
	if err != nil {
		return MutationResult{}, err
	}
	task, keys := g.Root, cfg.Schema.Frontmatter
	if _, err := readCurrent(vaultRoot, keys, task); err != nil {
		return MutationResult{}, err
	}
	evidence, err := resolveEvidence(ctx, vaultRoot, keys, st, g, in.EvidenceIDs, false)
	if err != nil {
		return MutationResult{}, err
	}
	id, rel, err := numberedSibling(ctx, vaultRoot, st, task, model.NodeKindHandoff, "HO", in.ID)
	if err != nil {
		return MutationResult{}, err
	}
	refs, err := workflowRefs(ctx, st, append([]model.NoteSummary{task}, evidence.notes...))
	if err != nil {
		return MutationResult{}, err
	}
	title := in.Title
	if title == "" {
		title = "Handoff for " + task.NoteID
	}
	fields := siblingFields(keys, refs[0], model.NodeKindHandoff, id, title)
	now := timestamp()
	fields[keys.CreatedAtKey] = now
	fields[keys.FromAgentKey], fields[keys.ToAgentKey] = in.FromAgent, in.ToAgent
	fields[keys.NextFilesKey] = in.NextFiles
	fields[keys.EvidenceKey], fields[keys.StatusKey] = refs[1:], "ready"
	var body strings.Builder
	fmt.Fprintf(&body, "\n# %s\n", title)
	writeList(&body, "Completed work", "- ", in.Completed)
	writeList(&body, "Blockers and risks", "- ", in.Blockers)
	writeList(&body, "Next steps", "- ", in.NextSteps)
	if len(in.NextFiles) != 0 {
		writeList(&body, "Files to read first", "- ", in.NextFiles)
	}
	if err := writeNoteLinks(&body, "Related evidence", rel, evidence.notes); err != nil {
		return MutationResult{}, err
	}
	fmt.Fprintf(&body, "\n## Handoff time · %s\n", now)
	content, err := newDocument(fields, body.String())
	if err != nil {
		return MutationResult{}, err
	}
	return saveAndSync(ctx, vaultRoot, cfg, st, id, model.NodeKindHandoff, fileEdit{relPath: rel, after: content})
}

func approvalForTask(g model.GraphResult) (*model.NoteSummary, error) {
	approvals := linkedNotes(g, model.RelationReviewedBy, model.NodeKindApproval, true)
	if len(approvals) <= 1 {
		return firstNote(approvals), nil
	}
	sibling := path.Join(path.Dir(g.Root.RelPath), "approval.md")
	for _, n := range approvals {
		if n.RelPath == sibling {
			return &n, nil
		}
	}
	return nil, fmt.Errorf("task %q has multiple approvals; specify an approval path", g.Root.NoteID)
}

func taskStatusEdit(root string, keys model.FrontmatterKeys, task model.NoteSummary, status string) (fileEdit, error) {
	before, err := readCurrent(root, keys, task)
	if err != nil {
		return fileEdit{}, err
	}
	after, err := parser.UpdateFrontmatterFields(before, map[string]any{keys.StatusKey: status})
	return fileEdit{relPath: task.RelPath, before: &before, after: after}, err
}

func availableApprovalID(ctx context.Context, st *store.Store, taskID string) (string, error) {
	base := "APR-" + taskID
	id := base
	for i := 2; ; i++ {
		n, err := st.GetNote(ctx, id)
		if err != nil || n == nil {
			return id, err
		}
		id = fmt.Sprintf("%s-%02d", base, i)
	}
}

func autoApproveTags(policy model.AutoApproveConfig, tags []string) []string {
	if !policy.Enabled {
		return nil
	}
	var allowed []string
	for _, tag := range tags {
		matches := func(candidate string) bool { return strings.EqualFold(tag, strings.TrimSpace(candidate)) }
		if slices.ContainsFunc(policy.DeniedTags, matches) {
			return nil
		}
		if slices.ContainsFunc(policy.AllowedTags, matches) {
			allowed = append(allowed, tag)
		}
	}
	return allowed
}

// RequestApproval validates all evidence before preparing either the approval or task edit.
func RequestApproval(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, in RequestApprovalInput) (MutationResult, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, vaultRoot)
	if err != nil {
		return MutationResult{}, err
	}
	defer unlock()

	policy := cfg.Workflow.AutoApprove
	if policy.Enabled {
		// CLI callers may have edited risk tags or added failed evidence since the last sync.
		// Policy reads Markdown metadata. The final sync fills in embeddings.
		if _, err := st.SyncVault(store.DeferEmbeddings(ctx), vaultRoot, cfg, false); err != nil {
			return MutationResult{}, err
		}
	}
	g, err := taskGraph(ctx, st, in.TaskID)
	if err != nil {
		return MutationResult{}, err
	}
	task, keys := g.Root, cfg.Schema.Frontmatter
	tags := autoApproveTags(policy, task.Tags)
	evidence, err := resolveEvidence(ctx, vaultRoot, keys, st, g, in.EvidenceIDs, len(tags) > 0)
	if err != nil {
		return MutationResult{}, err
	}
	if len(evidence.notes) == 0 {
		return MutationResult{}, fmt.Errorf("approval requires evidence for task %q", task.NoteID)
	}
	autoApproved := len(tags) > 0 && (!policy.RequirePassedEvidence || len(evidence.passed) > 0 && !evidence.failed)
	decision, status := model.ApprovalPending, cfg.Kanban.ApprovalRequestState
	reviewer := strings.TrimSpace(in.Reviewer)
	if autoApproved {
		decision, status = model.ApprovalApproved, cfg.Kanban.ApprovedTaskStatus
		if reviewer == "" {
			reviewer = "auto-approve"
		}
	}
	taskEdit, err := taskStatusEdit(vaultRoot, keys, task, status)
	if err != nil {
		return MutationResult{}, err
	}
	if autoApproved && parser.SHA256Hex([]byte(*taskEdit.before)) != task.ContentHash {
		return MutationResult{}, fmt.Errorf("task %s changed during auto-approval; retry the request", task.RelPath)
	}
	refs, err := workflowRefs(ctx, st, append([]model.NoteSummary{task}, evidence.notes...))
	if err != nil {
		return MutationResult{}, err
	}
	approval, err := approvalForTask(g)
	if err != nil {
		return MutationResult{}, err
	}
	now := timestamp()
	var id string
	var edit fileEdit
	var body strings.Builder
	fields := map[string]any{keys.DecisionKey: decision, keys.EvidenceKey: refs[1:], keys.UpdatedAtKey: now}
	if reviewer != "" {
		fields[keys.ReviewerKey] = reviewer
	}
	rules := linkedNotes(g, model.RelationGovernedBy, model.NodeKindRule, true)
	if len(rules) > 0 {
		ruleRefs, err := workflowRefs(ctx, st, rules)
		if err != nil {
			return MutationResult{}, err
		}
		fields[keys.RulesKey] = ruleRefs
	} else if approval != nil {
		// A resubmission replaces any rules attached to the previous request.
		fields[keys.RulesKey] = []string{}
	}
	if approval == nil {
		id, err = availableApprovalID(ctx, st, task.NoteID)
		if err != nil {
			return MutationResult{}, err
		}
		edit.relPath = path.Join(path.Dir(task.RelPath), "approval.md")
		title := "Manual approval for " + task.NoteID
		if autoApproved {
			title = "Approval for " + task.NoteID
		}
		fields[keys.CreatedAtKey] = now
		for k, v := range siblingFields(keys, refs[0], model.NodeKindApproval, id, title) {
			fields[k] = v
		}
		fmt.Fprintf(&body, "\n# %s\n\nSubmitted at: %s\n", title, now)
	} else {
		id, edit.relPath = approval.NoteID, approval.RelPath
		before, err := readCurrent(vaultRoot, keys, *approval)
		if err != nil {
			return MutationResult{}, err
		}
		edit.before = &before
		// Keep previous reviews and manually edited checklists in the history.
		fmt.Fprintf(&body, "\n\n## Approval resubmitted · %s\n", now)
	}
	taskLink, err := noteLink(edit.relPath, task)
	if err != nil {
		return MutationResult{}, err
	}
	fmt.Fprintf(&body, "\nTask: %s\n", taskLink)
	if reviewer != "" {
		fmt.Fprintf(&body, "\nReviewer: %s\n", reviewer)
	}
	fmt.Fprintf(&body, "\n## Request summary\n\n%s\n", in.Summary)
	if err := writeNoteLinks(&body, "Related evidence", edit.relPath, evidence.notes); err != nil {
		return MutationResult{}, err
	}
	if len(rules) > 0 {
		if err := writeNoteLinks(&body, "Applicable rules", edit.relPath, rules); err != nil {
			return MutationResult{}, err
		}
	}
	checklist := in.Checklist
	if autoApproved {
		fmt.Fprintf(&body, "\n## Automatic approval\n\nMatching allowed tags: %s\n", strings.Join(tags, ", "))
		if !policy.RequirePassedEvidence {
			body.WriteString("\nThe tag policy allows approval without passing evidence (`require_passed_evidence = false`).\n")
		}
		if len(evidence.passed) > 0 {
			if err := writeNoteLinks(&body, "Passing evidence", edit.relPath, evidence.passed); err != nil {
				return MutationResult{}, err
			}
		}
	} else if len(checklist) == 0 {
		checklist = []string{"Check the linked evidence against the task's acceptance criteria."}
	}
	if len(checklist) > 0 {
		writeList(&body, "Review checklist", "- [ ] ", checklist)
	}
	if edit.before == nil {
		edit.after, err = newDocument(fields, body.String())
	} else {
		edit.after, err = parser.UpdateFrontmatterFields(*edit.before, fields)
		edit.after += body.String()
	}
	if err != nil {
		return MutationResult{}, err
	}
	result, err := saveAndSync(ctx, vaultRoot, cfg, st, id, model.NodeKindApproval, edit, taskEdit)
	if err == nil || errors.Is(err, store.ErrIndexCommitted) {
		result.AutoApproved = autoApproved
	}
	return result, err
}

// SetApprovalDecision records a review and optionally advances the related task.
func SetApprovalDecision(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, in ApprovalDecisionInput) (MutationResult, error) {
	decision, err := model.ParseApprovalDecision(in.Decision)
	if err != nil {
		return MutationResult{}, err
	}
	if decision == model.ApprovalPending {
		return MutationResult{}, fmt.Errorf("a review decision must be %q or %q", model.ApprovalApproved, model.ApprovalChangesRequested)
	}
	ctx, unlock, err := vaultlock.Acquire(ctx, vaultRoot)
	if err != nil {
		return MutationResult{}, err
	}
	defer unlock()
	if in.ReviewRevision != "" {
		if _, err := st.SyncVault(store.DeferEmbeddings(ctx), vaultRoot, cfg, false); err != nil {
			return MutationResult{}, err
		}
		review, err := readApprovalReview(ctx, vaultRoot, cfg, st, in.TaskOrApprovalID)
		if err != nil {
			return MutationResult{}, err
		}
		if review.Decision != model.ApprovalPending || review.Revision != in.ReviewRevision {
			return MutationResult{}, errors.New("approval review changed; refresh before approving")
		}
	}
	g, err := st.GraphNeighbors(ctx, in.TaskOrApprovalID, 1)
	if err != nil {
		return MutationResult{}, err
	}
	var approval, task *model.NoteSummary
	switch g.Root.Kind {
	case model.NodeKindTask:
		task = &g.Root
		approval, err = approvalForTask(g)
		if err != nil {
			return MutationResult{}, err
		}
		if approval == nil {
			return MutationResult{}, fmt.Errorf("no approval for task %q", task.NoteID)
		}
	case model.NodeKindApproval:
		approval = &g.Root
		task = firstNote(linkedNotes(g, model.RelationBelongsTo, model.NodeKindTask, true))
	default:
		return MutationResult{}, fmt.Errorf("expected a task or approval, %q is %s", in.TaskOrApprovalID, g.Root.Kind)
	}
	keys := cfg.Schema.Frontmatter
	before, err := readCurrent(vaultRoot, keys, *approval)
	if err != nil {
		return MutationResult{}, err
	}
	now := timestamp()
	fields := map[string]any{keys.DecisionKey: decision, keys.UpdatedAtKey: now}
	reviewer := strings.TrimSpace(in.Reviewer)
	if reviewer != "" {
		fields[keys.ReviewerKey] = reviewer
	}
	after, err := parser.UpdateFrontmatterFields(before, fields)
	if err != nil {
		return MutationResult{}, err
	}
	var review strings.Builder
	fmt.Fprintf(&review, "\n\n## Approval decision · %s\n\n%s\n", now, decision)
	if reviewer != "" {
		fmt.Fprintf(&review, "\nReviewer: %s\n", reviewer)
	}
	if in.Comment != "" {
		fmt.Fprintf(&review, "\n%s\n", in.Comment)
	}
	edits := []fileEdit{{relPath: approval.RelPath, before: &before, after: after + review.String()}}
	if in.UpdateTaskStatus {
		if task == nil {
			return MutationResult{}, fmt.Errorf("approval %q has no indexed task", approval.NoteID)
		}
		status := cfg.Kanban.ApprovedTaskStatus
		if decision == model.ApprovalChangesRequested {
			status = cfg.Kanban.RejectedTaskStatus
		}
		taskEdit, err := taskStatusEdit(vaultRoot, keys, *task, status)
		if err != nil {
			return MutationResult{}, err
		}
		edits = append(edits, taskEdit)
	}
	return saveAndSync(ctx, vaultRoot, cfg, st, approval.NoteID, model.NodeKindApproval, edits...)
}
