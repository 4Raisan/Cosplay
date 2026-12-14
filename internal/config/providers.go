package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type ApiType string

const (
	ApiOpenAICompat ApiType = "openai_compatible"
	ApiAnthropic    ApiType = "anthropic"
	ApiGemini       ApiType = "gemini"
	ApiLocal        ApiType = "local"
)

func ValidApiType(t ApiType) bool {
	switch t {
	case ApiOpenAICompat, ApiAnthropic, ApiGemini, ApiLocal:
		return true
	default:
		return false
	}
}

type ConnectionStatus string

const (
	ConnConnected    ConnectionStatus = "connected"
	ConnDisconnected ConnectionStatus = "disconnected"
	ConnError        ConnectionStatus = "error"
	ConnUnknown      ConnectionStatus = "unknown"
)

type ModelStatus string

const (
	ModelWorking   ModelStatus = "working"
	ModelFailed    ModelStatus = "failed"
	ModelUnchecked ModelStatus = "unchecked"
	ModelChecking  ModelStatus = "checking"
)

type ProviderRecord struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	ApiType          ApiType           `json:"api_type"`
	BaseURL          string            `json:"base_url"`
	APIKey           string            `json:"api_key"`
	CustomHeaders    map[string]string `json:"custom_headers"`
	AuthKind         string            `json:"auth_kind"`
	ConnectionStatus ConnectionStatus  `json:"connection_status"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`
	Enabled          bool              `json:"enabled"`
}

type ModelRecord struct {
	ModelID          string      `json:"model_id"`
	DisplayName      string      `json:"display_name"`
	ProviderID       string      `json:"provider_id"`
	Status           ModelStatus `json:"status"`
	LastChecked      *string     `json:"last_checked"`
	ErrorMessage     *string     `json:"error_message"`
	SupportsThinking *bool       `json:"supports_thinking"`
}

type ProviderSummary struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	ApiType             ApiType           `json:"api_type"`
	BaseURL             string            `json:"base_url"`
	AuthKind            string            `json:"auth_kind"`
	ConnectionStatus    ConnectionStatus  `json:"connection_status"`
	ModelCount          int               `json:"model_count"`
	WorkingModelCount   int               `json:"working_model_count"`
	UncheckedModelCount int               `json:"unchecked_model_count"`
	FailedModelCount    int               `json:"failed_model_count"`
	CreatedAt           string            `json:"created_at"`
	UpdatedAt           string            `json:"updated_at"`
	Enabled             bool              `json:"enabled"`
	HasAPIKey           bool              `json:"has_api_key"`
	CustomHeaders       map[string]string `json:"custom_headers,omitempty"`
}

type ProviderPatch struct {
	Name          *string           `json:"name"`
	ApiType       *ApiType          `json:"api_type"`
	BaseURL       *string           `json:"base_url"`
	APIKey        *string           `json:"api_key"`
	CustomHeaders map[string]string `json:"custom_headers"`
	Enabled       *bool             `json:"enabled"`
}

type providersFile struct {
	Providers []ProviderRecord         `json:"providers"`
	Models    map[string][]ModelRecord `json:"models"`
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// ProviderStore manages ~/.cosplay/providers.json.
type ProviderStore struct {
	mu        sync.RWMutex
	dir       string
	providers map[string]ProviderRecord
	models    map[string][]ModelRecord
}

func NewProviderStore(dir string) *ProviderStore {
	ps := &ProviderStore{
		dir:       dir,
		providers: make(map[string]ProviderRecord),
		models:    make(map[string][]ModelRecord),
	}
	_ = ps.Load()
	return ps
}

func (ps *ProviderStore) path() string {
	return filepath.Join(ps.dir, "providers.json")
}

func (ps *ProviderStore) Load() error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	var file providersFile
	exists, _, err := ReadJSONFile(ps.path(), &file)
	if err != nil {
		return err
	}
	ps.providers = make(map[string]ProviderRecord)
	ps.models = make(map[string][]ModelRecord)

	if !exists {
		return WriteJSONAtomic(ps.path(), providersFile{
			Providers: []ProviderRecord{},
			Models:    map[string][]ModelRecord{},
		})
	}

	for _, p := range file.Providers {
		if p.ID == "" {
			continue
		}
		if p.CustomHeaders == nil {
			p.CustomHeaders = map[string]string{}
		}
		if p.AuthKind == "" {
			p.AuthKind = "api_key"
		}
		if p.ConnectionStatus == "" {
			p.ConnectionStatus = ConnUnknown
		}
		ps.providers[p.ID] = p
	}

	for pid, list := range file.Models {
		cp := make([]ModelRecord, len(list))
		copy(cp, list)
		for i := range cp {
			if cp[i].Status == "" || cp[i].Status == ModelChecking {
				cp[i].Status = ModelUnchecked
			}
			if cp[i].ProviderID == "" {
				cp[i].ProviderID = pid
			}
		}
		ps.models[pid] = cp
	}
	return nil
}

func (ps *ProviderStore) saveLocked() error {
	list := make([]ProviderRecord, 0, len(ps.providers))
	for _, p := range ps.providers {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt < list[j].CreatedAt
	})
	return WriteJSONAtomic(ps.path(), providersFile{
		Providers: list,
		Models:    ps.models,
	})
}

func (ps *ProviderStore) Save() error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.saveLocked()
}

func (ps *ProviderStore) Add(rec ProviderRecord) (ProviderRecord, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	if rec.ID == "" {
		rec.ID = newUUID()
	}
	now := nowISO()
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	if rec.CustomHeaders == nil {
		rec.CustomHeaders = map[string]string{}
	}
	if rec.AuthKind == "" {
		rec.AuthKind = "api_key"
	}
	if rec.ConnectionStatus == "" {
		rec.ConnectionStatus = ConnUnknown
	}
	ps.providers[rec.ID] = rec
	if _, ok := ps.models[rec.ID]; !ok {
		ps.models[rec.ID] = []ModelRecord{}
	}
	if err := ps.saveLocked(); err != nil {
		return ProviderRecord{}, err
	}
	return rec, nil
}

func (ps *ProviderStore) Update(id string, patch ProviderPatch) (ProviderRecord, bool, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	rec, ok := ps.providers[id]
	if !ok {
		return ProviderRecord{}, false, nil
	}
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			return rec, true, fmt.Errorf("provider name is required")
		}
		rec.Name = name
	}
	if patch.ApiType != nil && ValidApiType(*patch.ApiType) {
		rec.ApiType = *patch.ApiType
	}
	if patch.BaseURL != nil {
		rec.BaseURL = strings.TrimSpace(*patch.BaseURL)
	}
	if patch.APIKey != nil {
		rec.APIKey = strings.TrimSpace(*patch.APIKey)
	}
	if patch.CustomHeaders != nil {
		rec.CustomHeaders = patch.CustomHeaders
	}
	if patch.Enabled != nil {
		rec.Enabled = *patch.Enabled
	}
	rec.UpdatedAt = nowISO()
	ps.providers[id] = rec
	if err := ps.saveLocked(); err != nil {
		return ProviderRecord{}, true, err
	}
	return rec, true, nil
}

func (ps *ProviderStore) SetConnectionStatus(id string, status ConnectionStatus) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	rec, ok := ps.providers[id]
	if !ok {
		return nil
	}
	rec.ConnectionStatus = status
	rec.UpdatedAt = nowISO()
	ps.providers[id] = rec
	return ps.saveLocked()
}

func (ps *ProviderStore) Delete(id string) (bool, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if _, ok := ps.providers[id]; !ok {
		return false, nil
	}
	delete(ps.providers, id)
	delete(ps.models, id)
	return true, ps.saveLocked()
}

func (ps *ProviderStore) Get(id string) (ProviderRecord, bool) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	rec, ok := ps.providers[id]
	return rec, ok
}

func (ps *ProviderStore) List() []ProviderRecord {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	list := make([]ProviderRecord, 0, len(ps.providers))
	for _, p := range ps.providers {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt < list[j].CreatedAt
	})
	return list
}

func (ps *ProviderStore) Summaries() []ProviderSummary {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	list := make([]ProviderRecord, 0, len(ps.providers))
	for _, p := range ps.providers {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt < list[j].CreatedAt
	})

	out := make([]ProviderSummary, 0, len(list))
	for _, rec := range list {
		models := ps.models[rec.ID]
		var working, unchecked, failed int
		for _, m := range models {
			switch m.Status {
			case ModelWorking:
				working++
			case ModelFailed:
				failed++
			default:
				unchecked++
			}
		}
		var headers map[string]string
		if len(rec.CustomHeaders) > 0 {
			headers = make(map[string]string, len(rec.CustomHeaders))
			for k, v := range rec.CustomHeaders {
				headers[k] = v
			}
		}
		out = append(out, ProviderSummary{
			ID:                  rec.ID,
			Name:                rec.Name,
			ApiType:             rec.ApiType,
			BaseURL:             rec.BaseURL,
			AuthKind:            rec.AuthKind,
			ConnectionStatus:    rec.ConnectionStatus,
			ModelCount:          len(models),
			WorkingModelCount:   working,
			UncheckedModelCount: unchecked,
			FailedModelCount:    failed,
			CreatedAt:           rec.CreatedAt,
			UpdatedAt:           rec.UpdatedAt,
			Enabled:             rec.Enabled,
			HasAPIKey:           strings.TrimSpace(rec.APIKey) != "",
			CustomHeaders:       headers,
		})
	}
	return out
}

func (ps *ProviderStore) Summary(id string) (ProviderSummary, bool) {
	for _, s := range ps.Summaries() {
		if s.ID == id {
			return s, true
		}
	}
	return ProviderSummary{}, false
}

// SetModels merges newly discovered models while preserving previous working-check verdicts.
func (ps *ProviderStore) SetModels(providerID string, models []ModelRecord) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	prev := make(map[string]ModelRecord)
	for _, m := range ps.models[providerID] {
		prev[m.ModelID] = m
	}

	merged := make([]ModelRecord, 0, len(models))
	for _, m := range models {
		m.ProviderID = providerID
		if old, ok := prev[m.ModelID]; ok && old.Status != ModelUnchecked {
			m.Status = old.Status
			m.LastChecked = old.LastChecked
			m.ErrorMessage = old.ErrorMessage
		}
		if m.Status == "" {
			m.Status = ModelUnchecked
		}
		merged = append(merged, m)
	}
	ps.models[providerID] = merged
	if rec, ok := ps.providers[providerID]; ok {
		rec.UpdatedAt = nowISO()
		ps.providers[providerID] = rec
	}
	return ps.saveLocked()
}

func (ps *ProviderStore) GetModels(providerID string) []ModelRecord {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	list := ps.models[providerID]
	out := make([]ModelRecord, len(list))
	copy(out, list)
	return out
}

func (ps *ProviderStore) SetModelStatus(providerID, modelID string, status ModelStatus, errMsg *string, persist bool) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	if _, ok := ps.providers[providerID]; !ok {
		return nil
	}
	list := ps.models[providerID]
	now := nowISO()
	for i := range list {
		if list[i].ModelID == modelID {
			list[i].Status = status
			list[i].LastChecked = &now
			list[i].ErrorMessage = errMsg
			break
		}
	}
	ps.models[providerID] = list
	if persist {
		return ps.saveLocked()
	}
	return nil
}

// FindProviderForBareModel searches enabled providers' discovered models for an exact model_id match.
func (ps *ProviderStore) FindProviderForBareModel(modelID string) (ProviderRecord, bool) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	list := make([]ProviderRecord, 0, len(ps.providers))
	for _, p := range ps.providers {
		if p.Enabled {
			list = append(list, p)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt < list[j].CreatedAt
	})

	for _, p := range list {
		for _, m := range ps.models[p.ID] {
			if m.ModelID == modelID {
				return p, true
			}
		}
	}
	return ProviderRecord{}, false
}

// AllDiscoveredModels returns all unique model IDs across enabled providers.
func (ps *ProviderStore) AllDiscoveredModels() []string {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	seen := make(map[string]struct{})
	var ids []string
	for pid, p := range ps.providers {
		if !p.Enabled {
			continue
		}
		for _, m := range ps.models[pid] {
			if _, ok := seen[m.ModelID]; !ok {
				seen[m.ModelID] = struct{}{}
				ids = append(ids, m.ModelID)
			}
		}
	}
	sort.Strings(ids)
	return ids
}
