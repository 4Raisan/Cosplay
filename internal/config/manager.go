package config

import (
	"os"
	"path/filepath"
)

// Manager owns all Cosplay configuration stores under ConfigDir().
type Manager struct {
	Dir       string
	Runtime   *RuntimeStore
	Providers *ProviderStore
	Routing   *RoutingStore
	Thinking  *ThinkingStore
	ModelCaps *ModelCapsStore
}

// NewManager initializes all config stores under ConfigDir().
func NewManager() (*Manager, error) {
	dir := ConfigDir()
	if err := EnsureDir(dir); err != nil {
		return nil, err
	}
	return &Manager{
		Dir:       dir,
		Runtime:   NewRuntimeStore(dir),
		Providers: NewProviderStore(dir),
		Routing:   NewRoutingStore(dir),
		Thinking:  NewThinkingStore(dir),
		ModelCaps: NewModelCapsStore(dir),
	}, nil
}

// ResetAll removes only Cosplay's own JSON config files and re-initializes fresh defaults.
// Unrelated files in ~/.cosplay (such as logs) are left untouched.
func (m *Manager) ResetAll() error {
	files := []string{
		"runtime.json",
		"providers.json",
		"routing.json",
		"thinking.json",
		"model_caps.json",
	}
	for _, name := range files {
		_ = os.Remove(filepath.Join(m.Dir, name))
	}
	if err := m.Runtime.Load(); err != nil {
		return err
	}
	if err := m.Providers.Load(); err != nil {
		return err
	}
	if err := m.Routing.Load(); err != nil {
		return err
	}
	if err := m.Thinking.Load(); err != nil {
		return err
	}
	if err := m.ModelCaps.Load(); err != nil {
		return err
	}
	return nil
}
