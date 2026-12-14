package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"cosplay/internal/config"
)

type ValidationResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Details string `json:"details"`
}

// ValidateConnection tests reachability and credentials for any supported api_type.
func ValidateConnection(ctx context.Context, apiType config.ApiType, baseURL, apiKey string, customHeaders map[string]string) ValidationResult {
	switch apiType {
	case config.ApiAnthropic:
		return validateAnthropic(ctx, baseURL, apiKey, customHeaders)
	case config.ApiLocal:
		return validateLocal(ctx, baseURL, apiKey, customHeaders)
	default:
		return validateOpenAICompat(ctx, apiType, baseURL, apiKey, customHeaders)
	}
}

func validateOpenAICompat(ctx context.Context, apiType config.ApiType, baseURL, apiKey string, customHeaders map[string]string) ValidationResult {
	targetURL := ModelsURL(apiType, baseURL)
	if targetURL == "" {
		return ValidationResult{Success: false, Message: "Base URL required", Details: "Provide a valid provider base URL."}
	}

	client := NewTimedClient(15 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return ValidationResult{Success: false, Message: "Invalid URL", Details: err.Error()}
	}
	ApplyAuthHeaders(req, apiType, apiKey, customHeaders)

	resp, err := client.Do(req)
	if err != nil {
		return ValidationResult{Success: false, Message: "Connection failed", Details: err.Error()}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ValidationResult{Success: false, Message: "Authentication failed", Details: "Provider returned HTTP 401 Unauthorized."}
	case http.StatusForbidden:
		return ValidationResult{Success: false, Message: "Access denied", Details: "Provider returned HTTP 403 Forbidden."}
	}
	if resp.StatusCode >= 400 {
		return ValidationResult{Success: false, Message: fmt.Sprintf("Provider returned HTTP %d", resp.StatusCode), Details: readSafeErrSnippet(resp.Body)}
	}

	var parsed struct {
		Data []any `json:"data"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&parsed)
	return ValidationResult{
		Success: true,
		Message: fmt.Sprintf("Connected — %d models available", len(parsed.Data)),
	}
}

func validateAnthropic(ctx context.Context, baseURL, apiKey string, customHeaders map[string]string) ValidationResult {
	// Try /v1/models first (zero token cost), fall back to minimal /v1/messages probe.
	client := NewTimedClient(15 * time.Second)
	modelsURL := AnthropicModelsURL(baseURL)
	if modelsURL != "" {
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil); err == nil {
			ApplyAuthHeaders(req, config.ApiAnthropic, apiKey, customHeaders)
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return ValidationResult{Success: true, Message: "Connected to Anthropic API"}
				}
				if resp.StatusCode == http.StatusUnauthorized {
					return ValidationResult{Success: false, Message: "Authentication failed", Details: "Anthropic returned HTTP 401."}
				}
				if resp.StatusCode == http.StatusForbidden {
					return ValidationResult{Success: false, Message: "Access denied", Details: "Anthropic returned HTTP 403."}
				}
			}
		}
	}

	msgURL := AnthropicMessagesURL(baseURL)
	body, _ := json.Marshal(map[string]any{
		"model":      "claude-3-haiku-20240307",
		"max_tokens": 1,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, msgURL, bytes.NewReader(body))
	if err != nil {
		return ValidationResult{Success: false, Message: "Invalid URL", Details: err.Error()}
	}
	ApplyAuthHeaders(req, config.ApiAnthropic, apiKey, customHeaders)

	resp, err := client.Do(req)
	if err != nil {
		return ValidationResult{Success: false, Message: "Connection failed", Details: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return ValidationResult{Success: false, Message: "Authentication failed", Details: "Anthropic returned HTTP 401."}
	}
	if resp.StatusCode == http.StatusForbidden {
		return ValidationResult{Success: false, Message: "Access denied", Details: "Anthropic returned HTTP 403."}
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusBadRequest {
		return ValidationResult{Success: true, Message: "Connected to Anthropic API"}
	}
	return ValidationResult{Success: false, Message: fmt.Sprintf("Anthropic returned HTTP %d", resp.StatusCode), Details: readSafeErrSnippet(resp.Body)}
}

func validateLocal(ctx context.Context, baseURL, apiKey string, customHeaders map[string]string) ValidationResult {
	base := NormalizeBaseURL(config.ApiLocal, baseURL)
	if base == "" {
		return ValidationResult{Success: false, Message: "Base URL required", Details: "Provide a local server URL (e.g. http://127.0.0.1:11434)."}
	}
	client := NewTimedClient(10 * time.Second)
	probes := []string{base + "/v1/models", base + "/models", strings.TrimSuffix(base, "/v1") + "/api/tags"}
	for _, p := range probes {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, p, nil)
		if err != nil {
			continue
		}
		ApplyAuthHeaders(req, config.ApiLocal, apiKey, customHeaders)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			if strings.HasSuffix(p, "/api/tags") {
				return ValidationResult{Success: true, Message: "Connected to Ollama"}
			}
			return ValidationResult{Success: true, Message: "Connected to local provider"}
		}
	}
	return ValidationResult{
		Success: false,
		Message: "Local provider not reachable",
		Details: fmt.Sprintf("Tried /v1/models, /models, and /api/tags at %s", base),
	}
}

// CheckModelWorking sends a minimal 5-token completion request for the exact modelID
// (never splitting or stripping colons such as Ollama ':latest' or OpenRouter ':free').
func CheckModelWorking(ctx context.Context, apiType config.ApiType, baseURL, modelID, apiKey string, customHeaders map[string]string) ValidationResult {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return ValidationResult{Success: false, Message: "Empty model ID"}
	}

	var targetURL string
	if apiType == config.ApiAnthropic {
		targetURL = AnthropicMessagesURL(baseURL)
	} else {
		targetURL = ChatCompletionsURL(apiType, baseURL)
	}
	if targetURL == "" {
		return ValidationResult{Success: false, Message: "Invalid base URL"}
	}

	payload := map[string]any{
		"model":      modelID,
		"max_tokens": 5,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	}
	raw, _ := json.Marshal(payload)

	client := NewTimedClient(20 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		return ValidationResult{Success: false, Message: "Request error", Details: err.Error()}
	}
	ApplyAuthHeaders(req, apiType, apiKey, customHeaders)

	resp, err := client.Do(req)
	if err != nil {
		return ValidationResult{Success: false, Message: "Connection failed", Details: err.Error()}
	}

	// Some models reject max_tokens and require max_completion_tokens. Retry once
	// so a working check does not mark those models as failed.
	if resp.StatusCode == http.StatusBadRequest {
		snippet := readSafeErrSnippet(resp.Body)
		resp.Body.Close()
		low := strings.ToLower(snippet)
		if strings.Contains(low, "max_tokens") && strings.Contains(low, "max_completion_tokens") {
			payload["max_completion_tokens"] = payload["max_tokens"]
			delete(payload, "max_tokens")
			raw, _ = json.Marshal(payload)
			retry, rerr := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
			if rerr != nil {
				return ValidationResult{Success: false, Message: "Request error", Details: rerr.Error()}
			}
			ApplyAuthHeaders(retry, apiType, apiKey, customHeaders)
			resp, err = client.Do(retry)
			if err != nil {
				return ValidationResult{Success: false, Message: "Connection failed", Details: err.Error()}
			}
		} else {
			return ValidationResult{Success: false, Message: "HTTP 400", Details: snippet}
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return ValidationResult{Success: true, Message: "Working"}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ValidationResult{
			Success: false,
			Message: "Auth error",
			Details: fmt.Sprintf("HTTP %d for model %s", resp.StatusCode, modelID),
		}
	}
	return ValidationResult{
		Success: false,
		Message: fmt.Sprintf("HTTP %d", resp.StatusCode),
		Details: readSafeErrSnippet(resp.Body),
	}
}

func readSafeErrSnippet(r io.Reader) string {
	b, err := io.ReadAll(io.LimitReader(r, 2048))
	if err != nil || len(b) == 0 {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(b, &obj) == nil {
		if e, ok := obj["error"].(map[string]any); ok {
			if msg, ok := e["message"].(string); ok && msg != "" {
				return truncateStr(msg, 300)
			}
		}
		if e, ok := obj["error"].(string); ok && e != "" {
			return truncateStr(e, 300)
		}
		if msg, ok := obj["message"].(string); ok && msg != "" {
			return truncateStr(msg, 300)
		}
	}
	return truncateStr(strings.TrimSpace(string(b)), 300)
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// CheckTracker manages bounded concurrent background working-model checks per provider.
type CheckTracker struct {
	mu      sync.Mutex
	running map[string]bool
}

func NewCheckTracker() *CheckTracker {
	return &CheckTracker{running: make(map[string]bool)}
}

func (ct *CheckTracker) IsChecking(providerID string) bool {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	return ct.running[providerID]
}

// Start launches a bounded worker pool to check all models for providerID.
// Returns false if a check is already running for that provider.
func (ct *CheckTracker) Start(cfg *config.Manager, provider config.ProviderRecord, heuristicRankFn func(string) int) bool {
	ct.mu.Lock()
	if ct.running[provider.ID] {
		ct.mu.Unlock()
		return false
	}
	ct.running[provider.ID] = true
	ct.mu.Unlock()

	go func() {
		defer func() {
			ct.mu.Lock()
			delete(ct.running, provider.ID)
			ct.mu.Unlock()
		}()

		models := cfg.Providers.GetModels(provider.ID)
		if len(models) == 0 {
			return
		}

		jobs := make(chan config.ModelRecord, len(models))
		for _, m := range models {
			jobs <- m
		}
		close(jobs)

		workers := 8
		if len(models) < workers {
			workers = len(models)
		}

		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for m := range jobs {
					if _, ok := cfg.Providers.Get(provider.ID); !ok {
						continue
					}
					_ = cfg.Providers.SetModelStatus(provider.ID, m.ModelID, config.ModelChecking, nil, false)
					ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
					res := CheckModelWorking(ctx, provider.ApiType, provider.BaseURL, m.ModelID, provider.APIKey, provider.CustomHeaders)
					cancel()
					if _, ok := cfg.Providers.Get(provider.ID); !ok {
						continue
					}

					if res.Success {
						_ = cfg.Providers.SetModelStatus(provider.ID, m.ModelID, config.ModelWorking, nil, false)
						_ = cfg.ModelCaps.RecordFromCheck(provider.ID, m.ModelID, m.SupportsThinking, heuristicRankFn(m.ModelID))
					} else {
						msg := res.Details
						if msg == "" {
							msg = res.Message
						}
						_ = cfg.Providers.SetModelStatus(provider.ID, m.ModelID, config.ModelFailed, &msg, false)
					}
				}
			}()
		}
		wg.Wait()
		_ = cfg.Providers.Save()
	}()
	return true
}
