package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
)

func jsonUnmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v)
}

var ValidThinkingLevels = map[string]bool{
	"auto":     true,
	"off":      true,
	"light":    true,
	"balanced": true,
	"deep":     true,
	"xhigh":    true,
	"max":      true,
}

func NormalizeThinkingLevel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if ValidThinkingLevels[s] {
		return s
	}
	return "auto"
}

type ThinkingSettings struct {
	DefaultThinking       string `json:"default_thinking"`
	PrimaryCodingThinking string `json:"primary_coding_thinking"`
	FastTasksThinking     string `json:"fast_tasks_thinking"`
	HeavyAnalysisThinking string `json:"heavy_analysis_thinking"`
	ResearchThinking      string `json:"research_thinking"`
	Fallback1Thinking     string `json:"fallback_1_thinking"`
	Fallback2Thinking     string `json:"fallback_2_thinking"`
	Fallback3Thinking     string `json:"fallback_3_thinking"`
}

type ThinkingPatch struct {
	DefaultThinking       *string `json:"default_thinking"`
	PrimaryCodingThinking *string `json:"primary_coding_thinking"`
	FastTasksThinking     *string `json:"fast_tasks_thinking"`
	HeavyAnalysisThinking *string `json:"heavy_analysis_thinking"`
	ResearchThinking      *string `json:"research_thinking"`
	Fallback1Thinking     *string `json:"fallback_1_thinking"`
	Fallback2Thinking     *string `json:"fallback_2_thinking"`
	Fallback3Thinking     *string `json:"fallback_3_thinking"`
}

func defaultThinkingSettings() ThinkingSettings {
	return ThinkingSettings{
		DefaultThinking:       "auto",
		PrimaryCodingThinking: "auto",
		FastTasksThinking:     "auto",
		HeavyAnalysisThinking: "auto",
		ResearchThinking:      "auto",
		Fallback1Thinking:     "auto",
		Fallback2Thinking:     "auto",
		Fallback3Thinking:     "auto",
	}
}

func (t ThinkingSettings) LevelForSlot(slot string) string {
	switch slot {
	case "default":
		return NormalizeThinkingLevel(t.DefaultThinking)
	case "primary_coding":
		return NormalizeThinkingLevel(t.PrimaryCodingThinking)
	case "fast_tasks":
		return NormalizeThinkingLevel(t.FastTasksThinking)
	case "heavy_analysis":
		return NormalizeThinkingLevel(t.HeavyAnalysisThinking)
	case "research":
		return NormalizeThinkingLevel(t.ResearchThinking)
	case "fallback_1":
		return NormalizeThinkingLevel(t.Fallback1Thinking)
	case "fallback_2":
		return NormalizeThinkingLevel(t.Fallback2Thinking)
	case "fallback_3":
		return NormalizeThinkingLevel(t.Fallback3Thinking)
	default:
		return NormalizeThinkingLevel(t.DefaultThinking)
	}
}

type ThinkingStore struct {
	mu       sync.RWMutex
	dir      string
	settings ThinkingSettings
}

func NewThinkingStore(dir string) *ThinkingStore {
	ts := &ThinkingStore{
		dir:      dir,
		settings: defaultThinkingSettings(),
	}
	_ = ts.Load()
	return ts
}

func (ts *ThinkingStore) path() string {
	return filepath.Join(ts.dir, "thinking.json")
}

func (ts *ThinkingStore) Load() error {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	cur := defaultThinkingSettings()
	exists, _, err := ReadJSONFile(ts.path(), &cur)
	if err != nil {
		return err
	}
	cur.DefaultThinking = NormalizeThinkingLevel(cur.DefaultThinking)
	cur.PrimaryCodingThinking = NormalizeThinkingLevel(cur.PrimaryCodingThinking)
	cur.FastTasksThinking = NormalizeThinkingLevel(cur.FastTasksThinking)
	cur.HeavyAnalysisThinking = NormalizeThinkingLevel(cur.HeavyAnalysisThinking)
	cur.ResearchThinking = NormalizeThinkingLevel(cur.ResearchThinking)
	cur.Fallback1Thinking = NormalizeThinkingLevel(cur.Fallback1Thinking)
	cur.Fallback2Thinking = NormalizeThinkingLevel(cur.Fallback2Thinking)
	cur.Fallback3Thinking = NormalizeThinkingLevel(cur.Fallback3Thinking)
	ts.settings = cur
	if !exists {
		return WriteJSONAtomic(ts.path(), ts.settings)
	}
	return nil
}

func (ts *ThinkingStore) Get() ThinkingSettings {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.settings
}

func (ts *ThinkingStore) Update(patch ThinkingPatch) (ThinkingSettings, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	next := ts.settings
	if patch.DefaultThinking != nil {
		next.DefaultThinking = NormalizeThinkingLevel(*patch.DefaultThinking)
	}
	if patch.PrimaryCodingThinking != nil {
		next.PrimaryCodingThinking = NormalizeThinkingLevel(*patch.PrimaryCodingThinking)
	}
	if patch.FastTasksThinking != nil {
		next.FastTasksThinking = NormalizeThinkingLevel(*patch.FastTasksThinking)
	}
	if patch.HeavyAnalysisThinking != nil {
		next.HeavyAnalysisThinking = NormalizeThinkingLevel(*patch.HeavyAnalysisThinking)
	}
	if patch.ResearchThinking != nil {
		next.ResearchThinking = NormalizeThinkingLevel(*patch.ResearchThinking)
	}
	if patch.Fallback1Thinking != nil {
		next.Fallback1Thinking = NormalizeThinkingLevel(*patch.Fallback1Thinking)
	}
	if patch.Fallback2Thinking != nil {
		next.Fallback2Thinking = NormalizeThinkingLevel(*patch.Fallback2Thinking)
	}
	if patch.Fallback3Thinking != nil {
		next.Fallback3Thinking = NormalizeThinkingLevel(*patch.Fallback3Thinking)
	}
	if err := WriteJSONAtomic(ts.path(), next); err != nil {
		return ts.settings, err
	}
	ts.settings = next
	return ts.settings, nil
}
