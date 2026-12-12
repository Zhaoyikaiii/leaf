package acp

import (
	"encoding/json"
	"strings"

	"leaf.local/app/internal/mcptools"
)

func buildPromptText(userText, vaultRoot string, firstTurn, sendContext bool, activeNote string, openNotes []string) string {
	var b strings.Builder
	if firstTurn {
		b.WriteString("<leaf-workspace>\n")
		b.WriteString("You are collaborating inside Leaf, an AI-native Markdown knowledge base.\n")
		b.WriteString("Vault root: ")
		b.WriteString(vaultRoot)
		b.WriteString("\n")
		b.WriteString("IMPORTANT: Always use the injected `leaf` MCP server tools (" + mcptools.Summary() + ") for reading, searching, creating, editing, moving, and validating notes. Call `describe_schema` before your first write or schema-aware query. Do NOT bypass Leaf MCP with direct shell or raw filesystem edits.\n")
		if sendContext {
			writeCanvasContext(&b, activeNote, openNotes)
		}
		b.WriteString("</leaf-workspace>\n\n")
	} else if sendContext {
		b.WriteString("<leaf-canvas-context>\n")
		writeCanvasContext(&b, activeNote, openNotes)
		b.WriteString("</leaf-canvas-context>\n\n")
	}
	b.WriteString(userText)
	return b.String()
}

func writeCanvasContext(b *strings.Builder, activeNote string, openNotes []string) {
	if activeNote == "" {
		b.WriteString("No focused note on canvas.\n")
	} else {
		b.WriteString("Currently focused note on canvas: ")
		b.WriteString(activeNote)
		b.WriteString("\n")
	}
	if len(openNotes) == 0 {
		b.WriteString("No open notes in current workspace group.\n")
	} else {
		limit := min(len(openNotes), 12)
		b.WriteString("Open notes in current workspace group: ")
		b.WriteString(strings.Join(openNotes[:limit], ", "))
		b.WriteString("\n")
	}
}

func extractContentText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var single struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Content *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &single); err == nil {
		if single.Text != "" {
			return single.Text
		}
		if single.Content != nil && single.Content.Text != "" {
			return single.Content.Text
		}
	}
	var list []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Content *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		var parts []string
		for _, item := range list {
			if item.Text != "" {
				parts = append(parts, item.Text)
			} else if item.Content != nil && item.Content.Text != "" {
				parts = append(parts, item.Content.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func compactJSON(raw json.RawMessage, maxLen int) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" || trimmed == "[]" {
		return ""
	}
	var buf strings.Builder
	var v any
	if err := json.Unmarshal(raw, &v); err == nil {
		if pretty, err := json.Marshal(v); err == nil {
			trimmed = string(pretty)
		}
	}
	if len(trimmed) <= maxLen {
		return trimmed
	}
	buf.WriteString(trimmed[:maxLen])
	buf.WriteString("…")
	return buf.String()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
