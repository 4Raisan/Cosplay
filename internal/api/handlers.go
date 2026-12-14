package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"cosplay/internal/config"
	"cosplay/internal/providers"
	"cosplay/internal/proxy"
)

type Handler struct {
	Cfg       *config.Manager
	Tracker   *providers.CheckTracker
	Limiter   *proxy.RateLimiter
	Activity  *proxy.ActivityBuffer
	Version   string
	StartTime time.Time
	BindHost  string
}

func NewHandler(
	cfg *config.Manager,
	tracker *providers.CheckTracker,
	limiter *proxy.RateLimiter,
	activity *proxy.ActivityBuffer,
	version string,
	bindHost string,
) *Handler {
	return &Handler{
		Cfg:       cfg,
		Tracker:   tracker,
		Limiter:   limiter,
		Activity:  activity,
		Version:   version,
		StartTime: time.Now(),
		BindHost:  bindHost,
	}
}

func (h *Handler) Health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"version":    h.Version,
		"uptime_sec": int64(time.Since(h.StartTime).Seconds()),
	})
}

// --- Providers -------------------------------------------------------------

func (h *Handler) ListProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Cfg.Providers.Summaries())
}

func (h *Handler) AddProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string            `json:"name"`
		ApiType       config.ApiType    `json:"api_type"`
		BaseURL       string            `json:"base_url"`
		APIKey        string            `json:"api_key"`
		CustomHeaders map[string]string `json:"custom_headers"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeJSONErr(w, http.StatusBadRequest, "Provider name is required.")
		return
	}
	if !config.ValidApiType(req.ApiType) {
		writeJSONErr(w, http.StatusBadRequest, "Invalid api_type.")
		return
	}
	normalizedBase := providers.NormalizeBaseURL(req.ApiType, req.BaseURL)

	ctx, cancel := context.WithTimeout(r.Context(), 16*time.Second)
	defer cancel()
	val := providers.ValidateConnection(ctx, req.ApiType, normalizedBase, req.APIKey, req.CustomHeaders)

	connStatus := config.ConnError
	if val.Success {
		connStatus = config.ConnConnected
	}

	rec, err := h.Cfg.Providers.Add(config.ProviderRecord{
		Name:             req.Name,
		ApiType:          req.ApiType,
		BaseURL:          normalizedBase,
		APIKey:           strings.TrimSpace(req.APIKey),
		CustomHeaders:    req.CustomHeaders,
		AuthKind:         "api_key",
		ConnectionStatus: connStatus,
		Enabled:          true,
	})
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if val.Success {
		go func(p config.ProviderRecord) {
			dCtx, dCancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer dCancel()
			if models, dErr := providers.DiscoverModels(dCtx, p.ApiType, p.BaseURL, p.APIKey, p.CustomHeaders, p.ID); dErr == nil {
				_ = h.Cfg.Providers.SetModels(p.ID, models)
			}
		}(rec)
	}

	summary, _ := h.Cfg.Providers.Summary(rec.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":   summary,
		"validation": val,
	})
}

func (h *Handler) ValidateProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ApiType       config.ApiType    `json:"api_type"`
		BaseURL       string            `json:"base_url"`
		APIKey        string            `json:"api_key"`
		CustomHeaders map[string]string `json:"custom_headers"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if !config.ValidApiType(req.ApiType) {
		writeJSONErr(w, http.StatusBadRequest, "Invalid api_type.")
		return
	}
	normalized := providers.NormalizeBaseURL(req.ApiType, req.BaseURL)
	ctx, cancel := context.WithTimeout(r.Context(), 16*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, providers.ValidateConnection(ctx, req.ApiType, normalized, strings.TrimSpace(req.APIKey), req.CustomHeaders))
}

func (h *Handler) UpdateProvider(w http.ResponseWriter, r *http.Request, providerID string) {
	var patch config.ProviderPatch
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if patch.Name != nil && strings.TrimSpace(*patch.Name) == "" {
		writeJSONErr(w, http.StatusBadRequest, "Provider name is required.")
		return
	}
	if patch.BaseURL != nil {
		existing, ok := h.Cfg.Providers.Get(providerID)
		if !ok {
			writeJSONErr(w, http.StatusNotFound, "Provider not found")
			return
		}
		at := existing.ApiType
		if patch.ApiType != nil && config.ValidApiType(*patch.ApiType) {
			at = *patch.ApiType
		}
		norm := providers.NormalizeBaseURL(at, *patch.BaseURL)
		patch.BaseURL = &norm
	}
	_, found, err := h.Cfg.Providers.Update(providerID, patch)
	if !found {
		writeJSONErr(w, http.StatusNotFound, "Provider not found")
		return
	}
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	summary, _ := h.Cfg.Providers.Summary(providerID)
	writeJSON(w, http.StatusOK, summary)
}

func (h *Handler) DeleteProvider(w http.ResponseWriter, _ *http.Request, providerID string) {
	ok, err := h.Cfg.Providers.Delete(providerID)
	if !ok {
		writeJSONErr(w, http.StatusNotFound, "Provider not found")
		return
	}
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.Cfg.ModelCaps.PruneProvider(providerID)
	h.Limiter.Prune(providerID)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *Handler) RefreshModels(w http.ResponseWriter, r *http.Request, providerID string) {
	p, ok := h.Cfg.Providers.Get(providerID)
	if !ok {
		writeJSONErr(w, http.StatusNotFound, "Provider not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := providers.DiscoverModels(ctx, p.ApiType, p.BaseURL, p.APIKey, p.CustomHeaders, p.ID)
	if err != nil {
		_ = h.Cfg.Providers.SetConnectionStatus(p.ID, config.ConnError)
		writeJSON(w, http.StatusOK, map[string]any{
			"success":     false,
			"message":     "Discovery failed: " + err.Error(),
			"model_count": 0,
		})
		return
	}
	_ = h.Cfg.Providers.SetModels(p.ID, models)
	_ = h.Cfg.Providers.SetConnectionStatus(p.ID, config.ConnConnected)
	merged := h.Cfg.Providers.GetModels(p.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"success":     true,
		"model_count": len(merged),
		"models":      merged,
	})
}

func (h *Handler) GetModels(w http.ResponseWriter, _ *http.Request, providerID string) {
	if _, ok := h.Cfg.Providers.Get(providerID); !ok {
		writeJSONErr(w, http.StatusNotFound, "Provider not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":   h.Cfg.Providers.GetModels(providerID),
		"checking": h.Tracker.IsChecking(providerID),
	})
}

func (h *Handler) CheckWorkingModels(w http.ResponseWriter, _ *http.Request, providerID string) {
	p, ok := h.Cfg.Providers.Get(providerID)
	if !ok {
		writeJSONErr(w, http.StatusNotFound, "Provider not found")
		return
	}
	started := h.Tracker.Start(h.Cfg, p, proxy.HeuristicRank)
	if !started {
		writeJSON(w, http.StatusOK, map[string]any{"message": "Check already in progress", "checking": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": "Check started", "checking": true})
}

func (h *Handler) CheckSingleModel(w http.ResponseWriter, r *http.Request, providerID string) {
	p, ok := h.Cfg.Providers.Get(providerID)
	if !ok {
		writeJSONErr(w, http.StatusNotFound, "Provider not found")
		return
	}
	var req struct {
		ModelID string `json:"model_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	req.ModelID = strings.TrimSpace(req.ModelID)
	if req.ModelID == "" {
		writeJSONErr(w, http.StatusBadRequest, "model_id is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 22*time.Second)
	defer cancel()
	res := providers.CheckModelWorking(ctx, p.ApiType, p.BaseURL, req.ModelID, p.APIKey, p.CustomHeaders)
	if res.Success {
		_ = h.Cfg.Providers.SetModelStatus(p.ID, req.ModelID, config.ModelWorking, nil, true)
		var hint *bool
		for _, m := range h.Cfg.Providers.GetModels(p.ID) {
			if m.ModelID == req.ModelID {
				hint = m.SupportsThinking
				break
			}
		}
		_ = h.Cfg.ModelCaps.RecordFromCheck(p.ID, req.ModelID, hint, proxy.HeuristicRank(req.ModelID))
	} else {
		msg := res.Details
		if msg == "" {
			msg = res.Message
		}
		_ = h.Cfg.Providers.SetModelStatus(p.ID, req.ModelID, config.ModelFailed, &msg, true)
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Routing ---------------------------------------------------------------

func (h *Handler) GetRouting(w http.ResponseWriter, _ *http.Request) {
	s := h.Cfg.Routing.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"default_model":        s.DefaultModel,
		"primary_coding_model": s.PrimaryCodingModel,
		"fast_tasks_model":     s.FastTasksModel,
		"heavy_analysis_model": s.HeavyAnalysisModel,
		"research_model":       s.ResearchModel,
		"fallback_1":           s.Fallback1,
		"fallback_2":           s.Fallback2,
		"fallback_3":           s.Fallback3,
	})
}

func (h *Handler) UpdateRouting(w http.ResponseWriter, r *http.Request) {
	var patch config.RoutingPatch
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	fields := []*config.PatchString{
		&patch.DefaultModel,
		&patch.PrimaryCodingModel,
		&patch.FastTasksModel,
		&patch.HeavyAnalysisModel,
		&patch.ResearchModel,
		&patch.Fallback1,
		&patch.Fallback2,
		&patch.Fallback3,
	}
	for _, f := range fields {
		if !f.Set || f.Value == nil {
			continue
		}
		norm, errMsg := h.normalizeRoutingRef(*f.Value)
		if errMsg != "" {
			writeJSONErr(w, http.StatusBadRequest, errMsg)
			return
		}
		f.Value = &norm
	}
	updated, err := h.Cfg.Routing.Update(patch)
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"routing": updated,
	})
}

func (h *Handler) normalizeRoutingRef(ref string) (string, string) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", ""
	}
	// Accept provider_id:model or provider_name:model (split on first colon only)
	if pid, model, ok := strings.Cut(ref, ":"); ok && model != "" {
		if _, found := h.Cfg.Providers.Get(pid); found {
			return pid + ":" + model, ""
		}
		for _, p := range h.Cfg.Providers.List() {
			if strings.EqualFold(p.Name, pid) {
				return p.ID + ":" + model, ""
			}
		}
	}
	// Accept provider_id/model only when prefix is an exact known provider_id
	if pid, model, ok := strings.Cut(ref, "/"); ok && model != "" {
		if _, found := h.Cfg.Providers.Get(pid); found {
			return pid + ":" + model, ""
		}
	}
	return "", "Invalid model reference (expected provider_id:model): " + ref
}

// --- Thinking --------------------------------------------------------------

func (h *Handler) GetThinking(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Cfg.Thinking.Get())
}

func (h *Handler) UpdateThinking(w http.ResponseWriter, r *http.Request) {
	var patch config.ThinkingPatch
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	ptrs := []*string{
		patch.DefaultThinking,
		patch.PrimaryCodingThinking,
		patch.FastTasksThinking,
		patch.HeavyAnalysisThinking,
		patch.ResearchThinking,
		patch.Fallback1Thinking,
		patch.Fallback2Thinking,
		patch.Fallback3Thinking,
	}
	for _, p := range ptrs {
		if p != nil {
			lv := strings.ToLower(strings.TrimSpace(*p))
			if !config.ValidThinkingLevels[lv] {
				writeJSONErr(w, http.StatusBadRequest, "Invalid thinking level: "+*p)
				return
			}
		}
	}
	updated, err := h.Cfg.Thinking.Update(patch)
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"thinking": updated,
	})
}

var levelOrder = []struct {
	Key  string
	Rank int
}{
	{"auto", 0},
	{"off", 0},
	{"light", 1},
	{"balanced", 2},
	{"deep", 3},
	{"xhigh", 4},
	{"max", 5},
}

func (h *Handler) GetThinkingCapabilities(w http.ResponseWriter, r *http.Request) {
	providerID := strings.TrimSpace(r.URL.Query().Get("provider_id"))
	modelID := strings.TrimSpace(r.URL.Query().Get("model_id"))

	if providerID != "" && modelID != "" {
		if saved, ok := h.Cfg.ModelCaps.Get(providerID, modelID); ok {
			writeJSON(w, http.StatusOK, buildCapView(saved.SupportsThinking, saved.MaxRank, &saved))
			return
		}
		hr := proxy.HeuristicRank(modelID)
		writeJSON(w, http.StatusOK, buildCapView(true, hr, nil))
		return
	}

	if modelID != "" {
		hr := proxy.HeuristicRank(modelID)
		writeJSON(w, http.StatusOK, buildCapView(true, hr, nil))
		return
	}

	// Default full capability view when called without params
	writeJSON(w, http.StatusOK, buildCapView(true, 5, nil))
}

func (h *Handler) UpdateThinkingCapabilities(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID       string `json:"provider_id"`
		ModelID          string `json:"model_id"`
		SupportsThinking bool   `json:"supports_thinking"`
		MaxRank          int    `json:"max_rank"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.ProviderID) == "" || strings.TrimSpace(req.ModelID) == "" {
		writeJSONErr(w, http.StatusBadRequest, "provider_id and model_id are required")
		return
	}
	rec, err := h.Cfg.ModelCaps.SetAdminCap(req.ProviderID, req.ModelID, req.SupportsThinking, req.MaxRank)
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"capabilities": buildCapView(rec.SupportsThinking, rec.MaxRank, &rec),
	})
}

func buildCapView(supports bool, maxRank int, saved *config.ModelCapRecord) map[string]any {
	levels := make([]map[string]any, 0, len(levelOrder))
	for _, lv := range levelOrder {
		sup := true
		if lv.Key != "auto" && lv.Key != "off" {
			sup = supports && lv.Rank <= maxRank
		}
		levels = append(levels, map[string]any{
			"level":     lv.Key,
			"rank":      lv.Rank,
			"supported": sup,
		})
	}
	return map[string]any{
		"supports_thinking": supports,
		"max_rank":          maxRank,
		"levels":            levels,
		"saved":             saved,
	}
}

// --- Runtime, Activity, Diagnostics, Reset ---------------------------------

func (h *Handler) GetRuntime(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Cfg.Runtime.View(h.BindHost))
}

func (h *Handler) RevealRuntimeToken(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"api_auth_token": h.Cfg.Runtime.Get().APIAuthToken,
	})
}

func (h *Handler) UpdateRuntime(w http.ResponseWriter, r *http.Request) {
	var patch config.RuntimePatch
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
		writeJSONErr(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if patch.ServerPort != nil && (*patch.ServerPort < 1024 || *patch.ServerPort > 65535) {
		writeJSONErr(w, http.StatusBadRequest, "server_port must be between 1024 and 65535")
		return
	}
	if patch.ConnectionTimeout != nil && (*patch.ConnectionTimeout < 1 || *patch.ConnectionTimeout > 300) {
		writeJSONErr(w, http.StatusBadRequest, "connection_timeout must be between 1 and 300")
		return
	}
	if patch.HTTPReadTimeout != nil && (*patch.HTTPReadTimeout < 5 || *patch.HTTPReadTimeout > 3600) {
		writeJSONErr(w, http.StatusBadRequest, "http_read_timeout must be between 5 and 3600")
		return
	}
	if patch.RateLimitRequests != nil && (*patch.RateLimitRequests < 0 || *patch.RateLimitRequests > 10000) {
		writeJSONErr(w, http.StatusBadRequest, "rate_limit_requests must be between 0 and 10000")
		return
	}
	if patch.RateLimitSeconds != nil && (*patch.RateLimitSeconds < 1 || *patch.RateLimitSeconds > 3600) {
		writeJSONErr(w, http.StatusBadRequest, "rate_limit_seconds must be between 1 and 3600")
		return
	}

	curPort := h.Cfg.Runtime.Get().ServerPort
	restartRequired := patch.ServerPort != nil && *patch.ServerPort != curPort

	if _, err := h.Cfg.Runtime.Update(patch); err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":          true,
		"restart_required": restartRequired,
		"runtime":          h.Cfg.Runtime.View(h.BindHost),
	})
}

func (h *Handler) RegenerateToken(w http.ResponseWriter, _ *http.Request) {
	tok, err := h.Cfg.Runtime.RegenerateToken()
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":               true,
		"api_auth_token":        tok,
		"api_auth_token_masked": config.MaskToken(tok),
	})
}

func (h *Handler) GetActivity(w http.ResponseWriter, _ *http.Request) {
	entries, total, errs := h.Activity.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"total_requests": total,
		"error_requests": errs,
		"entries":        entries,
	})
}

func (h *Handler) Diagnostics(w http.ResponseWriter, _ *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"version":    h.Version,
		"uptime_sec": int64(time.Since(h.StartTime).Seconds()),
		"config_dir": h.Cfg.Dir,
		"runtime":    h.Cfg.Runtime.View(h.BindHost),
		"providers":  h.Cfg.Providers.Summaries(),
		"routing":    h.Cfg.Routing.Get(),
		"thinking":   h.Cfg.Thinking.Get(),
		"system": map[string]any{
			"os":         runtime.GOOS,
			"arch":       runtime.GOARCH,
			"goroutines": runtime.NumGoroutine(),
			"alloc_mb":   float64(mem.Alloc) / (1024 * 1024),
			"sys_mb":     float64(mem.Sys) / (1024 * 1024),
		},
	})
}

func (h *Handler) ResetData(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || !req.Confirm {
		writeJSONErr(w, http.StatusBadRequest, "Reset requires JSON body {\"confirm\": true}.")
		return
	}
	if err := h.Cfg.ResetAll(); err != nil {
		writeJSONErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.Limiter.Reset()
	h.Activity.Reset()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Configuration reset to clean defaults.",
	})
}
