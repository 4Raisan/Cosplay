package proxy_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cosplay/internal/config"
)

func TestFallbackWhenPrimaryProviderIsGone(t *testing.T) {
	mockOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-fb",
			"object":  "chat.completion",
			"model":   "ok-model",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "from-fallback"}, "finish_reason": "stop"}},
		})
	}))
	defer mockOK.Close()

	cfg, ts, token := setupTestEnv(t)
	gone, _ := cfg.Providers.Add(config.ProviderRecord{
		Name:    "Gone",
		ApiType: config.ApiOpenAICompat,
		BaseURL: "http://127.0.0.1:9/v1",
		Enabled: true,
	})
	okProv, _ := cfg.Providers.Add(config.ProviderRecord{
		Name:    "OK",
		ApiType: config.ApiOpenAICompat,
		BaseURL: mockOK.URL + "/v1",
		Enabled: true,
	})
	defRef := gone.ID + ":missing-model"
	fbRef := okProv.ID + ":ok-model"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &defRef},
		Fallback1:    config.PatchString{Set: true, Value: &fbRef},
	})
	if _, err := cfg.Providers.Delete(gone.ID); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{
		"model":    "cosplay-default",
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected fallback after deleted primary, got %d: %+v", resp.StatusCode, out)
	}
	content := out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["content"].(string)
	if content != "from-fallback" {
		t.Fatalf("content = %q", content)
	}
}
