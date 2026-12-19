package wuwei

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

type MCPInstallResult struct {
	Client     string `json:"client"`
	ConfigPath string `json:"config_path"`
	BackupPath string `json:"backup_path,omitempty"`
}

type mcpConfigDirs struct {
	goos               string
	homeDir, configDir func() (string, error)
}

func (dirs mcpConfigDirs) path(clientID string) (string, error) {
	base := dirs.homeDir
	var path string
	switch clientID {
	case "claude-code":
		path = ".claude.json"
	case "cursor":
		path = ".cursor/mcp.json"
	case "codex":
		path = ".codex/config.toml"
	case "claude-desktop":
		path = "Claude/claude_desktop_config.json"
		switch dirs.goos {
		case "darwin":
			path = "Library/Application Support/" + path
		case "windows":
			base = dirs.configDir
		default:
			path = ".config/" + path
		}
	default:
		return "", fmt.Errorf("unsupported MCP client %q", clientID)
	}
	dir, err := base()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, path), nil
}

// InstallMCPClient registers the current vault in the client's user configuration.
func InstallMCPClient(clientID, cli, root, model string) (MCPInstallResult, error) {
	dirs := mcpConfigDirs{runtime.GOOS, os.UserHomeDir, os.UserConfigDir}
	return dirs.install(clientID, cli, root, model)
}

func (dirs mcpConfigDirs) install(clientID, cli, root, model string) (MCPInstallResult, error) {
	cli, root = strings.TrimSpace(cli), strings.TrimSpace(root)
	if cli == "" {
		return MCPInstallResult{}, errors.New("Wuwei executable path is required")
	}
	if root == "" {
		return MCPInstallResult{}, errors.New("vault root is required")
	}
	args := []string{"mcp", "-root", root}
	if model != "" {
		args = append(args, "-model", model)
	}
	path, err := dirs.path(clientID)
	if err != nil {
		return MCPInstallResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return MCPInstallResult{}, err
	}

	var original, updated []byte
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return MCPInstallResult{}, fmt.Errorf("%s is not a regular file", path)
		}
		original, err = os.ReadFile(path)
		if err != nil {
			return MCPInstallResult{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return MCPInstallResult{}, err
	}
	if clientID == "codex" {
		updated, err = codexMCPConfig(original, cli, args)
	} else {
		updated, err = jsonMCPConfig(original, cli, args)
	}
	if err != nil {
		return MCPInstallResult{}, fmt.Errorf("cannot update %s: %w", path, err)
	}

	result := MCPInstallResult{Client: clientID, ConfigPath: path}
	if info != nil {
		result.BackupPath = path + ".wuwei.bak"
		if err := writeMCPConfig(result.BackupPath, original); err != nil {
			return MCPInstallResult{}, fmt.Errorf("cannot back up %s: %w", path, err)
		}
	}
	if err := writeMCPConfig(path, updated); err != nil {
		return MCPInstallResult{}, err
	}
	return result, nil
}

func writeMCPConfig(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".wuwei-mcp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func jsonMCPConfig(original []byte, cli string, args []string) ([]byte, error) {
	config := map[string]any{}
	if original != nil {
		decoder := json.NewDecoder(bytes.NewReader(original))
		decoder.UseNumber() // Keep large IDs and other numeric settings exact.
		if err := decoder.Decode(&config); err != nil {
			return nil, fmt.Errorf("invalid JSON configuration: %w", err)
		}
		if config == nil || len(bytes.TrimSpace(original[decoder.InputOffset():])) != 0 {
			return nil, errors.New("expected a single JSON object")
		}
	}
	servers := map[string]any{}
	if existing, ok := config["mcpServers"]; ok {
		servers, ok = existing.(map[string]any)
		if !ok {
			return nil, errors.New("mcpServers must be a JSON object")
		}
	}
	servers["wuwei"] = map[string]any{"command": cli, "args": args}
	config["mcpServers"] = servers
	data, err := json.MarshalIndent(config, "", "  ")
	return append(data, '\n'), err
}

func codexMCPConfig(original []byte, cli string, args []string) ([]byte, error) {
	nl := "\n"
	if bytes.Contains(original, []byte("\r\n")) {
		nl = "\r\n"
	}
	command, _ := json.Marshal(cli)
	arguments, _ := json.Marshal(args)
	body := "command = " + string(command) + nl + "args = " + string(arguments) + nl

	// Use source ranges so table-like lines in multiline strings and arrays
	// cannot trigger a replacement. Keep the header and standalone comments.
	var p unstable.Parser
	p.Reset(original)
	var out bytes.Buffer
	lineEnd := func(offset int) int {
		if n := bytes.IndexByte(original[offset:], '\n'); n >= 0 {
			return offset + n + 1
		}
		return len(original)
	}
	pos := 0
	for p.NextExpression() {
		node := p.Expression()
		if node.Kind == unstable.Table || node.Kind == unstable.ArrayTable {
			if pos != 0 {
				break
			}
			key := node.Child()
			if node.Kind != unstable.Table || string(key.Data) != "mcp_servers" ||
				key.Next() == nil || string(key.Next().Data) != "wuwei" || key.Next().Next() != nil {
				continue
			}
			pos = lineEnd(int(key.Raw.Offset))
			out.Write(original[:pos])
			if original[pos-1] != '\n' {
				out.WriteString(nl)
			}
			out.WriteString(body)
		} else if pos != 0 && node.Kind == unstable.KeyValue {
			start := bytes.LastIndexByte(original[:node.Raw.Offset], '\n') + 1
			out.Write(original[pos:start])
			pos = lineEnd(int(node.Raw.Offset + node.Raw.Length))
		}
	}
	if err := p.Error(); err != nil {
		return nil, fmt.Errorf("invalid TOML: %w", err)
	}
	out.Write(original[pos:])
	if pos == 0 {
		if len(original) > 0 {
			if !bytes.HasSuffix(original, []byte("\n")) {
				out.WriteString(nl)
			}
			if !bytes.HasSuffix(out.Bytes(), []byte(nl+nl)) {
				out.WriteString(nl)
			}
		}
		out.WriteString("[mcp_servers.wuwei]" + nl + body)
	}
	// Reject conflicts such as an existing inline mcp_servers table.
	var config map[string]any
	if err := toml.Unmarshal(out.Bytes(), &config); err != nil {
		return nil, fmt.Errorf("invalid TOML: %w", err)
	}
	return out.Bytes(), nil
}
