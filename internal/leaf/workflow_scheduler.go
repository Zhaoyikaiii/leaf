package leaf

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"leaf.local/app/internal/acp"
	"leaf.local/app/internal/index"
	"leaf.local/app/internal/workflow"
)

type WorkflowRunRequest struct {
	Root       string `json:"root,omitempty"`
	WorkflowID string `json:"workflow_id"`
	SkipNext   bool   `json:"skip_next,omitempty"`
}

func (h *libraryHost) dispatchWorkflowAgent(ctx context.Context, root string, _ workflow.EntityChange, action workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
	agent := strings.TrimSpace(action.Agent)
	if agent == "" {
		return index.WorkflowAgentResult{}, errors.New("missing agent")
	}
	cmd := strings.TrimPrefix(agent, "herdr:")
	var args []string
	cfg := h.getAgentConfig()
	for _, key := range []string{agent, "herdr:" + cmd} {
		if custom, ok := cfg.Providers[key]; ok {
			if c := strings.TrimSpace(custom.Command); c != "" {
				cmd = c
			}
			if len(custom.Args) > 0 {
				args = append([]string(nil), custom.Args...)
			}
			break
		}
	}
	base := strings.ToLower(strings.TrimSuffix(cmd, ".exe"))
	args = applyModelArgs(base, action.Model, args)
	args = applyPermissionArgs(base, action.Permission, args)
	if (base == "agy" || base == "gemini") && !hasPromptFlag(args) {
		args = append(args, "-i")
	}
	mgr := h.ensureAgent()
	term, err := mgr.SpawnHerdr(ctx, acp.SpawnHerdrRequest{
		VaultRoot: root,
		Machine:   strings.TrimSpace(action.Machine),
		Cwd:       strings.TrimSpace(action.Cwd),
		Name:      workflowTerminalName(action.ID, time.Now()),
		Command:   cmd,
		Args:      args,
		Prompt:    action.Prompt,
	})
	if err != nil {
		return index.WorkflowAgentResult{}, err
	}
	addr := strings.TrimSpace(term.Address)
	return index.WorkflowAgentResult{
		Terminal: addr,
		Track: func(update func(status, output, errMsg string, done bool)) {
			mgr.TrackHerdrTrace(h.ctx, addr, func(u acp.HerdrTraceUpdate) {
				update(u.Status, u.Output, u.Error, u.Done)
				if u.Done {
					if a, appErr := h.activeApp(); appErr == nil && a.root == root {
						a.scheduleIndex([]string{index.WorkflowsFilename})
					}
				}
			})
		},
	}, nil
}

func workflowTerminalName(actionID string, now time.Time) string {
	raw := strings.ToLower(strings.TrimSpace(actionID))
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case !prevDash && b.Len() > 0:
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 24 {
			break
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "agent"
	}
	var suffix [2]byte
	_, _ = rand.Read(suffix[:])
	return fmt.Sprintf("wf-%s-%s-%s", base, now.Format("150405"), hex.EncodeToString(suffix[:]))
}

func applyModelArgs(base, model string, args []string) []string {
	m := strings.TrimSpace(model)
	if m == "" || hasModelFlag(args) {
		return args
	}
	switch base {
	case "agy", "antigravity", "codex", "claude", "gemini", "opencode":
		return append(args, "--model", m)
	default:
		return append(args, "--model", m)
	}
}

func hasModelFlag(args []string) bool {
	for _, a := range args {
		if a == "--model" || a == "-m" || strings.HasPrefix(a, "--model=") {
			return true
		}
	}
	return false
}

func applyPermissionArgs(base, permission string, args []string) []string {
	if strings.TrimSpace(permission) != "yolo" || hasPermissionFlag(args) {
		return args
	}
	switch base {
	case "agy", "antigravity", "claude":
		return append(args, "--dangerously-skip-permissions")
	case "gemini":
		return append(args, "--yolo")
	case "codex":
		return append(args, "--dangerously-bypass-approvals-and-sandbox")
	default:
		return args
	}
}

func hasPermissionFlag(args []string) bool {
	for _, a := range args {
		switch a {
		case "--dangerously-skip-permissions", "--dangerously-bypass-approvals-and-sandbox", "--yolo", "-y", "--full-auto":
			return true
		}
	}
	return false
}

func hasPromptFlag(args []string) bool {
	for _, a := range args {
		if a == "-i" || a == "-p" || a == "--prompt" || a == "--print" || a == "--prompt-interactive" {
			return true
		}
	}
	return false
}

func (a *application) startWorkflowScheduler() {
	a.jobs.Go(func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		lastFired := map[string]int64{}
		for {
			select {
			case <-a.ctx.Done():
				return
			case now := <-ticker.C:
				a.tickWorkflowSchedules(now, lastFired)
			}
		}
	})
}

func (a *application) tickWorkflowSchedules(now time.Time, lastFired map[string]int64) {
	if !index.HasWorkflows(a.root) {
		return
	}
	view, err := a.store.Workflows(a.root)
	if err != nil || view.Error != "" {
		return
	}
	minuteKey := now.Truncate(time.Minute).Unix()
	fired := false
	for _, r := range view.Workflows {
		if (r.Enabled != nil && !*r.Enabled) || r.Trigger.Type != "schedule" {
			continue
		}
		key := r.ID + "\x00" + r.Trigger.Cron
		if lastFired[key] == minuteKey {
			continue
		}
		sched, err := workflow.ParseCron(r.Trigger.Cron)
		if err != nil || !sched.Matches(now) {
			continue
		}
		lastFired[key] = minuteKey
		if a.store.ConsumeSkippedSchedule(r.ID, minuteKey) {
			fired = true
			continue
		}
		if plan, err := a.store.RunScheduledWorkflow(a.ctx, a.root, r.ID, now); err == nil && len(plan.Actions) > 0 {
			fired = true
		}
	}
	if fired {
		a.scheduleIndex([]string{index.WorkflowsFilename})
	}
}

func runScheduledWorkflow(a *application, ctx context.Context, req WorkflowRunRequest) (workflow.WorkflowPlan, error) {
	if req.Root != "" && req.Root != a.root {
		return workflow.WorkflowPlan{}, index.ErrInvalidEdit
	}
	if strings.TrimSpace(req.WorkflowID) == "" {
		return workflow.WorkflowPlan{}, index.ErrInvalidEdit
	}
	if _, err := a.awaitSnapshot(ctx); err != nil {
		return workflow.WorkflowPlan{}, err
	}
	now := time.Now()
	if req.SkipNext {
		if view, err := a.store.Workflows(a.root); err == nil {
			for _, r := range view.Workflows {
				if r.ID == req.WorkflowID && r.Trigger.Type == "schedule" {
					if sched, perr := workflow.ParseCron(r.Trigger.Cron); perr == nil {
						if next := sched.Next(now); !next.IsZero() {
							a.store.SkipScheduledRun(r.ID, next)
						}
					}
					break
				}
			}
		}
	}
	plan, err := a.store.RunScheduledWorkflow(ctx, a.root, req.WorkflowID, now)
	if err == nil && len(plan.Actions) > 0 {
		a.scheduleIndex([]string{index.WorkflowsFilename})
	}
	return plan, err
}
