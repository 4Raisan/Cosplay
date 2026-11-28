package proxy

import (
	"encoding/json"
	"net/http"
	"strings"

	"cosplay/internal/config"
)

type modelEntry struct {
	ID          string `json:"id"`
	Object      string `json:"object"`
	Created     int64  `json:"created"`
	OwnedBy     string `json:"owned_by"`
	DisplayName string `json:"display_name,omitempty"`
	Type        string `json:"type,omitempty"`
}

var advertisedSlots = []struct {
	ID    string
	Alias string
	Slot  string
	Label string
}{
	{"cosplay-default", "claude-cosplay-default", "default", "Default"},
	{"cosplay-coding", "claude-cosplay-coding", "primary_coding", "Coding"},
	{"cosplay-fast", "claude-cosplay-fast", "fast_tasks", "Fast"},
	{"cosplay-reasoning", "claude-cosplay-reasoning", "heavy_analysis", "Reasoning"},
	{"cosplay-research", "claude-cosplay-research", "research", "Research"},
}

func shortModelName(ref string) string {
	if ref == "" {
		return ""
	}
	_, model, ok := strings.Cut(ref, ":")
	if ok {
		ref = model
	}
	if idx := strings.LastIndex(ref, "/"); idx >= 0 {
		return ref[idx+1:]
	}
	return ref
}

func buildModelsCatalog(cfg *config.Manager) []modelEntry {
	routing := cfg.Routing.Get()
	var entries []modelEntry
	seen := make(map[string]bool)

	for _, slot := range advertisedSlots {
		ref := routing.EffectiveForSlot(slot.Slot)
		short := shortModelName(ref)
		display := slot.Label
		if short != "" {
			display = slot.Label + " (" + short + ")"
		}
		entries = append(entries, modelEntry{
			ID:          slot.ID,
			Object:      "model",
			Created:     0,
			OwnedBy:     "cosplay",
			DisplayName: display,
			Type:        "model",
		})
		seen[slot.ID] = true
		entries = append(entries, modelEntry{
			ID:          slot.Alias,
			Object:      "model",
			Created:     0,
			OwnedBy:     "cosplay",
			DisplayName: display,
			Type:        "model",
		})
		seen[slot.Alias] = true
	}

	for _, mid := range cfg.Providers.AllDiscoveredModels() {
		if seen[mid] {
			continue
		}
		seen[mid] = true
		entries = append(entries, modelEntry{
			ID:          mid,
			Object:      "model",
			Created:     0,
			OwnedBy:     "cosplay",
			DisplayName: shortModelName(mid),
			Type:        "model",
		})
	}
	return entries
}

func HandleListModels(w http.ResponseWriter, r *http.Request, cfg *config.Manager) {
	if err := RequireProxyAuth(r, cfg); err != nil {
		WriteProxyError(w, r, err, "")
		return
	}
	entries := buildModelsCatalog(cfg)
	var firstID, lastID *string
	if len(entries) > 0 {
		firstID = &entries[0].ID
		lastID = &entries[len(entries)-1].ID
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object":   "list",
		"data":     entries,
		"first_id": firstID,
		"last_id":  lastID,
		"has_more": false,
	})
}

func HandleGetModel(w http.ResponseWriter, r *http.Request, cfg *config.Manager, modelID string) {
	if err := RequireProxyAuth(r, cfg); err != nil {
		WriteProxyError(w, r, err, "")
		return
	}
	for _, entry := range buildModelsCatalog(cfg) {
		if entry.ID == modelID {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(entry)
			return
		}
	}
	if _, err := ResolveRoute(modelID, cfg); err == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(modelEntry{
			ID:          modelID,
			Object:      "model",
			Created:     0,
			OwnedBy:     "cosplay",
			DisplayName: shortModelName(modelID),
			Type:        "model",
		})
		return
	}
	WriteOpenAIError(w, http.StatusNotFound, "not_found_error", "Model not found: "+modelID)
}
