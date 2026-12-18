package index

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wuwei.local/app/internal/workflow"
)

func TestWorkflowFollowUpTurnValidation(t *testing.T) {
	const turn = `{"id":"1","request":"q","reply":"a","status":"ok","tools":["read"],"started":1.25,"finished":2}`
	valid := func(s string) bool {
		return validFollowUp([]byte(`{"version":1,"runId":"r","threads":[{"turns":[`+turn+`,`+s+`]}]}`), "r")
	}
	for _, bad := range []string{"null", "{}", "[]", `"bad"`, `{"id":"1"}`} {
		if valid(bad) {
			t.Errorf("accepted malformed turn %s", bad)
		}
	}
	for _, tc := range [][2]string{
		{`"1"`, `""`}, {`"1"`, "null"}, {`"q"`, "false"}, {`"a"`, "null"},
		{`"ok"`, `"done"`}, {`["read"]`, "null"}, {`["read"]`, "[null]"}, {`["read"]`, "[1]"},
		{"1.25", "null"}, {"1.25", "1e400"}, {`,"finished":2`, ""}, {`"finished":2`, `"finished":"2"`},
	} {
		if bad := strings.Replace(turn, tc[0], tc[1], 1); valid(bad) {
			t.Errorf("accepted malformed turn %s", bad)
		}
	}
	for _, status := range []string{"running", "blocked", "ok", "error", "stopped"} {
		good := strings.Replace(turn, "ok", status, 1)
		if status == "running" || status == "blocked" {
			good = strings.Replace(good, `,"finished":2`, "", 1)
		}
		if !valid(good) {
			t.Errorf("rejected valid turn %s", good)
		}
	}
}

func TestWorkflowFollowUpConcurrentStores(t *testing.T) {
	root := t.TempDir()
	var stores [2]Store
	stores[0].activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "a"}})
	stores[1].EnsureWorkflowStateLoaded(root)
	req := WorkflowFollowUpRequest{Root: root, CausationID: "a", Content: `{"version":1,"runId":"a","threads":[]}`}
	saved, err := stores[0].WorkflowFollowUp(req)
	if err != nil {
		t.Fatal(err)
	}
	req.ExpectedHash = saved.ContentHash
	var wg sync.WaitGroup
	var errs [2]error
	start := make(chan struct{})
	for i := range stores {
		wg.Go(func() {
			edit := req
			edit.Content += strings.Repeat(" ", i+1)
			<-start
			_, errs[i] = stores[i].WorkflowFollowUp(edit)
		})
	}
	close(start)
	wg.Wait()
	var conflict *HashConflict
	if (errs[0] == nil) == (errs[1] == nil) || !errors.As(errors.Join(errs[:]...), &conflict) {
		t.Fatalf("expected exactly one conflict, got %v", errs)
	}
	got, err := stores[0].WorkflowFollowUp(WorkflowFollowUpRequest{Root: root, CausationID: "a"})
	if err != nil || got.ContentHash != conflict.ContentHash || got.ContentHash == saved.ContentHash {
		t.Fatalf("conflict did not report the winning version: %+v, %v", got, err)
	}
}

func TestWorkflowVaultLocksCannotBeStolenByAge(t *testing.T) {
	for _, name := range []string{".wuwei/.workflow-state.lock", ".wuwei/.workflow-followup.lock"} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			root := t.TempDir()
			var first, second Store
			first.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "a", Status: "applied"}})
			second.EnsureWorkflowStateLoaded(root)
			write(t, root, name, "")
			path := filepath.Join(root, name)
			old := time.Now().Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
			dir, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			unlock, err := lockWorkflowFile(dir, name)
			if err != nil {
				t.Fatal(err)
			}
			release := sync.OnceFunc(unlock)
			defer release()
			before, err := os.Stat(path)
			if err != nil || !before.ModTime().Equal(old) {
				t.Fatalf("lock file was replaced: %v, %v", before, err)
			}
			done := make(chan error, 1)
			go func() {
				if name == ".wuwei/.workflow-state.lock" {
					done <- second.SetWorkflowAcknowledged(root, []string{"a"}, true)
					return
				}
				_, err := second.WorkflowFollowUp(WorkflowFollowUpRequest{Root: root, CausationID: "a", Content: `{"version":1,"runId":"a","threads":[]}`})
				done <- err
			}()
			select {
			case err := <-done:
				t.Fatalf("writer bypassed the held lock: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			release()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("writer did not resume after unlock")
			}
			if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
				t.Fatal("lock file was removed or replaced", err)
			}
		})
	}
}

func TestWorkflowFollowUpPersistence(t *testing.T) {
	root := t.TempDir()
	var store Store
	store.activity.add(root, 1, "", "", []workflow.WorkflowRecord{
		{CausationID: "a", ID: "s1", Status: "applied"},
		{CausationID: "b", ID: "s2", Status: "failed"},
	})
	req := WorkflowFollowUpRequest{Root: root, CausationID: "a"}
	for _, bad := range []string{
		`{}`, `{"version":1,"threads":[],"runId":"b"}`, `{"version":2,"threads":[],"runId":"a"}`,
		`{"version":1,"runId":"a","threads":[null]}`,
		`{"version":1,"runId":"a","threads":[{}]}`,
		`{"version":1,"runId":"a","threads":[{"turns":null}]}`,
		`{"version":1,"runId":"a","threads":[{"turns":[]}]}`,
		`{"version":1,"runId":"a","threads":[{"turns":[{"reply":"ok"}]},null]}`,
	} {
		req.Content = bad
		if _, err := store.WorkflowFollowUp(req); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("accepted invalid snapshot %s: %v", bad, err)
		}
	}
	req.Content = `{"version":1,"threads":[{"turns":[{"id":"t1","request":"Review","reply":"方案 A","status":"ok","tools":[],"started":1,"finished":2}]}],"runId":"a"}`
	saved, err := store.WorkflowFollowUp(req)
	if err != nil || saved.ContentHash == "" {
		t.Fatal(saved, err)
	}
	if err = store.SetWorkflowAcknowledged(root, []string{"a"}, true); err != nil {
		t.Fatal(err)
	}
	var reopened Store
	for _, id := range []string{"a", "b", "../missing"} {
		got, err := reopened.WorkflowFollowUp(WorkflowFollowUpRequest{Root: root, CausationID: id})
		if id == "../missing" {
			if !errors.Is(err, ErrInvalidEdit) {
				t.Fatal(err)
			}
			continue
		}
		if err != nil || (id == "a" && got.Content != req.Content) || (id == "b" && got.Content != "") {
			t.Fatal(id, got, err)
		}
	}
	req.ExpectedHash = saved.ContentHash
	req.Content += "\n"
	if _, err := reopened.WorkflowFollowUp(req); err != nil {
		t.Fatal(err)
	}
	req.Content += " "
	var conflict *HashConflict
	if _, err := store.WorkflowFollowUp(req); !errors.As(err, &conflict) {
		t.Fatal("expected stale write to fail", err)
	}
}

func TestWorkflowFollowUpOutlivesTrace(t *testing.T) {
	root := t.TempDir()
	var store Store
	store.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "old", Status: "applied"}})
	req := WorkflowFollowUpRequest{Root: root, CausationID: "old", Content: `{"version":1,"runId":"old","threads":[]}`}
	saved, err := store.WorkflowFollowUp(req)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 51 {
		store.activity.add(root, int64(i+2), "", "", []workflow.WorkflowRecord{{CausationID: strconv.Itoa(i), Status: "applied"}})
	}
	var reopened Store
	reopened.EnsureWorkflowStateLoaded(root)
	if err := reopened.SetWorkflowAcknowledged(root, []string{"old"}, true); !errors.Is(err, ErrInvalidEdit) {
		t.Fatalf("expected old trace to be evicted, got %v", err)
	}
	read := WorkflowFollowUpRequest{Root: root, CausationID: "old"}
	got, err := reopened.WorkflowFollowUp(read)
	if err != nil || got.Content != req.Content || got.ContentHash != saved.ContentHash {
		t.Fatal(got, err)
	}
	req.ExpectedHash = got.ContentHash
	req.Content = `{"version":1,"runId":"old","threads":[{"turns":[{"id":"t1","request":"Review","reply":"Done","status":"ok","tools":[],"started":1,"finished":2}]}]}`
	next, err := reopened.WorkflowFollowUp(req)
	if err != nil || next.ContentHash == saved.ContentHash {
		t.Fatal(next, err)
	}
	got, err = store.WorkflowFollowUp(read)
	if err != nil || got.Content != req.Content || got.ContentHash != next.ContentHash {
		t.Fatal(got, err)
	}
}

func TestWorkflowFollowUpRejectsInvalidFilesAndOversizeWrites(t *testing.T) {
	root := t.TempDir()
	var store Store
	store.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "a"}})
	req := WorkflowFollowUpRequest{Root: root, CausationID: "a"}
	const valid = `{"version":1,"runId":"a","threads":[]}`
	oversize := valid + strings.Repeat(" ", followUpLimit+1-len(valid))
	checkInvalid := func(req WorkflowFollowUpRequest) {
		t.Helper()
		if _, err := store.WorkflowFollowUp(req); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("expected invalid follow-up, got %v", err)
		}
	}
	name := filepath.Join(".wuwei", "workflow-followups", digest([]byte("a"))+".json")
	stale := t.TempDir()
	write(t, stale, name, valid)
	checkInvalid(WorkflowFollowUpRequest{Root: stale, CausationID: "a"})
	checkInvalid(WorkflowFollowUpRequest{Root: root, CausationID: "a", Content: oversize})
	file := filepath.Join(root, name)
	if err := os.MkdirAll(file, 0700); err != nil {
		t.Fatal(err)
	}
	checkInvalid(req)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", "{", `{"version":1,"runId":"b","threads":[]}`, oversize} {
		write(t, root, name, raw)
		checkInvalid(req)
		checkInvalid(WorkflowFollowUpRequest{Root: root, CausationID: "a", Content: valid, ExpectedHash: digest([]byte(raw))})
		if got, err := os.ReadFile(file); err != nil || string(got) != raw {
			t.Fatalf("damaged snapshot changed, size %d, err %v", len(got), err)
		}
	}
}

func TestWorkflowFollowUpIdenticalRetryIsIndependentOfRunLog(t *testing.T) {
	root := t.TempDir()
	var store Store
	store.activity.add(root, 1, "", "", []workflow.WorkflowRecord{{CausationID: "a"}})
	req := WorkflowFollowUpRequest{Root: root, CausationID: "a", Content: `{"version":1,"runId":"a","threads":[]}`}
	saved, err := store.WorkflowFollowUp(req)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root, ".wuwei", "workflow-followups", digest([]byte("a"))+".json")
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(name, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	store.activity.saveMu.Lock()
	defer store.activity.saveMu.Unlock()
	done := make(chan error, 1)
	go func() {
		// A lost response leaves the client with its original (empty) hash.
		retry, err := store.WorkflowFollowUp(req)
		if err == nil && retry != saved {
			err = errors.New("identical write returned a different revision")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follow-up waited for workflow persistence")
	}
	if info, err := os.Stat(name); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("identical write replaced the snapshot: %v %v", info, err)
	}
}
