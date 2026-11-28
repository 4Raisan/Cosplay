package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"cosplay/internal/config"
)

var anthropicFallbackCatalog = []struct {
	ID      string
	Display string
	Think   bool
}{
	{"claude-sonnet-4-20250514", "Claude Sonnet 4", true},
	{"claude-opus-4-20250514", "Claude Opus 4", true},
	{"claude-3-7-sonnet-20250219", "Claude 3.7 Sonnet", true},
	{"claude-3-5-sonnet-20241022", "Claude 3.5 Sonnet v2", false},
	{"claude-3-5-haiku-20241022", "Claude 3.5 Haiku", false},
	{"claude-3-opus-20240229", "Claude 3 Opus", false},
	{"claude-3-haiku-20240307", "Claude 3 Haiku", false},
}

func inferSupportsThinkingHint(modelID string) *bool {
	low := strings.ToLower(modelID)
	if strings.Contains(low, "thinking") ||
		strings.Contains(low, "reason") ||
		strings.Contains(low, "-r1") ||
		strings.Contains(low, "/r1") ||
		strings.HasPrefix(low, "o1") ||
		strings.HasPrefix(low, "o3") ||
		strings.HasPrefix(low, "o4") ||
		strings.Contains(low, "claude-3-7") ||
		strings.Contains(low, "claude-sonnet-4") ||
		strings.Contains(low, "claude-opus-4") {
		v := true
		return &v
	}
	return nil
}

// DiscoverModels queries the upstream provider's catalog and returns UNCHECKED ModelRecords.
func DiscoverModels(ctx context.Context, apiType config.ApiType, baseURL, apiKey string, customHeaders map[string]string, providerID string) ([]config.ModelRecord, error) {
	if apiType == config.ApiAnthropic {
		models, err := fetchModelsList(ctx, apiType, AnthropicModelsURL(baseURL), apiKey, customHeaders, providerID)
		if err == nil && len(models) > 0 {
			return models, nil
		}
		out := make([]config.ModelRecord, 0, len(anthropicFallbackCatalog))
		for _, item := range anthropicFallbackCatalog {
			var hint *bool
			if item.Think {
				v := true
				hint = &v
			}
			out = append(out, config.ModelRecord{
				ModelID:          item.ID,
				DisplayName:      item.Display,
				ProviderID:       providerID,
				Status:           config.ModelUnchecked,
				SupportsThinking: hint,
			})
		}
		return out, nil
	}

	candidates := []string{ModelsURL(apiType, baseURL)}
	if apiType == config.ApiLocal {
		base := NormalizeBaseURL(apiType, baseURL)
		if !hasVersionSuffix(base) {
			candidates = append([]string{base + "/v1/models"}, candidates...)
		}
	}

	seenURL := make(map[string]bool)
	for _, u := range candidates {
		if u == "" || seenURL[u] {
			continue
		}
		seenURL[u] = true
		if models, err := fetchModelsList(ctx, apiType, u, apiKey, customHeaders, providerID); err == nil && len(models) > 0 {
			return models, nil
		}
	}

	// Ollama fallback: GET /api/tags
	if apiType == config.ApiLocal || apiType == config.ApiOpenAICompat {
		base := NormalizeBaseURL(apiType, baseURL)
		base = strings.TrimSuffix(base, "/v1")
		base = strings.TrimRight(base, "/")
		if base != "" {
			if models, err := fetchOllamaTags(ctx, apiType, base+"/api/tags", apiKey, customHeaders, providerID); err == nil && len(models) > 0 {
				return models, nil
			}
		}
	}

	return nil, errors.New("no models discovered from provider")
}

func fetchModelsList(ctx context.Context, apiType config.ApiType, targetURL, apiKey string, customHeaders map[string]string, providerID string) ([]config.ModelRecord, error) {
	if targetURL == "" {
		return nil, errors.New("empty models URL")
	}
	client := NewTimedClient(12 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	ApplyAuthHeaders(req, apiType, apiKey, customHeaders)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}

	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}

	var items []any
	switch v := parsed.(type) {
	case map[string]any:
		if arr, ok := v["data"].([]any); ok {
			items = arr
		} else if arr, ok := v["models"].([]any); ok {
			items = arr
		}
	case []any:
		items = v
	}

	seen := make(map[string]struct{})
	var records []config.ModelRecord
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		if id == "" {
			id, _ = m["name"].(string)
		}
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}

		display, _ := m["display_name"].(string)
		if display == "" {
			display = id
		}
		records = append(records, config.ModelRecord{
			ModelID:          id,
			DisplayName:      display,
			ProviderID:       providerID,
			Status:           config.ModelUnchecked,
			SupportsThinking: inferSupportsThinkingHint(id),
		})
	}

	sort.Slice(records, func(i, j int) bool {
		return strings.ToLower(records[i].ModelID) < strings.ToLower(records[j].ModelID)
	})
	return records, nil
}

func fetchOllamaTags(ctx context.Context, apiType config.ApiType, targetURL, apiKey string, customHeaders map[string]string, providerID string) ([]config.ModelRecord, error) {
	client := NewTimedClient(10 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	ApplyAuthHeaders(req, apiType, apiKey, customHeaders)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var records []config.ModelRecord
	for _, item := range payload.Models {
		id := strings.TrimSpace(item.Name)
		if id == "" {
			id = strings.TrimSpace(item.Model)
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		records = append(records, config.ModelRecord{
			ModelID:          id,
			DisplayName:      id,
			ProviderID:       providerID,
			Status:           config.ModelUnchecked,
			SupportsThinking: inferSupportsThinkingHint(id),
		})
	}
	sort.Slice(records, func(i, j int) bool {
		return strings.ToLower(records[i].ModelID) < strings.ToLower(records[j].ModelID)
	})
	return records, nil
}
