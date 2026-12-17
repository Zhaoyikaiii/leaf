package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

type ModelChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Other session options can have boolean values or unrelated option shapes.
type modelOptions struct {
	ConfigOptions []json.RawMessage `json:"configOptions"`
	Models        *struct {
		Current   string `json:"currentModelId"`
		Available []struct {
			ID   string `json:"modelId"`
			Name string `json:"name"`
		} `json:"availableModels"`
	} `json:"models"`
}

type modelOption struct {
	ID       string             `json:"id"`
	Category string             `json:"category"`
	Current  string             `json:"currentValue"`
	Options  []modelSelectEntry `json:"options"`
}

// A select entry is either a value or a SessionConfigSelectGroup.
type modelSelectEntry struct {
	Value   string             `json:"value"`
	Name    string             `json:"name"`
	Options []modelSelectEntry `json:"options"`
}

// Prefer the model option, which keeps the agent's reasoning effort separate.
// Older agents expose a combined model ID and only support session/set_model.
func (o modelOptions) catalog(caps *Capabilities) string {
	add := func(id, name string) {
		if id != "" && !slices.ContainsFunc(caps.Models, func(m ModelChoice) bool { return m.ID == id }) {
			caps.Models = append(caps.Models, ModelChoice{ID: id, Name: firstNonEmpty(name, id)})
		}
	}
	for _, raw := range o.ConfigOptions {
		var option modelOption
		if json.Unmarshal(raw, &option) != nil || option.ID == "" || (option.Category != "model" && option.ID != "model") {
			continue
		}
		for _, item := range option.Options {
			add(item.Value, item.Name)
			for _, sub := range item.Options {
				add(sub.Value, sub.Name)
			}
		}
		if len(caps.Models) > 0 {
			caps.DefaultModel = option.Current
			return option.ID
		}
	}
	if o.Models != nil {
		caps.DefaultModel = o.Models.Current
		for _, item := range o.Models.Available {
			add(item.ID, item.Name)
		}
	}
	return ""
}

// This runs before session/prompt. A rejected selection must never dispatch the
// user's request to some other model.
func (s *cardSession) selectModel(ctx context.Context, requested string) (string, error) {
	model := firstNonEmpty(strings.TrimSpace(requested), s.caps.DefaultModel)
	if model == s.model {
		return model, nil
	}
	if model == "" || (model != s.caps.DefaultModel && !slices.ContainsFunc(s.caps.Models, func(m ModelChoice) bool { return m.ID == model })) {
		return s.model, fmt.Errorf("当前智能体未提供模型 %q，请刷新模型列表或选择默认模型", model)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	params := map[string]string{"sessionId": s.sessionID}
	method := "session/set_model"
	var result modelOptions
	var dst any
	if s.modelOption == "" {
		params["modelId"] = model
	} else {
		method = "session/set_config_option"
		dst = &result
		params["configId"], params["value"] = s.modelOption, model
	}
	sent := make(chan struct{})
	if err := s.conn.callSent(ctx, method, params, dst, sent); err != nil {
		// Only a request sent to the agent could have changed its selection.
		current := s.model
		select {
		case <-sent:
			current = ""
		default:
		}
		return current, fmt.Errorf("切换模型 %s 失败 %w", model, err)
	}
	if s.modelOption != "" {
		for _, raw := range result.ConfigOptions {
			var option modelOption
			if json.Unmarshal(raw, &option) == nil && option.ID == s.modelOption && option.Current == model {
				return model, nil
			}
		}
		return "", fmt.Errorf("智能体未确认切换到所选模型 %s", model)
	}
	return model, nil
}
