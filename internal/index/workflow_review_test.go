package index

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"wuwei.local/app/internal/workflow"
)

func TestWorkflowStoresMergeRunsReviewsAndSkips(t *testing.T) {
	root := t.TempDir()
	var stores [2]Store
	add := func(s *Store, id, status string) {
		s.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: id, ID: "s1", Status: status}})
	}
	add(&stores[0], "live", "running")
	add(&stores[0], "review0", "applied")
	add(&stores[0], "review1", "applied")
	stores[1].EnsureWorkflowStateLoaded(root)
	at := time.Now().Truncate(time.Minute).Add(time.Hour)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range stores {
		wg.Go(func() {
			s := &stores[i]
			suffix := strconv.Itoa(i)
			<-start
			add(s, "new"+suffix, "applied")
			if err := s.SetWorkflowAcknowledged(root, []string{"review" + suffix}, true); err != nil {
				t.Error(err)
			}
			s.SkipScheduledRun("job"+suffix, at)
		})
	}
	close(start)
	wg.Wait()
	state, err := readWorkflowState(root)
	if err != nil || len(state.Traces) != 5 || len(state.Skipped) != 2 {
		t.Fatalf("lost state: %+v, %v", state, err)
	}
	if state.Traces[0].Records[0].Status != "running" {
		t.Fatal("second store wrote its stopped-on-reopen view over a live trace")
	}
	for _, tr := range state.Traces[1:3] {
		if !tr.Records[0].Acknowledged {
			t.Fatalf("lost review: %+v", tr)
		}
	}
	if !stores[1].ConsumeSkippedSchedule("job0", at.Unix()) {
		t.Fatal("could not consume another store's skip")
	}
	if err := stores[1].SetWorkflowAcknowledged(root, []string{"review0"}, false); err != nil {
		t.Fatal(err)
	}
	stores[0].UpdateWorkflowRecord("live", "s1", func(r *workflow.WorkflowRecord) { r.Status = "applied" })
	stores[0].activity.persist(root)
	state, err = readWorkflowState(root)
	if err != nil || len(state.Traces) != 5 || state.Skipped[scheduleSlot{"job0", at.Unix()}] || !state.Skipped[scheduleSlot{"job1", at.Unix()}] ||
		state.Traces[0].Records[0].Status != "applied" || state.Traces[1].Records[0].Acknowledged || !state.Traces[2].Records[0].Acknowledged {
		t.Fatalf("stale store reverted a newer update: %+v, %v", state, err)
	}
}

func TestClaimScheduledRunAcrossStores(t *testing.T) {
	root := t.TempDir()
	const cron = "* * * * *"
	at := time.Now().Truncate(time.Minute)
	const lock = ".wuwei/.workflow-state.lock"
	write(t, root, lock, "")
	stamp := at.Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(root, lock), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	var stores [2]Store
	var won [2]bool
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range stores {
		stores[i].EnsureWorkflowStateLoaded(root)
		wg.Go(func() {
			<-start
			won[i] = stores[i].ClaimScheduledRun(root, "job", cron, at.Unix())
		})
	}
	close(start)
	wg.Wait()
	if won[0] == won[1] {
		t.Fatalf("expected one claim, got %v", won)
	}
	stores[1].activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "run", Status: "applied"}})
	var reopened Store
	if reopened.ClaimScheduledRun(root, "job", cron, at.Unix()) ||
		!reopened.ClaimScheduledRun(root, "job", "*/2 * * * *", at.Unix()) ||
		!reopened.ClaimScheduledRun(root, "other", cron, at.Unix()) {
		t.Fatal("claims must be scoped to a workflow, cron and minute")
	}
	stores[0].SkipScheduledRun("job", at.Add(time.Minute))
	if reopened.ClaimScheduledRun(root, "job", cron, at.Unix()+60) ||
		stores[1].ClaimScheduledRun(root, "job", cron, at.Unix()+60) ||
		!stores[0].ClaimScheduledRun(root, "job", cron, at.Unix()+120) {
		t.Fatal("skipped slot was replayed or blocked a later claim")
	}
}

func TestReserveSkippedSchedule(t *testing.T) {
	for _, commit := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			var s Store
			s.EnsureWorkflowStateLoaded(t.TempDir())
			at := time.Now().Truncate(time.Minute)
			finish, err := s.ReserveSkippedSchedule("job", at)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan bool, 1)
			go func() { done <- s.ConsumeSkippedSchedule("job", at.Unix()) }()
			synctest.Wait()
			select {
			case <-done:
				t.Fatal("tick passed a pending reservation")
			default:
			}
			if err := finish(commit); err != nil {
				t.Fatal(err)
			}
			if got := <-done; got != commit || s.ConsumeSkippedSchedule("job", at.Unix()) {
				t.Fatalf("commit=%t, consumed=%t", commit, got)
			}
		})
	}
}

func TestConsecutiveWorkflowSkips(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	write(t, root, WorkflowRunsFilename, `{"skipped":{"legacy":"2026-12-16T20:00:00+08:00"}}`)
	var manual, reopened Store
	manual.EnsureWorkflowStateLoaded(root)
	for _, minute := range []time.Time{at, at.Add(time.Minute)} {
		finish, err := manual.ReserveSkippedSchedule("job", minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := finish(true); err != nil {
			t.Fatal(err)
		}
	}
	reopened.EnsureWorkflowStateLoaded(root)
	if !reopened.ConsumeSkippedSchedule("legacy", at.Unix()) ||
		reopened.ConsumeSkippedSchedule("job", at.Unix()+120) ||
		!reopened.ConsumeSkippedSchedule("job", at.Unix()) ||
		reopened.ConsumeSkippedSchedule("job", at.Unix()) {
		t.Fatal("did not consume exactly the requested minute")
	}
	state, err := readWorkflowState(root)
	if err != nil || len(state.Skipped) != 1 || !state.Skipped[scheduleSlot{"job", at.Unix() + 60}] {
		t.Fatalf("missing 12:01 skip: %v, %v", state.Skipped, err)
	}
	const cron = "* * * * *"
	if manual.ClaimScheduledRun(root, "job", cron, at.Unix()+60) ||
		reopened.ClaimScheduledRun(root, "job", cron, at.Unix()+60) ||
		!reopened.ClaimScheduledRun(root, "job", cron, at.Unix()+120) {
		t.Fatal("skip replayed or consumed another minute")
	}
}

func TestFailedSkipCommitSurvivesUntilClaim(t *testing.T) {
	for _, interveningSave := range []bool{false, true} {
		root := t.TempDir()
		var s, peer Store
		s.EnsureWorkflowStateLoaded(root)
		at := time.Now().Truncate(time.Minute).Add(time.Hour)
		finish, err := s.ReserveSkippedSchedule("job", at)
		if err != nil {
			t.Fatal(err)
		}
		// Fail only the commit. The reservation file must survive untouched.
		name := filepath.Join(root, ".wuwei", ".workflow-state.lock")
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
		if err := finish(true); err == nil || !s.skippedSchedules()["job"].Equal(at) {
			t.Fatal("failed skip was silently forgotten")
		}
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if interveningSave {
			s.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "other", Status: "applied"}})
			// A later failed manual run must not release the previous skip.
			rollback, err := s.ReserveSkippedSchedule("job", at)
			if err != nil {
				t.Fatal(err)
			}
			if err := rollback(false); err != nil {
				t.Fatal(err)
			}
		}
		const cron = "* * * * *"
		if peer.ClaimScheduledRun(root, "job", cron, at.Unix()) ||
			s.ClaimScheduledRun(root, "job", cron, at.Unix()) ||
			!s.ClaimScheduledRun(root, "job", cron, at.Unix()+60) {
			t.Fatalf("failed skip persistence allowed duplicate execution (intervening save %v)", interveningSave)
		}
	}
}

func TestReleaseScheduledClaimPreservesNewerTick(t *testing.T) {
	root := t.TempDir()
	var first, second Store
	const cron = "* * * * *"
	if !first.ClaimScheduledRun(root, "job", cron, 60) || !second.ClaimScheduledRun(root, "job", cron, 120) {
		t.Fatal("failed to claim two minutes")
	}
	if err := first.ReleaseScheduledClaim(root, "job", cron, 60); err != nil || first.ClaimScheduledRun(root, "job", cron, 120) {
		t.Fatalf("delayed release lost a newer claim: %v", err)
	}
	if !second.ClaimScheduledRun(root, "job", cron, 60) || first.ClaimScheduledRun(root, "job", cron, 60) ||
		first.ClaimScheduledRun(root, "job", cron, 120) {
		t.Fatal("retry must reclaim only the released minute exactly once")
	}
}

func TestReleaseScheduledClaimPreservesEarlierTick(t *testing.T) {
	const cron = "* * * * *"
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for _, legacyKey := range []string{"", "job\x00" + cron, "job"} {
		root := t.TempDir()
		var first, second, delayed Store
		if legacyKey != "" {
			raw, err := json.Marshal(map[string]map[string]int64{"fired": {legacyKey: at.Unix()}})
			if err != nil {
				t.Fatal(err)
			}
			write(t, root, WorkflowRunsFilename, string(raw))
			if first.ClaimScheduledRun(root, "job", cron, at.Unix()) {
				t.Fatalf("replayed legacy claim for %q", legacyKey)
			}
		} else if !first.ClaimScheduledRun(root, "job", cron, at.Unix()) {
			t.Fatal("failed to claim 12:00")
		}
		next := at.Add(time.Minute).Unix()
		if !second.ClaimScheduledRun(root, "job", cron, next) {
			t.Fatal("failed to claim 12:01")
		}
		if err := second.ReleaseScheduledClaim(root, "job", cron, next); err != nil {
			t.Fatal(err)
		}
		if delayed.ClaimScheduledRun(root, "job", cron, at.Unix()) || !delayed.ClaimScheduledRun(root, "job", cron, next) {
			t.Fatalf("release replayed 12:00 or blocked retry of 12:01 (legacy key %q)", legacyKey)
		}
	}
}

func TestReserveSkippedScheduleRejectsPeerClaim(t *testing.T) {
	root := t.TempDir()
	var manual, peer Store
	manual.EnsureWorkflowStateLoaded(root)
	at := time.Now().Truncate(time.Minute).Add(time.Minute)
	if !peer.ClaimScheduledRun(root, "job", "* * * * *", at.Unix()) {
		t.Fatal("peer did not claim the upcoming minute")
	}
	finish, err := manual.ReserveSkippedSchedule("job", at)
	if finish != nil {
		defer finish(false)
	}
	if !errors.Is(err, ErrInvalidEdit) || finish != nil {
		t.Fatalf("reserved a slot already claimed by a peer: %v", err)
	}
	if state, err := readWorkflowState(root); err != nil || len(state.PendingSkips) != 0 || len(state.Skipped) != 0 {
		t.Fatalf("late reservation changed skips: %+v, %v", state, err)
	}
	if err := peer.ReleaseScheduledClaim(root, "job", "* * * * *", at.Unix()); err != nil {
		t.Fatal(err)
	}
	finish, err = manual.ReserveSkippedSchedule("job", at)
	if err != nil {
		t.Fatalf("released minute still blocked a manual reservation: %v", err)
	}
	if err := finish(true); err != nil || peer.ClaimScheduledRun(root, "job", "* * * * *", at.Unix()) {
		t.Fatalf("peer ignored skip after release: %v", err)
	}
}

func TestWorkflowReservationAcrossStores(t *testing.T) {
	root := t.TempDir()
	var manual, scheduler Store
	manual.EnsureWorkflowStateLoaded(root)
	scheduler.EnsureWorkflowStateLoaded(root)
	const cron = "* * * * *"
	at := time.Now().Truncate(time.Minute)
	for _, commit := range []bool{true, false} {
		finish, err := manual.ReserveSkippedSchedule("job", at)
		if err != nil {
			t.Fatal(err)
		}
		defer finish(false)
		slot := scheduleSlot{"job", at.Unix()}
		if state, err := readWorkflowState(root); err != nil || !state.PendingSkips[slot] || state.Skipped[slot] {
			t.Fatalf("reservation not durable before dispatch: %+v, %v", state, err)
		}
		done := make(chan bool, 1)
		go func() { done <- scheduler.ClaimScheduledRun(root, "job", cron, at.Unix()) }()
		select {
		case <-done:
			t.Fatal("second store did not wait for the reservation")
		case <-time.After(50 * time.Millisecond):
		}
		if !scheduler.ClaimScheduledRun(root, "other", cron, at.Unix()) {
			t.Fatal("unrelated schedule blocked by pending reservation")
		}
		if err := finish(commit); err != nil {
			t.Fatal(err)
		}
		select {
		case fired := <-done:
			if fired == commit {
				t.Fatalf("commit=%t, scheduled fire=%t", commit, fired)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("second store did not resume after reservation")
		}
		if state, err := readWorkflowState(root); err != nil || state.PendingSkips[slot] || state.Skipped[slot] {
			t.Fatalf("reservation survived tick: %+v, %v", state, err)
		}
		at = at.Add(time.Minute)
	}
}

func TestWorkflowReservationSharedSlot(t *testing.T) {
	root := t.TempDir()
	var s Store
	s.EnsureWorkflowStateLoaded(root)
	at := time.Now().Truncate(time.Minute).Add(time.Hour)
	slot := scheduleSlot{"job", at.Unix()}
	reserve := func() func(bool) error {
		t.Helper()
		finish, err := s.ReserveSkippedSchedule("job", at)
		if err != nil {
			t.Fatal(err)
		}
		return finish
	}
	first, second := reserve(), reserve()
	if err := first(true); err != nil {
		t.Fatal(err)
	}
	if err := second(false); err != nil {
		t.Fatal(err)
	}
	if err := reserve()(false); err != nil {
		t.Fatal(err)
	}
	state, err := readWorkflowState(root)
	if err != nil || !state.Skipped[slot] || state.PendingSkips[slot] {
		t.Fatalf("rollback lost a committed skip: %+v, %v", state, err)
	}
}

func TestWorkflowOversizedHistoryPersists(t *testing.T) {
	root := t.TempDir()
	var s Store
	prompt := strings.Repeat("界", 200000)
	records := make([]workflow.WorkflowRecord, 32)
	for i := range records {
		records[i] = workflow.WorkflowRecord{CausationID: "large", ID: strconv.Itoa(i), Status: "applied",
			Action: workflow.WorkflowAction{Prompt: prompt}}
	}
	s.activity.add(root, 1, "", "", records)
	if got := s.activity.recent()[0].Action.Prompt; got != prompt {
		t.Fatal("trimmed the original in-memory prompt")
	}
	s.activity.add(root, 2, "", "", []workflow.WorkflowRecord{{CausationID: "new", Status: "applied"}})
	at := time.Now().Truncate(time.Minute).Add(time.Hour)
	s.SkipScheduledRun("job", at)
	state, err := readWorkflowState(root)
	if err != nil || len(state.Traces) != 2 || !state.Skipped[scheduleSlot{"job", at.Unix()}] || len(state.Traces[0].Records) != len(records) ||
		state.Traces[1].Records[0].CausationID != "new" {
		t.Fatalf("lost history or skip, traces=%d skips=%v err=%v", len(state.Traces), state.Skipped, err)
	}
	if got := state.Traces[0].Records[0].Action.Prompt; len(got) == 0 || len(got) > 32<<10 || !strings.HasPrefix(prompt, got) {
		t.Fatalf("invalid persisted prompt, bytes=%d", len(got))
	}
	if info, err := os.Stat(filepath.Join(root, WorkflowRunsFilename)); err != nil || info.Size() > workflowRunsLimit {
		t.Fatal(info, err)
	}
}

func TestOversizedLegacyWorkflowHistoryMigrates(t *testing.T) {
	root := t.TempDir()
	write(t, root, WorkflowRunsFilename, `[{"records":[{"causation_id":"old","status":"applied","action":{"prompt":"`+
		strings.Repeat("x", workflowRunsLimit)+`"}}]}]`)
	var s Store
	s.EnsureWorkflowStateLoaded(root)
	got := s.activity.recent()
	if len(got) != 1 || got[0].CausationID != "old" || len(got[0].Action.Prompt) != 32<<10 {
		t.Fatalf("legacy history was not compacted: %d records, load error %v", len(got), s.activity.loadErr)
	}
	if !s.ClaimScheduledRun(root, "job", "* * * * *", 60) {
		t.Fatal("oversized history disabled scheduling")
	}
	if info, err := os.Stat(filepath.Join(root, WorkflowRunsFilename)); err != nil || info.Size() > workflowRunsLimit {
		t.Fatal(info, err)
	}
	state, err := readWorkflowState(root)
	if err != nil || len(state.Traces) != 1 || len(state.Fired) != 1 {
		t.Fatalf("lost history or claim on migration: %d traces, %v, %v", len(state.Traces), state.Fired, err)
	}
}

func TestWorkflowStateRecoversAfterRepair(t *testing.T) {
	for _, reload := range []bool{false, true} {
		root := t.TempDir()
		write(t, root, WorkflowRunsFilename, `{"traces":[`)
		var s Store
		s.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "buffered", Status: "applied"}})
		if s.ClaimScheduledRun(root, "job", "* * * * *", 60) {
			t.Fatal("claimed against corrupt snapshot")
		}
		write(t, root, WorkflowRunsFilename, `{"traces":[{"records":[{"causation_id":"restored","status":"applied"}]}]}`)
		if reload {
			s.EnsureWorkflowStateLoaded(root)
			if got := s.activity.recent(); len(got) != 2 {
				t.Fatalf("lost records on repair: %+v", got)
			}
		}
		s.activity.persist(root)
		state, err := readWorkflowState(root)
		if err != nil || len(state.Traces) != 2 || state.Traces[0].Records[0].CausationID != "restored" ||
			state.Traces[1].Records[0].CausationID != "buffered" || !s.ClaimScheduledRun(root, "job", "* * * * *", 60) {
			t.Fatalf("did not resume after repair: %+v, %v", state, err)
		}
	}
}

func TestOversizedLiveWorkflowHistoryPreservesSpans(t *testing.T) {
	// A legacy file can contain only live spans, leaving no finished trace
	// to evict. Escaping each ampersand takes six bytes in the snapshot.
	records := make([]workflow.WorkflowRecord, 24)
	output := strings.Repeat("&", 128<<10)
	for i := range records {
		records[i] = workflow.WorkflowRecord{CausationID: "live", ID: strconv.Itoa(i), Status: "running", Output: output}
	}
	state := persistedWorkflowState{Traces: []workflowTrace{{Records: records}}, needsCompaction: true}
	raw, err := trimWorkflowState(&state)
	if err != nil || len(raw) > workflowRunsLimit || len(state.Traces) != 1 || len(state.Traces[0].Records) != len(records) {
		t.Fatalf("lost live spans on migration: %d bytes, %d traces, %v", len(raw), len(state.Traces), err)
	}
}

func TestWorkflowHistoryEvictsOldestFinishedTraceByEncodedSize(t *testing.T) {
	// Each '&' expands to six bytes in a JSON string. The two completed
	// traces only exceed the limit once encoded.
	large := strings.Repeat("&", 128<<10)
	completed := func(id string) workflowTrace {
		tr := workflowTrace{Records: make([]workflow.WorkflowRecord, 11)}
		for i := range tr.Records {
			tr.Records[i] = workflow.WorkflowRecord{CausationID: id, ID: strconv.Itoa(i), Status: "applied", Output: large}
		}
		return tr
	}
	slot := scheduleSlot{"job", time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC).Unix()}
	state := persistedWorkflowState{
		Traces: []workflowTrace{
			{Records: []workflow.WorkflowRecord{{CausationID: "live", Status: "running"}}},
			completed("old"), completed("new"),
		},
		Skipped: scheduleSkips{slot: true},
		Fired:   map[string]int64{"key": 60},
	}
	raw, err := marshalWorkflowState(state)
	if err != nil || len(raw) > workflowRunsLimit {
		t.Fatal(len(raw), err)
	}
	var got persistedWorkflowState
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Traces) != 2 ||
		got.Traces[0].Records[0].CausationID != "live" || got.Traces[1].Records[0].CausationID != "new" ||
		len(got.Traces[1].Records) != 11 || !got.Skipped[slot] || got.Fired["key"] != 60 {
		t.Fatalf("evicted the wrong history: %d traces, skips=%v, claims=%v, err=%v", len(got.Traces), got.Skipped, got.Fired, err)
	}
}

func TestWorkflowTrackerClearsRecoveredError(t *testing.T) {
	var s Store
	rec := workflow.WorkflowRecord{CausationID: "run", ID: "s1", Status: "running"}
	s.activity.add("", 1, "", "", []workflow.WorkflowRecord{rec})
	tracker := s.workflowTracker(t.Context(), "", workflow.WorkflowRule{}, rec, WorkflowAgentResult{})
	for _, status := range []string{"running", "applied"} {
		tracker.update("paused", "", "temporary", false)
		if s.activity.recent()[0].Error != "temporary" {
			t.Fatal("missing pause error")
		}
		tracker.update(status, "", "", status == "applied")
		if got := s.activity.recent()[0]; got.Status != status || got.Error != "" {
			t.Fatalf("stale error after recovery: %+v", got)
		}
	}
}

func TestWorkflowArchivePreservesOtherTriggersUnderStrictLint(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, "lint: {enforce: true}\nproperties: {status: {type: string}}\n")
	write(t, root, WorkflowsFilename, `workflows:
  - id: change
    trigger: {entity: note, to: done}
    actions: [{type: agent_prompt, agent: codex, prompt: "Review {{path}}"}]
  - id: created
    trigger: {entity: note, type: created}
    actions: [{type: agent_prompt, prompt: "New {{path}}"}]
`)
	write(t, root, "target.md", "# Target")
	write(t, root, "other.md", "---\nstatus: open\n---\n# Other")
	syncNow(t, s, root)
	write(t, root, "other.md", "---\nstatus: done\n---\n# Other")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	s.SetWorkflowAgentRunner(func(runCtx context.Context, _ string, _ workflow.EntityChange, _ workflow.WorkflowAction) (WorkflowAgentResult, error) {
		if d, ok := runCtx.Deadline(); (ok && d.Before(deadline)) || runCtx.Err() != nil {
			t.Errorf("unrelated event inherited the archive deadline: %v, %v", d, runCtx.Err())
		}
		return WorkflowAgentResult{}, nil
	})
	rule := workflow.WorkflowRule{ID: "check", Record: &workflow.WorkflowRecordTarget{Note: "target.md"}}
	if path := s.archiveWorkflowRunNote(ctx, root, rule, workflow.WorkflowRecord{Status: "applied"}); path == "" {
		t.Fatal("archive creation failed")
	}
	syncNow(t, s, root)
	if got := s.activity.recent(); len(got) != 1 || got[0].Path != "other.md" || got[0].WorkflowID != "change" || got[0].Status != "applied" {
		t.Fatalf("expected exactly the unrelated transition, got %+v", got)
	}
}

func TestWorkflowArchiveSuppressedAcrossStores(t *testing.T) {
	for _, strict := range []bool{false, true} {
		t.Run("strict="+strconv.FormatBool(strict), func(t *testing.T) {
			writer, root := fixture(t)
			watcher, _ := fixture(t)
			if strict {
				write(t, root, schemaFilename, "lint: {enforce: true}\n")
			}
			write(t, root, WorkflowsFilename, `workflows:
  - id: archive
    trigger: {entity: note, type: created}
    record: {note: target.md}
    actions: [{type: agent_prompt, agent: codex, prompt: "New {{path}}"}]
`)
			var calls []string
			run := func(_ context.Context, _ string, event workflow.EntityChange, _ workflow.WorkflowAction) (WorkflowAgentResult, error) {
				calls = append(calls, event.Path)
				return WorkflowAgentResult{Output: "archived"}, nil
			}
			writer.SetWorkflowAgentRunner(run)
			watcher.SetWorkflowAgentRunner(run)
			write(t, root, "target.md", "# Target")
			syncNow(t, writer, root)
			write(t, root, "input.md", "# Input\n\n# wuwei_workflow_archive: true\n")
			// Give the watcher a baseline that includes the input but not the archive.
			syncNow(t, watcher, root)
			syncNow(t, writer, root)
			records := writer.activity.recent()
			if len(records) != 1 || records[0].NotePath == "" {
				t.Fatalf("missing initial archive: %+v", records)
			}
			name := records[0].NotePath
			raw, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			header, _ := frontmatter(string(raw))
			if !strings.Contains(header, "wuwei_workflow_archive: true") {
				t.Fatalf("missing archive provenance: %q", header)
			}
			res, err := watcher.Reconcile(t.Context(), root, []string{name})
			if err != nil || len(res.Paths) != 1 || res.Paths[0] != name {
				t.Fatalf("watcher did not index the archive: %+v, %v", res, err)
			}
			notes, err := filepath.Glob(filepath.Join(root, "runs", "*.md"))
			if err != nil || len(notes) != 1 || len(calls) != 1 || calls[0] != "input.md" {
				t.Fatalf("archive triggered another workflow: calls=%v, archives=%v, err=%v", calls, notes, err)
			}
		})
	}
}

func TestWorkflowStatePreservesUnreadableSnapshots(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"empty", ""},
		{"null", "null"},
		{"truncated", `{"traces":[`},
		{"partial legacy array", `[{"records":[{"status":"applied"}]},false]`},
		{"oversize", `{"traces":[]}`},
		{"directory", "replacement"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			name := filepath.Join(root, WorkflowRunsFilename)
			var s Store
			if tc.name == "directory" {
				if err := os.MkdirAll(name, 0700); err != nil {
					t.Fatal(err)
				}
				s.EnsureWorkflowStateLoaded(root)
				// Even if the destination becomes writable, the snapshot was never loaded.
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			write(t, root, WorkflowRunsFilename, tc.raw)
			if tc.name == "oversize" {
				if err := os.Truncate(name, workflowMigrationLimit+1); err != nil {
					t.Fatal(err)
				}
			}
			s.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "new", Status: "applied"}})
			s.SkipScheduledRun("check", time.Now().Add(time.Hour))
			if err := s.SetWorkflowAcknowledged(root, []string{"new"}, true); err == nil {
				t.Fatal("review reported a successful write after load failure")
			}
			if got := s.activity.recent(); len(got) != 1 || got[0].CausationID != "new" || got[0].Acknowledged {
				t.Fatalf("unexpected in-memory records: %+v", got)
			}
			if tc.name == "oversize" {
				if info, err := os.Stat(name); err != nil || info.Size() != workflowMigrationLimit+1 {
					t.Fatalf("oversized file replaced: %v %v", info, err)
				}
			} else if got, err := os.ReadFile(name); err != nil || string(got) != tc.raw {
				t.Fatalf("original snapshot changed: %d bytes, %v", len(got), err)
			}
		})
	}
}

func TestWorkflowStateLoadsLegacyArray(t *testing.T) {
	root := t.TempDir()
	write(t, root, WorkflowRunsFilename, ` [{"records":[{"causation_id":"old","status":"applied"}]}]`)
	var s, reopened Store
	if err := s.SetWorkflowAcknowledged(root, []string{"old"}, true); err != nil {
		t.Fatal(err)
	}
	reopened.EnsureWorkflowStateLoaded(root)
	if got := reopened.activity.recent(); len(got) != 1 || !got[0].Acknowledged {
		t.Fatalf("legacy record lost: %+v", got)
	}
}

func TestRunWorkflowNowSyncArchive(t *testing.T) {
	for _, mode := range []string{"preview", "auto"} {
		t.Run(mode, func(t *testing.T) {
			s, root := fixture(t)
			write(t, root, "target.md", "# Target")
			write(t, root, WorkflowsFilename, `workflows:
  - id: check
    mode: `+mode+`
    trigger: {type: schedule, cron: "0 10 * * *"}
    record: {note: target.md}
    actions: [{type: agent_prompt, agent: codex, prompt: inspect}]
`)
			syncNow(t, s, root)
			s.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (WorkflowAgentResult, error) {
				return WorkflowAgentResult{Output: "complete"}, nil
			})
			plan, err := s.RunWorkflowNow(t.Context(), root, "check", time.Now())
			if err != nil || len(plan.Actions) != 1 {
				t.Fatal(plan, err)
			}
			rec := plan.Actions[0]
			notes, err := filepath.Glob(filepath.Join(root, "runs", "*.md"))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "preview" {
				if rec.Status != "planned" || rec.NotePath != "" || len(notes) != 0 {
					t.Fatalf("preview was archived: %+v, %v", rec, notes)
				}
			} else if rec.Status != "applied" || len(notes) != 1 || filepath.Join(root, rec.NotePath) != notes[0] {
				t.Fatalf("missing synchronous archive in plan: %+v, %v", rec, notes)
			}
			var reopened Store
			reopened.EnsureWorkflowStateLoaded(root)
			if got := reopened.activity.recent(); len(got) != 1 || got[0].NotePath != rec.NotePath {
				t.Fatalf("plan and persisted archive differ: %+v, %+v", rec, got)
			}
		})
	}
}

func TestConcurrentWorkflowArchivesKeepBothNotes(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, "lint: {enforce: true}\nproperties: {status: {type: string}}\n")
	write(t, root, WorkflowsFilename, `workflows:
  - id: created
    trigger: {entity: note, type: created}
    actions: [{type: agent_prompt, prompt: "New {{path}}"}]
`)
	write(t, root, "target.md", "# Target")
	syncNow(t, s, root)
	rule := workflow.WorkflowRule{ID: "check", Record: &workflow.WorkflowRecordTarget{Note: "target.md"}}
	ctx := t.Context()
	start := make(chan struct{})
	var wg sync.WaitGroup
	var paths [2]string
	for i := range paths {
		wg.Go(func() {
			rec := workflow.WorkflowRecord{Time: "2026-12-15T10:00:00Z", Status: "applied", Output: "result-" + strconv.Itoa(i)}
			<-start
			paths[i] = s.archiveWorkflowRunNote(ctx, root, rule, rec)
		})
	}
	close(start)
	wg.Wait()
	if paths[0] == "" || paths[1] == "" || paths[0] == paths[1] {
		t.Fatalf("archive collision: %q", paths)
	}
	syncNow(t, s, root)
	if got := s.activity.recent(); len(got) != 0 || len(s.activity.pendingArchives) != 0 {
		t.Fatalf("archives triggered workflows or leaked reservations: %+v, %v", got, s.activity.pendingArchives)
	}
	for i, name := range paths {
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !strings.Contains(string(body), "result-"+strconv.Itoa(i)) {
			t.Fatalf("wrong archive %q: %s, %v", name, body, err)
		}
	}
}

func TestWorkflowReviewPersistsByRun(t *testing.T) {
	root := t.TempDir()
	var store Store
	records := []workflow.WorkflowRecord{
		{CausationID: "first", ID: "s1", WorkflowID: "check", Status: "applied"},
		{CausationID: "first", ID: "s2", WorkflowID: "check", Status: "failed", Error: "failure"},
		{CausationID: "second", ID: "s1", WorkflowID: "check", Status: "stopped"},
	}
	store.activity.add(root, 1, "", "", records)
	for _, cause := range []string{"", "unknown"} {
		if err := store.SetWorkflowAcknowledged(root, []string{cause}, true); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("invalid run %q: %v", cause, err)
		}
	}
	for _, ack := range []bool{true, false} {
		if err := store.SetWorkflowAcknowledged(root, []string{"first"}, ack); err != nil {
			t.Fatal(err)
		}
		var reopened Store
		reopened.EnsureWorkflowStateLoaded(root)
		for _, s := range []*Store{&store, &reopened} {
			got := s.activity.recent()
			if len(got) != 3 || got[0].Acknowledged != ack || got[1].Acknowledged != ack || got[2].Acknowledged || got[1].Error != "failure" || got[1].Status != "failed" {
				t.Fatalf("acknowledged %t: %+v", ack, got)
			}
		}
	}
}

func TestWorkflowReviewBatchIsAtomic(t *testing.T) {
	root := t.TempDir()
	var store Store
	store.activity.add(root, 1, "", "", []workflow.WorkflowRecord{
		{CausationID: "first", ID: "s1", Status: "applied"},
		{CausationID: "first", ID: "s2", Status: "failed"},
		{CausationID: "other", ID: "s1", Status: "hint"},
	})
	store.activity.add(root, 2, "", "", []workflow.WorkflowRecord{
		{CausationID: "second", ID: "s1", Status: "stopped"},
		{CausationID: "live", ID: "s1", Status: "blocked", Terminal: "agent"},
	})
	check := func(want bool) {
		t.Helper()
		var reopened Store
		reopened.EnsureWorkflowStateLoaded(root)
		for _, s := range []*Store{&store, &reopened} {
			got := s.activity.recent()
			if len(got) != 5 || got[0].Acknowledged != want || got[1].Acknowledged != want ||
				got[2].Acknowledged || got[3].Acknowledged != want || got[4].Acknowledged {
				t.Fatalf("batch acknowledged %t: %+v", want, got)
			}
		}
	}
	for _, ids := range [][]string{nil, {"first", ""}, {"second", "missing"}, {"first", "live"}} {
		if err := store.SetWorkflowAcknowledged(root, ids, true); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("invalid batch %v: %v", ids, err)
		}
		check(false)
	}
	for _, ack := range []bool{true, false} {
		if err := store.SetWorkflowAcknowledged(root, []string{"second", "first", "second"}, ack); err != nil {
			t.Fatal(err)
		}
		check(ack)
	}
}

func TestWorkflowReviewRejectsLiveAndFailedWrites(t *testing.T) {
	root := t.TempDir()
	var store Store
	store.activity.add(root, 1, "", "", []workflow.WorkflowRecord{
		{CausationID: "run", ID: "s1", Status: "failed"},
		{CausationID: "run", ID: "s2", Terminal: "agent", Status: "running"},
	})
	for _, status := range []string{"running", "paused", "blocked"} {
		store.UpdateWorkflowRecord("run", "s2", func(r *workflow.WorkflowRecord) { r.Status = status })
		if err := store.SetWorkflowAcknowledged(root, []string{"run"}, true); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("accepted %s: %v", status, err)
		}
	}
	store.UpdateWorkflowRecord("run", "s2", func(r *workflow.WorkflowRecord) { r.Status = "applied" })
	path := filepath.Join(root, WorkflowRunsFilename)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkflowAcknowledged(root, []string{"run"}, true); err == nil || store.activity.recent()[0].Acknowledged {
		t.Fatal("published acknowledgement after failed write")
	}
}

func TestWorkflowEvictionPreservesLiveTraces(t *testing.T) {
	var store Store
	for _, r := range []workflow.WorkflowRecord{
		{CausationID: "running", Status: "running"},
		{CausationID: "paused", Status: "paused"},
		{CausationID: "terminal", Status: "blocked", Terminal: "workspace/t1"},
		{CausationID: "depth", Status: "blocked", Error: "max_depth reached"},
		{CausationID: "finished", Status: "blocked", Terminal: "workspace/t2", FinishedAt: "done"},
	} {
		store.activity.add("", 1, "", "", []workflow.WorkflowRecord{r})
	}
	for i := range 52 {
		store.activity.add("", int64(i+2), "", "", []workflow.WorkflowRecord{{CausationID: strconv.Itoa(i), Status: "applied"}})
	}
	got := store.activity.recent()
	if len(got) != 50 || got[0].CausationID != "running" || got[1].CausationID != "paused" ||
		got[2].CausationID != "terminal" || got[3].CausationID != "5" || got[49].CausationID != "51" {
		t.Fatalf("wrong surviving traces: %+v", got)
	}
}

func TestWorkflowReloadOnlyStopsLiveRuns(t *testing.T) {
	root := t.TempDir()
	var reopened Store
	write(t, root, WorkflowRunsFilename, `{"traces":[{"records":[
		{"causation_id":"paused","status":"paused"},
		{"causation_id":"terminal","status":"blocked","terminal":"workspace/t1"},
		{"causation_id":"limit","status":"blocked","error":"action limit reached"},
		{"causation_id":"crashed","id":"s1","status":"running"}
	]}]}`)
	reopened.EnsureWorkflowStateLoaded(root)
	got := reopened.activity.recent()
	if len(got) != 4 || got[0].Status != "stopped" || got[0].FinishedAt == "" || got[1].Status != "stopped" ||
		got[3].Status != "stopped" || got[3].FinishedAt == "" ||
		got[1].FinishedAt == "" || got[2].Status != "blocked" || got[2].FinishedAt != "" || got[2].Error != "action limit reached" {
		t.Fatalf("restored records: %+v", got)
	}
	if err := reopened.SetWorkflowAcknowledged(root, []string{"limit"}, true); err != nil {
		t.Fatalf("engine block should be reviewable: %v", err)
	}
	state, err := readWorkflowState(root)
	if err != nil || len(state.Traces) != 1 {
		t.Fatal(state, err)
	}
	for _, records := range [][]workflow.WorkflowRecord{state.Traces[0].Records, reopened.activity.recent()} {
		if len(records) != 4 || records[3].Status != "stopped" || records[3].FinishedAt != got[3].FinishedAt ||
			records[0].Status != "stopped" || records[1].Status != "stopped" || !records[2].Acknowledged {
			t.Fatalf("recovery reverted after saving: %+v", records)
		}
	}
}

func TestWorkflowProcessExitRecovery(t *testing.T) {
	const vaultEnv = "WUWEI_TEST_WORKFLOW_OWNER_ROOT"
	const crashExit = 23
	if root := os.Getenv(vaultEnv); root != "" {
		var child Store
		child.EnsureWorkflowStateLoaded(root)
		if got := child.activity.recent(); len(got) != 1 || got[0].Status != "running" {
			t.Fatalf("stopped a live parent: %+v", got)
		}
		child.activity.add(root, 2, "", "", []workflow.WorkflowRecord{{CausationID: "child", Status: "running"}})
		dir, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		unlock, err := lockWorkflowFile(dir, ".wuwei/.workflow-state.lock")
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		// Let the parent load the running record before we crash.
		if _, err := os.Stdout.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stdin.Read(make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		os.Exit(crashExit) // leave a live record and skip the deferred unlock
	}

	root := t.TempDir()
	var parent, observer Store
	parent.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "parent", Status: "running"}})
	defer parent.activity.releaseOwner(runKey{cause: "parent"})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestWorkflowProcessExitRecovery$")
	cmd.Env = append(os.Environ(), vaultEnv+"="+root)
	cmd.Stderr = os.Stderr
	ready, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	resume, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			resume.Close()
			cmd.Wait()
		}
	}()
	if _, err := ready.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	view, err := observer.Workflows(root)
	if err != nil || len(view.Recent) != 2 || view.Recent[1].Status != "running" {
		t.Fatalf("stopped a live child: %+v, %v", view.Recent, err)
	}
	if _, err := resume.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != crashExit {
		t.Fatalf("child process: %v", err)
	}
	view, err = observer.Workflows(root)
	if err != nil || len(view.Recent) != 2 || view.Recent[0].Status != "running" || view.Recent[1].Status != "stopped" {
		t.Fatalf("open store did not recover child: %+v, %v", view.Recent, err)
	}
	if !observer.ClaimScheduledRun(root, "job", "* * * * *", 60) {
		t.Fatal("could not save after owner exited with a held lock")
	}
	// Inspect the raw snapshot so read-time normalization cannot mask a failed save.
	raw, err := os.ReadFile(filepath.Join(root, WorkflowRunsFilename))
	if err != nil {
		t.Fatal(err)
	}
	var state persistedWorkflowState
	err = json.Unmarshal(raw, &state)
	if err != nil || len(state.Traces) != 2 || state.Traces[0].Records[0].Status != "running" ||
		state.Traces[1].Records[0].Status != "stopped" || state.Traces[1].Records[0].FinishedAt == "" ||
		state.Traces[1].Records[0].FinishedAt != view.Recent[1].FinishedAt {
		t.Fatalf("wrong recovered owners: %+v, %v", state, err)
	}
}

func TestWorkflowOpenStoreDiscoversCrashedPeer(t *testing.T) {
	for _, existing := range []bool{false, true} {
		root := t.TempDir()
		var observer, peer Store
		if existing {
			observer.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "local", ID: "s1", Status: "applied"}})
		}
		before, err := observer.Workflows(root)
		if err != nil {
			t.Fatal(err)
		}
		if existing {
			observer.UpdateWorkflowRecord("local", "s1", func(r *workflow.WorkflowRecord) { r.Output = "unsaved" })
		}
		// The entire lifetime of this owner falls between two reads.
		peer.activity.add(root, 2, "", "", []workflow.WorkflowRecord{{CausationID: "peer", ID: "s2", Status: "running"}})
		peer.activity.releaseOwner(runKey{cause: "peer", span: "s2"})
		view, err := observer.Workflows(root)
		if err != nil || len(view.Recent) != len(before.Recent)+1 {
			t.Fatalf("missing peer trace (existing=%t): %+v, %v", existing, view.Recent, err)
		}
		if got := view.Recent[len(before.Recent)]; got.CausationID != "peer" || got.Status != "stopped" || got.FinishedAt == "" {
			t.Fatalf("did not recover peer: %+v", got)
		}
		if existing && view.Recent[0].Output != "unsaved" {
			t.Fatalf("lost dirty local record: %+v", view.Recent[0])
		}
	}
}

func TestWorkflowOpenStoreRecoversLocalPeer(t *testing.T) {
	for _, outcome := range []string{"closed", "unregistered", "completed"} {
		t.Run(outcome, func(t *testing.T) {
			peer, root := fixture(t)
			write(t, root, WorkflowsFilename, `workflows:
  - id: check
    trigger: {type: schedule, cron: "* * * * *"}
    actions: [{type: agent_prompt, agent: codex, prompt: check}]
`)
			syncNow(t, peer, root)
			var finish func(string, string, string, bool)
			peer.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (WorkflowAgentResult, error) {
				return WorkflowAgentResult{Track: func(update func(string, string, string, bool)) { finish = update }}, nil
			})
			plan, err := peer.RunWorkflowNow(t.Context(), root, "check", time.Now())
			if err != nil || len(plan.Actions) != 1 || finish == nil {
				t.Fatal(plan, err)
			}
			cause := plan.Actions[0].CausationID
			id := peer.activity.traces[0].Owner.Instance
			var observer Store
			view, err := observer.Workflows(root)
			if err != nil || len(view.Recent) != 1 || view.Recent[0].Status != "running" {
				t.Fatalf("stopped a live local peer: %+v, %v", view.Recent, err)
			}
			if err := observer.SetWorkflowAcknowledged(root, []string{cause}, true); !errors.Is(err, ErrInvalidEdit) {
				t.Fatalf("accepted review of live peer: %v", err)
			}
			want := "stopped"
			switch outcome {
			case "closed":
				if err := peer.Close(); err != nil {
					t.Fatal(err)
				}
			case "unregistered":
				activeOwners.Delete(id)
			case "completed":
				finish("applied", "done", "", true)
				want = "applied"
			}
			view, err = observer.Workflows(root)
			if err != nil || len(view.Recent) != 1 || view.Recent[0].Status != want || view.Recent[0].FinishedAt == "" {
				t.Fatalf("wrong peer recovery: %+v, %v", view.Recent, err)
			}
			if _, ok := activeOwners.Load(id); ok {
				t.Fatal("owner survived completion or close")
			}
			if err := observer.SetWorkflowAcknowledged(root, []string{cause}, true); err != nil {
				t.Fatal(err)
			}
			var reopened Store
			view, err = reopened.Workflows(root)
			if err != nil || len(view.Recent) != 1 || !view.Recent[0].Acknowledged || view.Recent[0].Status != want {
				t.Fatalf("peer review not persisted: %+v, %v", view.Recent, err)
			}
		})
	}
}

func TestWorkflowRecoveryPreservesPeerUpdates(t *testing.T) {
	root := t.TempDir()
	state := persistedWorkflowState{Traces: []workflowTrace{{
		Owner:   workflowOwner{PID: os.Getpid(), Instance: "previous-boot"},
		Records: []workflow.WorkflowRecord{{CausationID: "crashed", ID: "s1", Status: "running"}},
	}}}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, WorkflowRunsFilename, string(raw))
	var s, peer Store
	s.EnsureWorkflowStateLoaded(root)
	if got := s.activity.recent(); len(got) != 1 || got[0].Status != "stopped" {
		t.Fatalf("did not detect previous owner: %+v", got)
	}
	peer.EnsureWorkflowStateLoaded(root)
	peer.UpdateWorkflowRecord("crashed", "s1", func(r *workflow.WorkflowRecord) { r.Status = "applied" })
	peer.activity.add(root, 2, "", "", []workflow.WorkflowRecord{{CausationID: "new", ID: "s1", Status: "running"}})
	defer peer.activity.releaseOwner(runKey{cause: "new", span: "s1"})
	s.activity.persist(root)
	var reopened Store
	reopened.EnsureWorkflowStateLoaded(root)
	if got := reopened.activity.recent(); len(got) != 2 || got[0].Status != "applied" || got[1].Status != "running" {
		t.Fatalf("recovery overwrote a newer completion or live peer: %+v", got)
	}
}

func TestWorkflowDispatchBindsDistinctSpans(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "target.md", "# Target")
	syncNow(t, s, root)
	cfg := workflow.WorkflowConfig{Workflows: []workflow.WorkflowRule{
		{ID: "hint", Record: &workflow.WorkflowRecordTarget{Note: "target.md"}},
	}}
	record := func(id, rule, action string) workflow.WorkflowRecord {
		return workflow.WorkflowRecord{ID: id, CausationID: "run", WorkflowID: rule, Status: "applied",
			Action: workflow.WorkflowAction{Type: "agent_prompt", ID: action}}
	}
	trace := workflowTrace{Records: []workflow.WorkflowRecord{
		record("s0", "hint", ""), record("s1", "first", ""), record("s2", "first", ""),
		record("s3", "second", "same"), record("s4", "third", "same"),
	}}
	trace.Records[0].Status = "hint"
	updates := map[string]func(string, string, string, bool){}
	var controlled string
	dispatch := func(rule, id, terminal string) dispatchedAgent {
		return dispatchedAgent{workflowID: rule, causationID: "run", actionID: id, res: WorkflowAgentResult{
			Terminal: terminal,
			Track: func(update func(string, string, string, bool)) {
				if len(updates) == 0 {
					// The first tracker can already address the last span.
					if err := s.SetWorkflowRunPaused(t.Context(), "second", "run", "s3", true); err != nil || controlled != "t3" {
						t.Fatalf("controls were not published together: %q, %v", controlled, err)
					}
					if _, err := os.Stat(filepath.Join(root, "runs")); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("synchronous archive preceded tracker start: %v", err)
					}
				}
				updates[terminal] = update
			},
			SetPaused: func(context.Context, bool) error { controlled = terminal; return nil },
		}}
	}
	s.attachDispatchedAgents(t.Context(), root, cfg, trace, []dispatchedAgent{
		dispatch("", "", "t1"), dispatch("", "", "t2"),
		dispatch("third", "same", "t4"), dispatch("second", "same", "t3"),
	})
	got := s.activity.recent()
	if len(got) != 5 || got[0].Status != "hint" || got[0].NotePath == "" {
		t.Fatalf("unexpected synchronous record: %+v", got)
	}
	owner := s.activity.traces[0].Owner
	for i, rec := range got[1:] {
		want := "t" + strconv.Itoa(i+1)
		controlled = ""
		err := s.SetWorkflowRunPaused(t.Context(), rec.WorkflowID, rec.CausationID, rec.ID, true)
		if err != nil || rec.Status != "running" || rec.Terminal != want || controlled != want || updates[want] == nil {
			t.Fatalf("span %+v controlled %q, want %q, err %v", rec, controlled, want, err)
		}
		updates[want]("applied", want, "", true)
		if owner.alive() != (i < len(got)-2) {
			t.Fatalf("wrong owner lifetime after completing %q", want)
		}
		if updated := s.activity.recent()[i+1]; updated.Output != want || updated.FinishedAt == "" {
			t.Fatalf("wrong completion: %+v", updated)
		}
	}
	if len(s.activity.controls) != 0 {
		t.Fatal("controls survived completion")
	}
}

func TestWorkflowTrackerReleasesControlAfterRecordDisappears(t *testing.T) {
	var s Store
	rec := workflow.WorkflowRecord{WorkflowID: "check", CausationID: "run", ID: "s1", Status: "applied",
		Action: workflow.WorkflowAction{Type: "agent_prompt"}}
	var finish func(string, string, string, bool)
	d := dispatchedAgent{workflowID: "check", causationID: "run", res: WorkflowAgentResult{
		Track:     func(update func(string, string, string, bool)) { finish = update },
		SetPaused: func(context.Context, bool) error { return nil },
	}}
	s.attachDispatchedAgents(t.Context(), "", workflow.WorkflowConfig{}, workflowTrace{Records: []workflow.WorkflowRecord{rec}}, []dispatchedAgent{d})
	if finish == nil || len(s.activity.controls) != 1 {
		t.Fatal("tracker was not registered")
	}
	s.activity.traces = nil
	finish("stopped", "", "", true)
	if err := s.SetWorkflowRunPaused(t.Context(), "check", "run", "s1", true); !errors.Is(err, ErrInvalidEdit) {
		t.Fatalf("control leaked after losing its record: %v", err)
	}
}

func TestRunWorkflowNowArchivesOnlyCompletedActiveRuns(t *testing.T) {
	const schedule = `workflows:
  - id: check
    enabled: false
    trigger: {type: schedule, cron: "0 10 * * *"}
    record: {note: target.md}
    actions: [{type: agent_prompt, agent: claude, prompt: inspect}]
`
	for _, tc := range []struct {
		name, status                    string
		cancelRun, ownLifetime, archive bool
	}{
		{name: "stopped", status: "stopped"},
		{name: "previously stopped"},
		{name: "shutdown during resume", status: "failed", cancelRun: true},
		{name: "request finished but vault open", status: "applied", cancelRun: true, ownLifetime: true, archive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, root := fixture(t)
			write(t, root, "target.md", "# Target")
			write(t, root, WorkflowsFilename, schedule)
			syncNow(t, s, root)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var update func(string, string, string, bool)
			s.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (WorkflowAgentResult, error) {
				res := WorkflowAgentResult{Track: func(fn func(string, string, string, bool)) { update = fn }}
				if tc.ownLifetime {
					res.TrackContext = t.Context()
				}
				return res, nil
			})
			plan, err := s.RunWorkflowNow(ctx, root, "check", time.Now())
			if err != nil || len(plan.Actions) != 1 || plan.Actions[0].Trigger != "manual: check" || update == nil {
				t.Fatalf("manual dispatch of disabled rule: %+v, %v", plan, err)
			}
			if tc.status == "" {
				update("stopped", "", "", false)
			}
			if tc.cancelRun {
				cancel()
			}
			update(tc.status, "result", "", true)
			view, err := s.Workflows(root)
			if err != nil || len(view.Scheduled) != 1 || view.Scheduled[0].Enabled || len(view.Recent) != 1 {
				t.Fatal(view, err)
			}
			rec := view.Recent[0]
			notes, err := filepath.Glob(filepath.Join(root, "runs", "*.md"))
			if err != nil || rec.FinishedAt == "" || (rec.NotePath != "") != tc.archive || (len(notes) > 0) != tc.archive {
				t.Fatalf("archive=%t, got %+v, files %v, err %v", tc.archive, rec, notes, err)
			}
		})
	}
}
