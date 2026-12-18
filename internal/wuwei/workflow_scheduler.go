package wuwei

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"wuwei.local/app/internal/acp"
	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/workflow"
)

type WorkflowRunRequest struct {
	Root       string `json:"root,omitempty"`
	WorkflowID string `json:"workflow_id"`
	SkipNext   bool   `json:"skip_next,omitempty"`
}

type WorkflowReviewRequest struct {
	Root         string   `json:"root"`
	CausationID  string   `json:"causation_id,omitempty"`
	CausationIDs []string `json:"causation_ids,omitempty"`
	Acknowledged bool     `json:"acknowledged"`
}

func setWorkflowAcknowledged(a *application, _ context.Context, req WorkflowReviewRequest) (index.WorkflowView, error) {
	if req.Root != a.root || (req.CausationID != "" && len(req.CausationIDs) > 0) {
		return index.WorkflowView{}, index.ErrInvalidEdit
	}
	ids := req.CausationIDs
	if req.CausationID != "" {
		ids = []string{req.CausationID}
	}
	if err := a.store.SetWorkflowAcknowledged(a.root, ids, req.Acknowledged); err != nil {
		return index.WorkflowView{}, err
	}
	a.scheduleIndex([]string{index.WorkflowsFilename})
	return a.store.Workflows(a.root)
}

type WorkflowPauseRequest struct {
	Root        string `json:"root"`
	WorkflowID  string `json:"workflow_id"`
	CausationID string `json:"causation_id"`
	RecordID    string `json:"record_id"`
	Paused      bool   `json:"paused"`
}

// Pin the store without holding the host lock across an agent RPC. A vault
// switch cancels the request before waiting for the old store's jobs.
func pinnedWorkflowCall[Req, Res any](h *libraryHost, ctx context.Context, req Req, run operation[Req, Res]) (Res, error) {
	var zero Res
	if err := cmp.Or(ctx.Err(), h.ctx.Err()); err != nil {
		return zero, err
	}
	h.mu.RLock()
	a := h.current
	if a != nil {
		a.jobs.Add(1)
	}
	h.mu.RUnlock()
	if a == nil {
		return zero, errNoLibrary
	}
	defer a.jobs.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	if err := a.ctx.Err(); err != nil {
		return zero, err
	}
	return run(a, ctx, req)
}

func setWorkflowPaused(a *application, ctx context.Context, req WorkflowPauseRequest) (index.WorkflowView, error) {
	if req.Root != a.root || req.WorkflowID == "" || req.CausationID == "" || req.RecordID == "" {
		return index.WorkflowView{}, index.ErrInvalidEdit
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := a.store.SetWorkflowRunPaused(ctx, req.WorkflowID, req.CausationID, req.RecordID, req.Paused); err != nil {
		return index.WorkflowView{}, err
	}
	a.scheduleIndex([]string{index.WorkflowsFilename})
	return a.store.Workflows(a.root)
}

func workflowProviderID(agent string) string {
	agent = strings.TrimSpace(agent)
	if prefix, id, ok := strings.Cut(agent, ":"); ok && strings.EqualFold(prefix, "herdr") {
		return id
	}
	return agent
}

func builtinWorkflowAgent(name string) string {
	switch id := strings.ToLower(name); id {
	case "agy", "antigravity", "codex", "claude", "gemini", "opencode":
		return id
	}
	return ""
}

// Vault files select an agent ID. Only operator configuration may supply a
// command other than one of the built-in executable names.
func workflowAgentCommand(cfg acp.Config, agent string) (string, []string, error) {
	agent = strings.TrimSpace(agent)
	id := workflowProviderID(agent)
	builtin := builtinWorkflowAgent(id)
	cmd := cmp.Or(builtin, id)
	for _, key := range []string{agent, "herdr:" + cmd} {
		if custom, ok := cfg.Providers[key]; ok && cmd != "" {
			if command := cmp.Or(strings.TrimSpace(custom.Command), builtin); command != "" {
				return command, slices.Clone(custom.Args), nil
			}
		}
	}
	if builtin == "" {
		return "", nil, fmt.Errorf("%w: unsupported workflow agent %q", index.ErrInvalidEdit, agent)
	}
	return builtin, nil, nil
}

func workflowAgentArgs(cmd string, args []string, action workflow.WorkflowAction) ([]string, error) {
	// Herdr may run the command on a different OS from Wuwei.
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(strings.ReplaceAll(cmd, `\`, "/"))), ".exe")
	if builtinWorkflowAgent(base) == "" {
		base = cmp.Or(builtinWorkflowAgent(workflowProviderID(action.Agent)), base)
	}
	args, err := applyModelArgs(base, action.Model, args)
	if err != nil {
		return nil, err
	}
	args = applyPermissionArgs(base, action.Permission, args)
	if slices.Contains(args, "--") {
		return args, nil
	}
	if (base == "agy" || base == "gemini") && !hasPromptFlag(args) {
		args = append(args, "-i")
	}
	// SpawnHerdr appends the trimmed prompt as a single, separate argument.
	if strings.HasPrefix(strings.TrimSpace(action.Prompt), "-") && !endsWithPromptFlag(args) {
		args = append(args, "--")
	}
	return args, nil
}

func (h *libraryHost) dispatchWorkflowAgent(a *application, mgr *acp.Manager, ctx context.Context, root, workflowID string, action workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
	cmd, args, err := workflowAgentCommand(h.getAgentConfig(), action.Agent)
	if err != nil {
		return index.WorkflowAgentResult{}, err
	}
	args, err = workflowAgentArgs(cmd, args, action)
	if err != nil {
		return index.WorkflowAgentResult{}, err
	}
	term, err := mgr.SpawnWorkflowHerdr(ctx, acp.SpawnHerdrRequest{
		WorkflowID: workflowID,
		NodeID:     action.ID,
		VaultRoot:  root,
		Machine:    strings.TrimSpace(action.Machine),
		Cwd:        strings.TrimSpace(action.Cwd),
		Name:       workflowTerminalName(action.ID, time.Now()),
		Command:    cmd,
		Args:       args,
		Prompt:     action.Prompt,
	})
	if err != nil {
		return index.WorkflowAgentResult{}, err
	}
	control := acp.NewHerdrTraceControl(term)
	return index.WorkflowAgentResult{
		Terminal:     term.Address,
		SetPaused:    control.SetPaused,
		TrackContext: a.ctx,
		Track: func(update func(status, output, errMsg string, done bool)) {
			a.jobs.Go(func() {
				mgr.TrackHerdrTrace(a.ctx, control, func(u acp.HerdrTraceUpdate) {
					update(u.Status, u.Output, u.Error, u.Done)
					if u.Done && a.ctx.Err() == nil {
						a.scheduleIndex([]string{index.WorkflowsFilename})
					}
				})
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
		// Herdr allows 32 characters including the prefix, clock and random suffix.
		if b.Len() >= 17 {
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

func endsWithPromptFlag(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[len(args)-1] {
	case "-i", "--prompt", "--prompt-interactive":
		return true
	}
	return false
}

func insertWorkflowFlags(args []string, flags ...string) []string {
	i := slices.Index(args, "--")
	if i < 0 {
		i = len(args)
		if endsWithPromptFlag(args) {
			i--
		}
	}
	return slices.Insert(args, i, flags...)
}

func applyModelArgs(base, model string, args []string) ([]string, error) {
	if model == "" {
		return args, nil
	}
	if !workflow.ValidModelID(model) {
		return nil, fmt.Errorf("%w: invalid workflow model %q for %s", index.ErrInvalidEdit, model, base)
	}
	if hasModelFlag(args) {
		return args, nil
	}
	return insertWorkflowFlags(args, "--model", model), nil
}

func hasModelFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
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
		return insertWorkflowFlags(args, "--dangerously-skip-permissions")
	case "gemini":
		return insertWorkflowFlags(args, "--yolo")
	case "codex":
		return insertWorkflowFlags(args, "--dangerously-bypass-approvals-and-sandbox")
	default:
		return args
	}
}

func hasPermissionFlag(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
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
		if a.ctx.Err() != nil {
			return
		}
		if (r.Enabled != nil && !*r.Enabled) || r.Trigger.Type != "schedule" {
			continue
		}
		key := r.ID + "\x00" + r.Trigger.Cron
		if last, ok := lastFired[key]; ok && last == minuteKey {
			continue
		}
		sched, err := workflow.ParseCron(r.Trigger.Cron)
		if err != nil || !sched.Matches(now) {
			continue
		}
		if !a.store.ClaimScheduledRun(a.root, r.ID, r.Trigger.Cron, minuteKey) {
			fired = true
			continue
		}
		plan, err := a.store.RunScheduledWorkflowForCron(a.ctx, a.root, r.ID, r.Trigger.Cron, now)
		if (err != nil || (len(plan.Actions) == 0 && a.ctx.Err() != nil)) && !workflowMayHaveDispatched(plan, err) {
			if releaseErr := a.store.ReleaseScheduledClaim(a.root, r.ID, r.Trigger.Cron, minuteKey); releaseErr != nil {
				log.Printf("release workflow claim %q: %v", r.ID, releaseErr)
			}
			continue
		}
		lastFired[key] = minuteKey
		if len(plan.Actions) > 0 {
			fired = true
		}
	}
	if fired {
		a.scheduleIndex([]string{index.WorkflowsFilename})
	}
}

// A cancelled request may have reached Herdr before the reply was lost.
// The engine also records dispatch errors as text on individual actions.
func workflowMayHaveDispatched(plan workflow.WorkflowPlan, err error) bool {
	return errors.Is(err, acp.ErrWorkflowDispatchUncertain) || slices.ContainsFunc(plan.Actions, func(r workflow.WorkflowRecord) bool {
		return r.Status == "applied" || r.Status == "running" || r.Terminal != "" ||
			strings.Contains(r.Error, acp.ErrWorkflowDispatchUncertain.Error())
	})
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
	var next time.Time
	if req.SkipNext {
		view, err := a.store.Workflows(a.root)
		if err != nil {
			return workflow.WorkflowPlan{}, err
		}
		for _, r := range view.Workflows {
			if r.ID == req.WorkflowID && r.Trigger.Type == "schedule" && (r.Enabled == nil || *r.Enabled) {
				if sched, perr := workflow.ParseCron(r.Trigger.Cron); perr == nil {
					next = sched.Next(now)
				}
				break
			}
		}
	}
	var finish func(bool) error
	if !next.IsZero() {
		var err error
		finish, err = a.store.ReserveSkippedSchedule(req.WorkflowID, next)
		if err != nil {
			return workflow.WorkflowPlan{}, fmt.Errorf("reserve workflow skip %q: %w", req.WorkflowID, err)
		}
		defer finish(false)
	}
	plan, err := a.store.RunWorkflowNow(ctx, a.root, req.WorkflowID, now)
	hasActions := err == nil && len(plan.Actions) > 0
	if finish != nil {
		// A terminal outlives its HTTP request. Even one successful or
		// uncertain dispatch must keep the skip, including a partial run.
		dispatched := workflowMayHaveDispatched(plan, err)
		// The engine also reports definite action failures with a nil error.
		success := hasActions && !slices.ContainsFunc(plan.Actions, func(r workflow.WorkflowRecord) bool {
			return r.Error != "" || r.Status == "failed" || r.Status == "blocked"
		})
		if finishErr := finish(success || dispatched); finishErr != nil {
			err = errors.Join(err, fmt.Errorf("finalize workflow skip %q: %w", req.WorkflowID, finishErr))
		}
	}
	if hasActions {
		a.scheduleIndex([]string{index.WorkflowsFilename})
	}
	return plan, err
}
