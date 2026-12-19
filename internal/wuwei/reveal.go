package wuwei

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func resolveVaultRevealTarget(root, relPath string) (string, bool, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", false, errors.New("尚未打开知识库")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false, err
	}
	cleanRel := strings.TrimSpace(relPath)
	cleanRel = strings.TrimLeft(strings.ReplaceAll(cleanRel, "\\", "/"), "/")
	target := absRoot
	if cleanRel != "" {
		target = filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", false, err
	}
	relCheck, err := filepath.Rel(absRoot, absTarget)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", false, errors.New("路径超出当前知识库目录")
	}
	info, err := os.Stat(absTarget)
	if err != nil {
		// Fall back to parent directory if the specific file hasn't been created yet.
		parent := filepath.Dir(absTarget)
		parentRel, relErr := filepath.Rel(absRoot, parent)
		if relErr == nil && parentRel != ".." && !strings.HasPrefix(parentRel, ".."+string(filepath.Separator)) {
			if pInfo, pErr := os.Stat(parent); pErr == nil && pInfo.IsDir() {
				return parent, true, nil
			}
		}
		return "", false, err
	}
	return absTarget, info.IsDir(), nil
}

// RevealPath opens the target file or folder inside the system file manager
// (Finder on macOS, Explorer on Windows, default file manager on Linux).
func RevealPath(root, relPath string) error {
	target, isDir, err := resolveVaultRevealTarget(root, relPath)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		if isDir {
			cmd = exec.Command("open", target)
		} else {
			cmd = exec.Command("open", "-R", target)
		}
	case "windows":
		if isDir {
			cmd = exec.Command("explorer.exe", target)
		} else {
			cmd = exec.Command("explorer.exe", "/select,"+target)
		}
	default:
		openDir := target
		if !isDir {
			openDir = filepath.Dir(target)
		}
		cmd = exec.Command("xdg-open", openDir)
	}
	return cmd.Start()
}
