package aiapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DiscoveryPath returns the path to the runtime AI discovery file inside dataDir.
func DiscoveryPath(dataDir string) string {
	return filepath.Join(strings.TrimSpace(dataDir), DiscoveryFileName)
}

// WriteDiscovery atomically writes info to <dataDir>/ai-api.json with 0600 permissions.
func WriteDiscovery(dataDir string, info DiscoveryInfo) error {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create discovery dir: %w", err)
	}
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal discovery info: %w", err)
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".ai-api-*.tmp")
	if err != nil {
		return fmt.Errorf("create discovery temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod discovery temp file: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write discovery temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close discovery temp file: %w", err)
	}

	target := DiscoveryPath(dir)
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("install discovery file: %w", err)
	}
	cleanup = false
	_ = os.Chmod(target, 0o600)
	return nil
}

// ReadDiscovery loads runtime endpoint metadata from <dataDir>/ai-api.json.
func ReadDiscovery(dataDir string) (DiscoveryInfo, error) {
	path := DiscoveryPath(dataDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		return DiscoveryInfo{}, err
	}
	var info DiscoveryInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return DiscoveryInfo{}, fmt.Errorf("parse %s: %w", path, err)
	}
	info.URL = strings.TrimRight(strings.TrimSpace(info.URL), "/")
	info.MCPURL = strings.TrimSpace(info.MCPURL)
	info.Token = strings.TrimSpace(info.Token)
	if info.URL == "" || info.Token == "" {
		return DiscoveryInfo{}, fmt.Errorf("incomplete discovery file %s", path)
	}
	if info.MCPURL == "" {
		info.MCPURL = info.URL + "/mcp"
	}
	return info, nil
}

// RemoveDiscovery deletes <dataDir>/ai-api.json if present.
func RemoveDiscovery(dataDir string) error {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil
	}
	err := os.Remove(DiscoveryPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
