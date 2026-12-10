package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"theforest/cli/internal/config"
)

type mcpVaultBinding struct {
	VaultRoot string `json:"vault_root"`
}

func mcpBindingPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("user configuration directory must be absolute: %q", dir)
	}
	return filepath.Join(dir, "leaf", "mcp-vault.json"), nil
}

func (b mcpVaultBinding) validate() error {
	if !filepath.IsAbs(b.VaultRoot) {
		return fmt.Errorf("vault_root must be an absolute path: %q", b.VaultRoot)
	}
	marker := config.ConfigPath(b.VaultRoot)
	info, err := os.Stat(marker)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q must be a regular file", marker)
	}
	return nil
}

func (b mcpVaultBinding) save() error {
	if err := b.validate(); err != nil {
		return fmt.Errorf("cannot bind vault: %w", err)
	}
	path, err := mcpBindingPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Readers see either the previous binding or the complete new one.
	tmp, err := os.CreateTemp(dir, ".mcp-vault-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	writeErr := json.NewEncoder(tmp).Encode(b)
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func readMCPVaultBinding() (string, error) {
	path, err := mcpBindingPath()
	if err != nil {
		return "", err
	}
	var binding mcpVaultBinding
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &binding)
	}
	if err == nil {
		err = binding.validate()
	}
	if err != nil {
		return "", fmt.Errorf("cannot use MCP vault binding %q: %w; run 'leaf mcp bind' in the intended vault", path, err)
	}
	return binding.VaultRoot, nil
}
