package providers

import (
	"net/http"
	"net/url"
	"strings"

	"cosplay/internal/config"
)

// NormalizeBaseURL ensures a scheme is present and handles known provider base URL quirks.
func NormalizeBaseURL(apiType config.ApiType, raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		if apiType == config.ApiAnthropic {
			return "https://api.anthropic.com"
		}
		if apiType == config.ApiGemini {
			return "https://generativelanguage.googleapis.com/v1beta/openai"
		}
		if apiType == config.ApiLocal {
			return "http://127.0.0.1:11434"
		}
		return ""
	}

	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		low := strings.ToLower(u)
		if strings.HasPrefix(low, "localhost") || strings.HasPrefix(low, "127.0.0.1") || strings.HasPrefix(low, "[::1]") {
			u = "http://" + u
		} else {
			u = "https://" + u
		}
	}

	u = strings.TrimRight(u, "/")

	if apiType == config.ApiGemini {
		if parsed, err := url.Parse(u); err == nil && strings.EqualFold(parsed.Hostname(), "generativelanguage.googleapis.com") {
			if !strings.Contains(parsed.Path, "/openai") {
				u = "https://generativelanguage.googleapis.com/v1beta/openai"
			}
		}
	}

	return u
}

// ChatCompletionsURL builds the OpenAI-compatible /chat/completions endpoint URL.
func ChatCompletionsURL(apiType config.ApiType, baseURL string) string {
	u := NormalizeBaseURL(apiType, baseURL)
	if u == "" {
		return ""
	}
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	if strings.HasSuffix(u, "/models") {
		u = strings.TrimSuffix(u, "/models")
	}
	u = strings.TrimRight(u, "/")
	if apiType == config.ApiLocal && !hasVersionSuffix(u) {
		return u + "/v1/chat/completions"
	}
	return u + "/chat/completions"
}

// ModelsURL builds the /models discovery endpoint URL.
func ModelsURL(apiType config.ApiType, baseURL string) string {
	u := NormalizeBaseURL(apiType, baseURL)
	if u == "" {
		return ""
	}
	if apiType == config.ApiAnthropic {
		return AnthropicModelsURL(u)
	}
	if strings.HasSuffix(u, "/models") {
		return u
	}
	if strings.HasSuffix(u, "/chat/completions") {
		u = strings.TrimSuffix(u, "/chat/completions")
	}
	u = strings.TrimRight(u, "/")
	return u + "/models"
}

// AnthropicMessagesURL builds /v1/messages without duplicating /v1.
func AnthropicMessagesURL(baseURL string) string {
	u := NormalizeBaseURL(config.ApiAnthropic, baseURL)
	if u == "" {
		return ""
	}
	if strings.HasSuffix(u, "/messages") {
		return u
	}
	if strings.HasSuffix(u, "/v1") {
		return u + "/messages"
	}
	return u + "/v1/messages"
}

// AnthropicModelsURL builds /v1/models without duplicating /v1.
func AnthropicModelsURL(baseURL string) string {
	u := NormalizeBaseURL(config.ApiAnthropic, baseURL)
	if u == "" {
		return ""
	}
	if strings.HasSuffix(u, "/models") {
		return u
	}
	if strings.HasSuffix(u, "/messages") {
		u = strings.TrimSuffix(u, "/messages")
	}
	u = strings.TrimRight(u, "/")
	if strings.HasSuffix(u, "/v1") {
		return u + "/models"
	}
	return u + "/v1/models"
}

func hasVersionSuffix(u string) bool {
	if parsed, err := url.Parse(u); err == nil {
		p := strings.TrimRight(parsed.Path, "/")
		if p == "" {
			return false
		}
		last := p[strings.LastIndex(p, "/")+1:]
		if strings.HasPrefix(last, "v") && len(last) >= 2 && last[1] >= '0' && last[1] <= '9' {
			return true
		}
		if last == "openai" {
			return true
		}
	}
	return false
}

// ApplyAuthHeaders sets protocol-appropriate auth headers plus custom headers.
func ApplyAuthHeaders(req *http.Request, apiType config.ApiType, apiKey string, customHeaders map[string]string) {
	req.Header.Set("Content-Type", "application/json")
	if apiType == config.ApiAnthropic {
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
		}
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	for k, v := range customHeaders {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		low := strings.ToLower(k)
		if low == "host" || low == "content-length" || low == "connection" || low == "transfer-encoding" {
			continue
		}
		req.Header.Set(k, v)
	}
}
