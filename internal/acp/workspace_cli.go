package acp

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

//go:embed workspace_cli.py
var workspaceCLI string

// The files are identical across terminals. Only the environment selects a
// workspace, and the launcher never receives a credential in its arguments.
var windowsCLIDir = sync.OnceValues(func() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return installWindowsCLI(cache)
})

func installWindowsCLI(cache string) (string, error) {
	const shim = "@echo off\r\npython.exe -I \"%%~dp0leaf_cli.py\" %s \"\" %%*\r\n"
	digest := sha256.Sum256([]byte(workspaceCLI + shim))
	dir := filepath.Join(cache, "Leaf", "workspace-cli", fmt.Sprintf("%x", digest[:10]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "leaf_cli.py"), []byte(workspaceCLI), 0600); err != nil {
		return "", err
	}
	for _, name := range []string{"codex", "claude", "agy"} {
		if err := os.WriteFile(filepath.Join(dir, name+".cmd"), []byte(fmt.Sprintf(shim, name)), 0600); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func workspaceCommand(command string) string {
	base := strings.ToLower(filepath.Base(command))
	switch filepath.Ext(base) {
	case ".cmd", ".exe", ".ps1", ".bat":
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}
	switch base {
	case "codex", "claude", "agy":
		return base
	}
	return ""
}

func configureWorkspaceCLI(params map[string]any, env map[string]string, local bool) error {
	argv, _ := params["argv"].([]string)
	var target, name string
	if len(argv) > 0 {
		target = argv[0]
		name = workspaceCommand(target)
	}
	if local && runtime.GOOS == "windows" {
		dir, err := windowsCLIDir()
		if err != nil {
			return fmt.Errorf("准备工作组 MCP 启动器: %w", err)
		}
		env["PATH"] = dir + ";" + os.Getenv("PATH")
		if name != "" {
			params["argv"] = append([]string{"python.exe", "-I", filepath.Join(dir, "leaf_cli.py"), name, target}, argv[1:]...)
		}
		return nil
	}
	// Unix hosts (including SSH machines) install only inside a private,
	// short-lived directory on that host. Leave custom programs and templates
	// untouched instead of interpreting them as shell syntax.
	if name == "" && len(argv) > 0 {
		switch filepath.Base(target) {
		case "sh", "bash", "zsh", "fish":
		default:
			return nil
		}
	}
	env["LEAF_CLI_SOURCE"] = workspaceCLI
	args := []string{"sh", "-c", workspaceShell, "leaf-shell"}
	if name != "" {
		args = append(args, "agent", name)
	} else if line, ok := params["line"].(string); ok {
		delete(params, "line")
		args = append(args, "line", line)
	} else {
		args = append(args, "shell")
	}
	params["argv"] = append(args, argv...)
	return nil
}

// The user's normal startup files run before the final PATH prepend. This
// matters when .bashrc or .zshrc adds npm or ~/.local/bin at the front.
const workspaceShell = `
set -eu
leaf_mask=$(umask)
umask 077
leaf_bin=$(mktemp -d "${TMPDIR:-/tmp}/leaf-cli.XXXXXXXX")
trap 'rm -f "$leaf_bin"/codex "$leaf_bin"/claude "$leaf_bin"/agy "$leaf_bin"/leaf_cli.py "$leaf_bin"/bashrc "$leaf_bin"/.zshrc; rmdir "$leaf_bin" 2>/dev/null || :' EXIT
printf '%s' "$LEAF_CLI_SOURCE" > "$leaf_bin/leaf_cli.py"
unset LEAF_CLI_SOURCE
for tool in codex claude agy; do
 cat > "$leaf_bin/$tool" <<'LEAF_TOOL'
#!/bin/sh
exec python3 -I "${0%/*}/leaf_cli.py" "${0##*/}" "" "$@"
LEAF_TOOL
 chmod 700 "$leaf_bin/$tool"
done
export LEAF_CLI_BIN="$leaf_bin"
export PATH="$leaf_bin:$PATH"
umask "$leaf_mask"
mode=$1
shift
case "$mode" in
 agent) python3 -I "$leaf_bin/leaf_cli.py" "$@" ;;
 line) "${SHELL:-/bin/sh}" -c "$1" ;;
 shell)
  if [ "$#" -eq 0 ]; then set -- "${SHELL:-/bin/sh}"; fi
  if [ "$#" -eq 1 ]; then
   case "${1##*/}" in
    bash)
     cat > "$leaf_bin/bashrc" <<'LEAF_RC'
if [ -f ~/.bashrc ]; then . ~/.bashrc; fi
export PATH="$LEAF_CLI_BIN:$PATH"
LEAF_RC
     set -- "$1" --rcfile "$leaf_bin/bashrc" -i ;;
    zsh)
     export LEAF_ZDOTDIR="${ZDOTDIR:-$HOME}"
     cat > "$leaf_bin/.zshrc" <<'LEAF_RC'
export ZDOTDIR="$LEAF_ZDOTDIR"
if [ -f "$ZDOTDIR/.zshrc" ]; then . "$ZDOTDIR/.zshrc"; fi
export PATH="$LEAF_CLI_BIN:$PATH"
LEAF_RC
     export ZDOTDIR="$leaf_bin" ;;
   esac
  fi
  "$@" ;;
esac
`
