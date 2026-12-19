package acp

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UsageBucket represents a single rate-limit or quota window reported by an agent provider.
type UsageBucket struct {
	ID               string   `json:"id"`
	Group            string   `json:"group,omitempty"`
	GroupDescription string   `json:"group_description,omitempty"`
	Name             string   `json:"name"`
	Window           string   `json:"window,omitempty"`
	RemainingPercent *float64 `json:"remaining_percent,omitempty"`
	UsedPercent      *float64 `json:"used_percent,omitempty"`
	ResetTime        string   `json:"reset_time,omitempty"`
	Detail           string   `json:"detail,omitempty"`
}

// ProviderUsage summarizes remaining quota and recent local usage for one agent CLI.
type ProviderUsage struct {
	Provider      string        `json:"provider"`
	Name          string        `json:"name"`
	Installed     bool          `json:"installed"`
	Status        string        `json:"status"` // "ok" | "local_only" | "unavailable" | "error"
	Plan          string        `json:"plan,omitempty"`
	Credits       string        `json:"credits,omitempty"`
	Source        string        `json:"source,omitempty"`
	UpdatedAt     string        `json:"updated_at,omitempty"`
	TokensTotal   int64         `json:"tokens_total,omitempty"`
	TokensToday   int64         `json:"tokens_today,omitempty"`
	ContextWindow int64         `json:"context_window,omitempty"`
	Buckets       []UsageBucket `json:"buckets,omitempty"`
	Error         string        `json:"error,omitempty"`
}

// AgentUsageSnapshot aggregates usage across all known Wuwei agent providers.
type AgentUsageSnapshot struct {
	CheckedAt string          `json:"checked_at"`
	Providers []ProviderUsage `json:"providers"`
}

// Usage collects live quota and local usage telemetry across Antigravity, Codex, Claude Code, and Gemini CLI.
func (m *Manager) Usage(ctx context.Context) AgentUsageSnapshot {
	cfg := m.config()
	pathEnv := enrichedPath(os.Getenv("PATH"))
	home, _ := os.UserHomeDir()
	now := time.Now().UTC()

	type slot struct {
		idx int
		fn  func() ProviderUsage
	}

	agyTarget := firstNonEmpty(strings.TrimSpace(cfg.Providers["herdr:agy"].Command), "agy")
	codexTarget := firstNonEmpty(strings.TrimSpace(cfg.Providers["herdr:codex"].Command), "codex")
	claudeTarget := firstNonEmpty(strings.TrimSpace(cfg.Providers["herdr:claude"].Command), "claude")
	geminiTarget := firstNonEmpty(strings.TrimSpace(cfg.Providers["herdr:gemini"].Command), "gemini")

	jobs := []slot{
		{0, func() ProviderUsage { return collectAgyUsage(ctx, agyTarget, pathEnv, now) }},
		{1, func() ProviderUsage { return collectCodexUsage(codexTarget, pathEnv, home, now) }},
		{2, func() ProviderUsage { return collectClaudeUsage(claudeTarget, pathEnv, home, now) }},
		{3, func() ProviderUsage { return collectGeminiUsage(geminiTarget, pathEnv, home, now) }},
	}

	results := make([]ProviderUsage, len(jobs))
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func(j slot) {
			defer wg.Done()
			results[j.idx] = j.fn()
		}(job)
	}
	wg.Wait()

	return AgentUsageSnapshot{
		CheckedAt: now.Format(time.RFC3339),
		Providers: results,
	}
}

func pctPtr(v float64) *float64 {
	clamped := math.Max(0, math.Min(100, math.Round(v*10)/10))
	return &clamped
}

func collectAgyUsage(ctx context.Context, target, pathEnv string, now time.Time) ProviderUsage {
	out := ProviderUsage{
		Provider: "agy",
		Name:     "Antigravity (agy)",
		Status:   "unavailable",
	}
	bin, ok := herdrAgentPath(target, pathEnv)
	if !ok {
		return out
	}
	out.Installed = true
	out.Source = "agy usage --json"

	tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, bin, "usage", "--json")
	cmd.Env = append(os.Environ(), "PATH="+pathEnv)
	hideUsageWindow(cmd)
	raw, err := cmd.Output()
	if err != nil {
		out.Status = "error"
		out.Error = strings.TrimSpace(err.Error())
		return out
	}
	buckets, parseErr := parseAgyUsageJSON(raw)
	if parseErr != nil {
		out.Status = "error"
		out.Error = parseErr.Error()
		return out
	}
	out.Buckets = buckets
	out.UpdatedAt = now.Format(time.RFC3339)
	if len(buckets) > 0 {
		out.Status = "ok"
	} else {
		out.Status = "local_only"
	}
	return out
}

type agyUsagePayload struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Command  *struct {
		Name string `json:"name"`
		Data *struct {
			Description string `json:"description"`
			Groups      []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Buckets     []struct {
					ID                string   `json:"id"`
					Name              string   `json:"name"`
					Description       string   `json:"description"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func parseAgyUsageJSON(raw []byte) ([]UsageBucket, error) {
	var p agyUsagePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid agy usage output: %w", err)
	}
	var buckets []UsageBucket
	if p.Command != nil && p.Command.Data != nil {
		for _, g := range p.Command.Data.Groups {
			for _, b := range g.Buckets {
				var rem, used *float64
				if b.RemainingFraction != nil {
					r := *b.RemainingFraction * 100
					rem = pctPtr(r)
					used = pctPtr(100 - r)
				}
				buckets = append(buckets, UsageBucket{
					ID:               cmp.Or(b.ID, g.Name+"-"+b.Name),
					Group:            g.Name,
					GroupDescription: g.Description,
					Name:             b.Name,
					Window:           b.Window,
					RemainingPercent: rem,
					UsedPercent:      used,
					ResetTime:        strings.TrimSpace(b.ResetTime),
					Detail:           strings.TrimSpace(b.Description),
				})
			}
		}
	}
	if len(buckets) > 0 || strings.TrimSpace(p.Response) == "" {
		return buckets, nil
	}
	// Fallback to TSV response lines if command.data.groups is absent.
	for i, line := range strings.Split(strings.TrimSpace(p.Response), "\n") {
		cols := strings.Split(line, "\t")
		if len(cols) < 3 {
			continue
		}
		pctStr := strings.TrimSuffix(strings.TrimSpace(cols[2]), "%")
		var rem, used *float64
		if v, err := strconv.ParseFloat(pctStr, 64); err == nil {
			rem = pctPtr(v)
			used = pctPtr(100 - v)
		}
		reset := ""
		if len(cols) >= 4 {
			reset = strings.TrimSpace(cols[3])
		}
		buckets = append(buckets, UsageBucket{
			ID:               fmt.Sprintf("agy-tsv-%d", i),
			Group:            strings.TrimSpace(cols[0]),
			Name:             strings.TrimSpace(cols[1]),
			RemainingPercent: rem,
			UsedPercent:      used,
			ResetTime:        reset,
		})
	}
	return buckets, nil
}

func collectCodexUsage(target, pathEnv, home string, now time.Time) ProviderUsage {
	out := ProviderUsage{
		Provider: "codex",
		Name:     "Codex",
		Status:   "unavailable",
	}
	if _, ok := herdrAgentPath(target, pathEnv); ok {
		out.Installed = true
	}
	if home == "" {
		return out
	}
	sessionsDir := filepath.Join(home, ".codex", "sessions")
	parsed := parseCodexSessionsDir(sessionsDir, now)
	if parsed.found {
		out.Installed = true
		out.Plan = parsed.plan
		out.Credits = parsed.credits
		out.Buckets = parsed.buckets
		out.TokensTotal = parsed.tokensTotal
		out.TokensToday = parsed.tokensToday
		out.ContextWindow = parsed.contextWindow
		out.UpdatedAt = parsed.updatedAt
		out.Source = "codex session rate_limits"
		if len(parsed.buckets) > 0 {
			out.Status = "ok"
		} else {
			out.Status = "local_only"
		}
	} else if out.Installed {
		out.Status = "local_only"
		out.Source = "codex"
	}
	return out
}

type codexSessionSummary struct {
	found         bool
	plan          string
	credits       string
	buckets       []UsageBucket
	tokensTotal   int64
	tokensToday   int64
	contextWindow int64
	updatedAt     string
}

type codexLimitWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes int      `json:"window_minutes"`
	ResetsAt      int64    `json:"resets_at"`
}

type codexEventLine struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type string `json:"type"`
		Info *struct {
			TotalTokenUsage *struct {
				TotalTokens int64 `json:"total_tokens"`
			} `json:"total_token_usage"`
			ModelContextWindow int64 `json:"model_context_window"`
		} `json:"info"`
		RateLimits *struct {
			LimitID   string            `json:"limit_id"`
			PlanType  string            `json:"plan_type"`
			Primary   *codexLimitWindow `json:"primary"`
			Secondary *codexLimitWindow `json:"secondary"`
			Credits   *struct {
				HasCredits bool   `json:"has_credits"`
				Unlimited  bool   `json:"unlimited"`
				Balance    string `json:"balance"`
			} `json:"credits"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

func formatCodexWindow(minutes int) (window, label string) {
	switch {
	case minutes >= 9000:
		days := int(math.Round(float64(minutes) / 1440.0))
		if days == 7 {
			return "weekly", "Weekly Limit Remaining"
		}
		return fmt.Sprintf("%dd", days), fmt.Sprintf("%d-Day Limit Remaining", days)
	case minutes >= 1200:
		return "24h", "Daily Limit Remaining"
	case minutes > 0 && minutes%60 == 0:
		h := minutes / 60
		return fmt.Sprintf("%dh", h), fmt.Sprintf("%d-Hour Limit Remaining", h)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes), fmt.Sprintf("%d-Min Limit Remaining", minutes)
	default:
		return "limit", "Quota Remaining"
	}
}

func parseCodexSessionsDir(sessionsDir string, now time.Time) codexSessionSummary {
	type fileEntry struct {
		path    string
		modTime time.Time
	}
	var files []fileEntry
	_ = filepath.WalkDir(sessionsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		files = append(files, fileEntry{path: path, modTime: info.ModTime()})
		return nil
	})
	if len(files) == 0 {
		return codexSessionSummary{}
	}
	slices.SortFunc(files, func(a, b fileEntry) int {
		if b.modTime.After(a.modTime) {
			return 1
		}
		if a.modTime.After(b.modTime) {
			return -1
		}
		return strings.Compare(b.path, a.path)
	})

	todayLocal := now.Local().Format("2006-01-02")
	var summary codexSessionSummary
	limitFiles := min(len(files), 30)

	for i := 0; i < limitFiles; i++ {
		f := files[i]
		isToday := f.modTime.Local().Format("2006-01-02") == todayLocal
		if summary.found && !isToday {
			break
		}
		latestLine, maxTokens := scanCodexRollout(f.path)
		if isToday && maxTokens > 0 {
			summary.tokensToday += maxTokens
		}
		if !summary.found && latestLine != nil {
			summary.found = true
			summary.updatedAt = cmp.Or(latestLine.Timestamp, f.modTime.UTC().Format(time.RFC3339))
			if latestLine.Payload.Info != nil {
				if latestLine.Payload.Info.TotalTokenUsage != nil {
					summary.tokensTotal = latestLine.Payload.Info.TotalTokenUsage.TotalTokens
				}
				summary.contextWindow = latestLine.Payload.Info.ModelContextWindow
			}
			if rl := latestLine.Payload.RateLimits; rl != nil {
				summary.plan = strings.TrimSpace(rl.PlanType)
				if rl.Credits != nil && rl.Credits.HasCredits {
					if rl.Credits.Unlimited {
						summary.credits = "Unlimited"
					} else if v, err := strconv.ParseFloat(strings.TrimSpace(rl.Credits.Balance), 64); err == nil {
						summary.credits = fmt.Sprintf("%.2f", v)
					} else {
						summary.credits = strings.TrimSpace(rl.Credits.Balance)
					}
				}
				addWindow := func(id string, w *codexLimitWindow) {
					if w == nil || w.UsedPercent == nil {
						return
					}
					win, label := formatCodexWindow(w.WindowMinutes)
					reset := ""
					if w.ResetsAt > 0 {
						reset = time.Unix(w.ResetsAt, 0).UTC().Format(time.RFC3339)
					}
					summary.buckets = append(summary.buckets, UsageBucket{
						ID:               id,
						Name:             label,
						Window:           win,
						RemainingPercent: pctPtr(100 - *w.UsedPercent),
						UsedPercent:      pctPtr(*w.UsedPercent),
						ResetTime:        reset,
					})
				}
				addWindow("codex-primary", rl.Primary)
				addWindow("codex-secondary", rl.Secondary)
			}
		}
	}
	return summary
}

func scanCodexRollout(path string) (*codexEventLine, int64) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0
	}
	defer file.Close()

	var latest *codexEventLine
	var maxTokens int64
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if !strings.Contains(string(line), `"token_count"`) {
			continue
		}
		var ev codexEventLine
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if ev.Payload.Type != "token_count" {
			continue
		}
		if ev.Payload.Info != nil && ev.Payload.Info.TotalTokenUsage != nil {
			if ev.Payload.Info.TotalTokenUsage.TotalTokens > maxTokens {
				maxTokens = ev.Payload.Info.TotalTokenUsage.TotalTokens
			}
		}
		if ev.Payload.RateLimits != nil {
			cp := ev
			latest = &cp
		} else if latest == nil && ev.Payload.Info != nil {
			cp := ev
			latest = &cp
		}
	}
	return latest, maxTokens
}

func collectClaudeUsage(target, pathEnv, home string, now time.Time) ProviderUsage {
	out := ProviderUsage{
		Provider: "claude",
		Name:     "Claude Code",
		Status:   "unavailable",
	}
	if _, ok := herdrAgentPath(target, pathEnv); ok {
		out.Installed = true
	}
	if home == "" {
		return out
	}
	projectsDir := filepath.Join(home, ".claude", "projects")
	total, today, latestMod := scanClaudeProjects(projectsDir, now)
	if total > 0 || today > 0 {
		out.Installed = true
		out.Status = "local_only"
		out.Source = "claude local sessions"
		out.TokensTotal = total
		out.TokensToday = today
		if !latestMod.IsZero() {
			out.UpdatedAt = latestMod.UTC().Format(time.RFC3339)
		}
	} else if out.Installed {
		out.Status = "local_only"
		out.Source = "claude"
	}
	return out
}

func scanClaudeProjects(projectsDir string, now time.Time) (total7d, today int64, latest time.Time) {
	cutoff := now.Add(-7 * 24 * time.Hour)
	todayKey := now.Local().Format("2006-01-02")
	var count int
	_ = filepath.WalkDir(projectsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.ModTime().Before(cutoff) {
			return nil
		}
		count++
		if count > 40 {
			return filepath.SkipAll
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		f, ferr := os.Open(path)
		if ferr != nil {
			return nil
		}
		defer f.Close()
		isToday := info.ModTime().Local().Format("2006-01-02") == todayKey
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			raw := sc.Bytes()
			if !strings.Contains(string(raw), `"usage"`) {
				continue
			}
			var rec struct {
				Message struct {
					Usage struct {
						InputTokens  int64 `json:"input_tokens"`
						OutputTokens int64 `json:"output_tokens"`
						CacheCreate  int64 `json:"cache_creation_input_tokens"`
						CacheRead    int64 `json:"cache_read_input_tokens"`
					} `json:"usage"`
				} `json:"message"`
			}
			if json.Unmarshal(raw, &rec) != nil {
				continue
			}
			u := rec.Message.Usage
			sum := u.InputTokens + u.OutputTokens + u.CacheCreate + u.CacheRead
			total7d += sum
			if isToday {
				today += sum
			}
		}
		return nil
	})
	return total7d, today, latest
}

func collectGeminiUsage(target, pathEnv, home string, now time.Time) ProviderUsage {
	out := ProviderUsage{
		Provider: "gemini",
		Name:     "Gemini CLI",
		Status:   "unavailable",
	}
	if _, ok := herdrAgentPath(target, pathEnv); ok {
		out.Installed = true
	}
	if home == "" {
		return out
	}
	tmpDir := filepath.Join(home, ".gemini", "tmp")
	total, today, latestMod := scanGeminiChats(tmpDir, now)
	if total > 0 || today > 0 {
		out.Installed = true
		out.Status = "local_only"
		out.Source = "gemini local chats"
		out.TokensTotal = total
		out.TokensToday = today
		if !latestMod.IsZero() {
			out.UpdatedAt = latestMod.UTC().Format(time.RFC3339)
		}
	} else if out.Installed {
		out.Status = "local_only"
		out.Source = "gemini"
	}
	return out
}

func scanGeminiChats(tmpDir string, now time.Time) (total7d, today int64, latest time.Time) {
	cutoff := now.Add(-7 * 24 * time.Hour)
	todayKey := now.Local().Format("2006-01-02")
	var count int
	_ = filepath.WalkDir(tmpDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".json") {
			return nil
		}
		if !strings.Contains(filepath.ToSlash(path), "/chats/") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.ModTime().Before(cutoff) {
			return nil
		}
		count++
		if count > 40 {
			return filepath.SkipAll
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		var chat struct {
			Messages []struct {
				Tokens struct {
					Input  int64 `json:"input"`
					Output int64 `json:"output"`
					Total  int64 `json:"total"`
				} `json:"tokens"`
			} `json:"messages"`
		}
		if json.Unmarshal(raw, &chat) != nil {
			return nil
		}
		isToday := info.ModTime().Local().Format("2006-01-02") == todayKey
		for _, msg := range chat.Messages {
			sum := msg.Tokens.Total
			if sum == 0 {
				sum = msg.Tokens.Input + msg.Tokens.Output
			}
			total7d += sum
			if isToday {
				today += sum
			}
		}
		return nil
	})
	return total7d, today, latest
}
