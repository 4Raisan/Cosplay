package config

import (
	"path/filepath"
	"strings"
	"sync"
)

// RoutingSettings mirrors ~/.cosplay/routing.json.
type RoutingSettings struct {
	DefaultModel       *string `json:"default_model"`
	PrimaryCodingModel *string `json:"primary_coding_model"`
	FastTasksModel     *string `json:"fast_tasks_model"`
	HeavyAnalysisModel *string `json:"heavy_analysis_model"`
	ResearchModel      *string `json:"research_model"`
	Fallback1          *string `json:"fallback_1"`
	Fallback2          *string `json:"fallback_2"`
	Fallback3          *string `json:"fallback_3"`
}

// RoutingPatch uses double-pointers/presence wrappers? Actually in JSON,
// distinguishing omitted vs null vs string is easiest via map[string]*string or PatchField.
type PatchString struct {
	Set   bool
	Value *string
}

func (p *PatchString) UnmarshalJSON(data []byte) error {
	p.Set = true
	if string(data) == "null" {
		p.Value = nil
		return nil
	}
	var s string
	if err := jsonUnmarshal(data, &s); err != nil {
		return err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		p.Value = nil
	} else {
		p.Value = &s
	}
	return nil
}

type RoutingPatch struct {
	DefaultModel       PatchString `json:"default_model"`
	PrimaryCodingModel PatchString `json:"primary_coding_model"`
	FastTasksModel     PatchString `json:"fast_tasks_model"`
	HeavyAnalysisModel PatchString `json:"heavy_analysis_model"`
	ResearchModel      PatchString `json:"research_model"`
	Fallback1          PatchString `json:"fallback_1"`
	Fallback2          PatchString `json:"fallback_2"`
	Fallback3          PatchString `json:"fallback_3"`
}

func (r RoutingSettings) EffectiveDefault() string {
	if r.DefaultModel != nil && *r.DefaultModel != "" {
		return *r.DefaultModel
	}
	if r.PrimaryCodingModel != nil && *r.PrimaryCodingModel != "" {
		return *r.PrimaryCodingModel
	}
	return ""
}

func (r RoutingSettings) EffectiveForSlot(slot string) string {
	switch slot {
	case "default":
		return r.EffectiveDefault()
	case "primary_coding":
		if r.PrimaryCodingModel != nil && *r.PrimaryCodingModel != "" {
			return *r.PrimaryCodingModel
		}
		return r.EffectiveDefault()
	case "fast_tasks":
		if r.FastTasksModel != nil && *r.FastTasksModel != "" {
			return *r.FastTasksModel
		}
		return r.EffectiveDefault()
	case "heavy_analysis":
		if r.HeavyAnalysisModel != nil && *r.HeavyAnalysisModel != "" {
			return *r.HeavyAnalysisModel
		}
		return r.EffectiveDefault()
	case "research":
		if r.ResearchModel != nil && *r.ResearchModel != "" {
			return *r.ResearchModel
		}
		return r.EffectiveDefault()
	default:
		return r.EffectiveDefault()
	}
}

func (r RoutingSettings) Fallbacks() []struct {
	Slot string
	Ref  string
} {
	var out []struct {
		Slot string
		Ref  string
	}
	if r.Fallback1 != nil && *r.Fallback1 != "" {
		out = append(out, struct {
			Slot string
			Ref  string
		}{"fallback_1", *r.Fallback1})
	}
	if r.Fallback2 != nil && *r.Fallback2 != "" {
		out = append(out, struct {
			Slot string
			Ref  string
		}{"fallback_2", *r.Fallback2})
	}
	if r.Fallback3 != nil && *r.Fallback3 != "" {
		out = append(out, struct {
			Slot string
			Ref  string
		}{"fallback_3", *r.Fallback3})
	}
	return out
}

func (r RoutingSettings) AllConfiguredRefs() []string {
	candidates := []*string{
		r.DefaultModel,
		r.PrimaryCodingModel,
		r.FastTasksModel,
		r.HeavyAnalysisModel,
		r.ResearchModel,
		r.Fallback1,
		r.Fallback2,
		r.Fallback3,
	}
	seen := make(map[string]struct{})
	var out []string
	for _, c := range candidates {
		if c == nil || *c == "" {
			continue
		}
		if _, ok := seen[*c]; !ok {
			seen[*c] = struct{}{}
			out = append(out, *c)
		}
	}
	return out
}

type RoutingStore struct {
	mu       sync.RWMutex
	dir      string
	settings RoutingSettings
}

func NewRoutingStore(dir string) *RoutingStore {
	rs := &RoutingStore{dir: dir}
	_ = rs.Load()
	return rs
}

func (rs *RoutingStore) path() string {
	return filepath.Join(rs.dir, "routing.json")
}

func (rs *RoutingStore) Load() error {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	var s RoutingSettings
	exists, _, err := ReadJSONFile(rs.path(), &s)
	if err != nil {
		return err
	}
	rs.settings = s
	if !exists {
		return WriteJSONAtomic(rs.path(), rs.settings)
	}
	return nil
}

func (rs *RoutingStore) Get() RoutingSettings {
	rs.mu.RLock()
	defer rs.mu.RUnlock()
	return rs.settings
}

func (rs *RoutingStore) Update(patch RoutingPatch) (RoutingSettings, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	next := rs.settings
	if patch.DefaultModel.Set {
		next.DefaultModel = patch.DefaultModel.Value
	}
	if patch.PrimaryCodingModel.Set {
		next.PrimaryCodingModel = patch.PrimaryCodingModel.Value
	}
	if patch.FastTasksModel.Set {
		next.FastTasksModel = patch.FastTasksModel.Value
	}
	if patch.HeavyAnalysisModel.Set {
		next.HeavyAnalysisModel = patch.HeavyAnalysisModel.Value
	}
	if patch.ResearchModel.Set {
		next.ResearchModel = patch.ResearchModel.Value
	}
	if patch.Fallback1.Set {
		next.Fallback1 = patch.Fallback1.Value
	}
	if patch.Fallback2.Set {
		next.Fallback2 = patch.Fallback2.Value
	}
	if patch.Fallback3.Set {
		next.Fallback3 = patch.Fallback3.Value
	}
	if err := WriteJSONAtomic(rs.path(), next); err != nil {
		return rs.settings, err
	}
	rs.settings = next
	return rs.settings, nil
}
