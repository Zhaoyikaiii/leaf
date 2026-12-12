package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"leaf.local/app/internal/acp"
)

var agentEvents = mygo.NewEvent[acp.Event]("leaf:agent")

// Agent exposes ACP agent orchestration to the Leaf desktop renderer.
type Agent struct {
	desktop *Desktop
	manager *acp.Manager

	winMu  sync.RWMutex
	window *mygo.Window
}

func newAgent(d *Desktop) *Agent {
	a := &Agent{desktop: d}
	a.manager = acp.NewManager(acp.Options{
		MCPTarget: func() (string, string, string, error) {
			exe, err := os.Executable()
			if err != nil {
				return "", "", "", err
			}
			prefs := d.Preferences()
			return exe, prefs.Root, prefs.Model, nil
		},
		Config: func() acp.Config {
			return d.Preferences().ACP
		},
		Emit: func(ev acp.Event) {
			if w := a.getWindow(); w != nil {
				_ = agentEvents.Emit(w, ev)
			}
		},
	})
	return a
}

func (a *Agent) getWindow() *mygo.Window {
	a.winMu.RLock()
	defer a.winMu.RUnlock()
	return a.window
}

func (a *Agent) setWindow(w *mygo.Window) {
	a.winMu.Lock()
	a.window = w
	a.winMu.Unlock()
}

func (a *Agent) Providers() []acp.ProviderInfo {
	return a.manager.Providers()
}

func (a *Agent) Proxy() acp.ProxyInfo {
	return a.manager.Proxy()
}

func (a *Agent) Config() acp.Config {
	cfg := a.desktop.Preferences().ACP
	if cfg.DefaultProvider == "" {
		cfg.DefaultProvider = acp.ProviderGemini
	}
	cfg.DefaultPolicy = acp.NormalizePolicy(string(cfg.DefaultPolicy))
	return cfg
}

func (a *Agent) SaveConfig(cfg acp.Config) error {
	clean := acp.Config{
		DefaultProvider: cfg.DefaultProvider,
		DefaultPolicy:   acp.NormalizePolicy(string(cfg.DefaultPolicy)),
		Proxy:           strings.TrimSpace(cfg.Proxy),
	}
	if clean.DefaultProvider != acp.ProviderGemini && clean.DefaultProvider != acp.ProviderCodex {
		clean.DefaultProvider = acp.ProviderGemini
	}
	if len(cfg.Providers) > 0 {
		clean.Providers = make(map[string]acp.ProviderConfig, len(cfg.Providers))
		for id, p := range cfg.Providers {
			cmd := strings.TrimSpace(p.Command)
			var args []string
			for _, arg := range p.Args {
				if trimmed := strings.TrimSpace(arg); trimmed != "" {
					args = append(args, trimmed)
				}
			}
			if cmd != "" || len(args) > 0 {
				clean.Providers[id] = acp.ProviderConfig{Command: cmd, Args: args}
			}
		}
	}
	return a.desktop.saveACPConfig(clean)
}

func (a *Agent) Start(ctx context.Context, req acp.StartRequest) (acp.SessionInfo, error) {
	if req.VaultRoot == "" {
		return acp.SessionInfo{}, errors.New("请重新打开知识库后再试")
	}
	return a.manager.Start(ctx, req)
}

func (a *Agent) Prompt(ctx context.Context, req acp.PromptRequest) error {
	if req.VaultRoot == "" {
		return errors.New("请重新打开知识库后再试")
	}
	return a.manager.Prompt(ctx, req)
}

func (a *Agent) Cancel(cardID, turnID string) error {
	return a.manager.Cancel(cardID, turnID)
}

func (a *Agent) SetPolicy(cardID, policy string) error {
	return a.manager.SetPolicy(cardID, policy)
}

func (a *Agent) RespondPermission(requestID, optionID string) error {
	return a.manager.RespondPermission(requestID, optionID)
}

func (a *Agent) Close(cardID string) error {
	return a.manager.Close(cardID)
}

func (a *Agent) CloseAll() {
	a.manager.CloseAll()
}
