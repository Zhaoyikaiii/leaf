package index

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

// Follow-ups have their own lifetime. The bounded run log is also rewritten by
// the scheduler, so keep conversation snapshots out of its update path.
type WorkflowFollowUpRequest struct {
	Root         string `json:"root"`
	CausationID  string `json:"causation_id"`
	Content      string `json:"content,omitempty"` // empty means read
	ExpectedHash string `json:"expected_hash,omitempty"`
}

type WorkflowFollowUpState struct {
	Content     string `json:"content,omitempty"`
	ContentHash string `json:"content_hash"`
}

const followUpLimit = 4 << 20

func validFollowUp(raw []byte, cause string) bool {
	var header struct {
		Version int    `json:"version"`
		RunID   string `json:"runId"`
		Threads []struct {
			Turns []map[string]any `json:"turns"`
		} `json:"threads"`
	}
	if json.Unmarshal(raw, &header) != nil || header.Version != 1 || header.RunID != cause || header.Threads == nil {
		return false
	}
	for _, thread := range header.Threads {
		// A null thread also decodes to the zero value, with no turns.
		if len(thread.Turns) == 0 {
			return false
		}
		for _, turn := range thread.Turns {
			id, _ := turn["id"].(string)
			_, request := turn["request"].(string)
			_, reply := turn["reply"].(string)
			tools, ok := turn["tools"].([]any)
			// JSON numbers decoded into any are finite float64 values.
			_, started := turn["started"].(float64)
			if strings.TrimSpace(id) == "" || !request || !reply || !started || !ok {
				return false
			}
			for _, tool := range tools {
				if _, ok := tool.(string); !ok {
					return false
				}
			}
			switch turn["status"] {
			case "running", "blocked":
			case "ok", "error", "stopped":
				if _, ok := turn["finished"].(float64); !ok {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

func readWorkflowSnapshot(dir *os.Root, name string, limit int64) ([]byte, error) {
	// Opening a FIFO can block before we can inspect its file descriptor.
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, ErrInvalidEdit
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		f.Close()
		return nil, ErrInvalidEdit
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, ErrInvalidEdit
	}
	return raw, closeErr
}

func (s *Store) WorkflowFollowUp(req WorkflowFollowUpRequest) (WorkflowFollowUpState, error) {
	var result WorkflowFollowUpState
	if req.Root == "" || strings.TrimSpace(req.CausationID) == "" || len(req.CausationID) > 512 || len(req.Content) > followUpLimit {
		return result, ErrInvalidEdit
	}
	a := &s.activity
	a.mu.Lock()
	if !a.loaded || (a.root == req.Root && a.loadErr != nil) {
		a.mu.Unlock()
		a.ensureLoaded(req.Root)
		a.mu.Lock()
	}
	if a.root != req.Root {
		a.mu.Unlock()
		return result, ErrInvalidEdit
	}
	found := false
	for _, trace := range a.traces {
		for _, record := range trace.Records {
			if record.CausationID == req.CausationID {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	a.mu.Unlock()
	dir, err := os.OpenRoot(req.Root)
	if err != nil {
		return result, err
	}
	defer dir.Close()
	const folder = ".wuwei/workflow-followups"
	key := digest([]byte(req.CausationID))
	name := folder + "/" + key + ".json"
	if req.Content != "" {
		if !validFollowUp([]byte(req.Content), req.CausationID) {
			return result, ErrInvalidEdit
		}
		unlock, err := lockWorkflowFile(dir, ".wuwei/.workflow-followup.lock")
		if err != nil {
			return result, err
		}
		defer unlock()
	}
	raw, err := readWorkflowSnapshot(dir, name, followUpLimit)
	if err == nil {
		if !validFollowUp(raw, req.CausationID) {
			return result, ErrInvalidEdit
		}
		result.ContentHash = digest(raw)
		if req.Content == "" {
			result.Content = string(raw)
			return result, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return result, err
	} else if !found {
		return result, ErrInvalidEdit
	}
	if req.Content == "" {
		return result, nil
	}
	hash := digest([]byte(req.Content))
	if hash == result.ContentHash {
		return result, nil
	}
	if req.ExpectedHash != result.ContentHash {
		return result, &HashConflict{name, result.ContentHash}
	}
	if err := dir.MkdirAll(folder, 0700); err != nil {
		return result, err
	}
	tmp, err := stageNote(dir, name, req.Content, 0600)
	if err != nil {
		return result, err
	}
	defer dir.Remove(tmp)
	if err := dir.Rename(tmp, name); err != nil {
		return result, err
	}
	result.ContentHash = hash
	return result, nil
}
