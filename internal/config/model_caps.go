package config

import (
	"path/filepath"
	"strings"
	"sync"
)

type ModelCapRecord struct {
	SupportsThinking bool   `json:"supports_thinking"`
	MaxRank          int    `json:"max_rank"`
	Verified         bool   `json:"verified"`
	Source           string `json:"source"`
	UpdatedAt        string `json:"updated_at"`
}

type modelCapsFile struct {
	Models map[string]ModelCapRecord `json:"models"`
}

// ModelCapsStore manages ~/.cosplay/model_caps.json.
type ModelCapsStore struct {
	mu      sync.RWMutex
	dir     string
	records map[string]ModelCapRecord
}

func NewModelCapsStore(dir string) *ModelCapsStore {
	ms := &ModelCapsStore{
		dir:     dir,
		records: make(map[string]ModelCapRecord),
	}
	_ = ms.Load()
	return ms
}

func (ms *ModelCapsStore) path() string {
	return filepath.Join(ms.dir, "model_caps.json")
}

func capKey(providerID, modelID string) string {
	return providerID + ":" + modelID
}

func (ms *ModelCapsStore) Load() error {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	var f modelCapsFile
	exists, _, err := ReadJSONFile(ms.path(), &f)
	if err != nil {
		return err
	}
	ms.records = make(map[string]ModelCapRecord)
	if !exists {
		return WriteJSONAtomic(ms.path(), modelCapsFile{Models: map[string]ModelCapRecord{}})
	}
	for k, v := range f.Models {
		ms.records[k] = v
	}
	return nil
}

func (ms *ModelCapsStore) Get(providerID, modelID string) (ModelCapRecord, bool) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	rec, ok := ms.records[capKey(providerID, modelID)]
	return rec, ok
}

// MarkModelUsed records that a model served a live request, without writing to disk
// if a capability record already exists (eliminating per-chunk SSE disk writes).
func (ms *ModelCapsStore) MarkModelUsed(providerID, modelID string, maxRank int) {
	if providerID == "" || modelID == "" {
		return
	}
	key := capKey(providerID, modelID)

	ms.mu.RLock()
	_, exists := ms.records[key]
	ms.mu.RUnlock()
	if exists {
		return
	}

	ms.mu.Lock()
	defer ms.mu.Unlock()
	if _, exists := ms.records[key]; exists {
		return
	}
	ms.records[key] = ModelCapRecord{
		SupportsThinking: true,
		MaxRank:          maxRank,
		Verified:         true,
		Source:           "used",
		UpdatedAt:        nowISO(),
	}
	_ = WriteJSONAtomic(ms.path(), modelCapsFile{Models: ms.records})
}

// RecordFromCheck persists capability learned from a working-model check, preserving admin overrides.
func (ms *ModelCapsStore) RecordFromCheck(providerID, modelID string, supportsHint *bool, heuristicRank int) error {
	if providerID == "" || modelID == "" {
		return nil
	}
	key := capKey(providerID, modelID)

	ms.mu.Lock()
	defer ms.mu.Unlock()
	if existing, ok := ms.records[key]; ok && existing.Source == "admin" {
		return nil
	}
	if supportsHint != nil && !*supportsHint {
		ms.records[key] = ModelCapRecord{
			SupportsThinking: false,
			MaxRank:          0,
			Verified:         true,
			Source:           "verified",
			UpdatedAt:        nowISO(),
		}
	} else {
		ms.records[key] = ModelCapRecord{
			SupportsThinking: true,
			MaxRank:          heuristicRank,
			Verified:         true,
			Source:           "verified",
			UpdatedAt:        nowISO(),
		}
	}
	return WriteJSONAtomic(ms.path(), modelCapsFile{Models: ms.records})
}

// SetAdminCap saves an explicit user/admin override for a model's thinking capability.
func (ms *ModelCapsStore) SetAdminCap(providerID, modelID string, supports bool, maxRank int) (ModelCapRecord, error) {
	if maxRank < 0 {
		maxRank = 0
	}
	if maxRank > 5 {
		maxRank = 5
	}
	if !supports {
		maxRank = 0
	}
	rec := ModelCapRecord{
		SupportsThinking: supports,
		MaxRank:          maxRank,
		Verified:         true,
		Source:           "admin",
		UpdatedAt:        nowISO(),
	}
	key := capKey(providerID, modelID)

	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.records[key] = rec
	if err := WriteJSONAtomic(ms.path(), modelCapsFile{Models: ms.records}); err != nil {
		return ModelCapRecord{}, err
	}
	return rec, nil
}

// PruneProvider removes capability records belonging to a deleted provider.
func (ms *ModelCapsStore) PruneProvider(providerID string) {
	prefix := providerID + ":"
	ms.mu.Lock()
	defer ms.mu.Unlock()

	changed := false
	for k := range ms.records {
		if strings.HasPrefix(k, prefix) {
			delete(ms.records, k)
			changed = true
		}
	}
	if changed {
		_ = WriteJSONAtomic(ms.path(), modelCapsFile{Models: ms.records})
	}
}
