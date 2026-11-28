package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// ConfigDir returns the active Cosplay configuration directory.
// It honors COSPLAY_HOME when set (for isolated tests/portable setups),
// otherwise defaults to ~/.cosplay.
func ConfigDir() string {
	if env := os.Getenv("COSPLAY_HOME"); env != "" {
		return filepath.Clean(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".cosplay")
	}
	return filepath.Join(home, ".cosplay")
}

// EnsureDir creates dir with restrictive permissions if it does not exist.
func EnsureDir(dir string) error {
	return os.MkdirAll(dir, 0o700)
}

// WriteJSONAtomic writes v as pretty JSON to a temporary file in the same directory,
// fsyncs it, sets 0600 permissions on Unix, and atomically renames it over path.
func WriteJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := EnsureDir(dir); err != nil {
		return fmt.Errorf("ensure config dir: %w", err)
	}

	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmpPath, 0o600)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}

// BackupCorrupt moves a damaged JSON config file aside so self-healing recovery
// can recreate a valid default without silently losing forensic data.
func BackupCorrupt(path string) string {
	ts := time.Now().UTC().Format("20060102T150405Z")
	backup := fmt.Sprintf("%s.corrupt.%s.bak", path, ts)
	if err := os.Rename(path, backup); err == nil {
		return backup
	}
	return ""
}

// ReadJSONFile reads path into dst. Returns (exists, recoveredFromCorrupt, err).
func ReadJSONFile(path string, dst any) (bool, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		BackupCorrupt(path)
		return false, true, nil
	}
	return true, false, nil
}
