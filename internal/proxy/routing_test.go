package proxy_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"cosplay/internal/config"
)

func TestUnknownModelDoesNotUseDefault(t *testing.T) {
	var hits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-default",
			"object":  "chat.completion",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "from-default"}, "finish_reason": "stop"}},
		})
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, err := cfg.Providers.Add(config.ProviderRecord{
		Name:    "Known",
		ApiType: config.ApiOpenAICompat,
		BaseURL: mock.URL + "/v1",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := prov.ID + ":real-model"
	if _, err := cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
		Fallback1:    config.PatchString{Set: true, Value: &ref},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Providers.SetModels(prov.ID, []config.ModelRecord{
		{ModelID: "real-model", DisplayName: "real-model"},
	}); err != nil {
		t.Fatal(err)
	}

	post := func(path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	before := hits.Load()
	status, raw := post("/v1/chat/completions", `{"model":"no-such-model","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusNotFound {
		t.Fatalf("chat unknown model: got %d %s", status, raw)
	}
	if !bytes.Contains([]byte(raw), []byte("Unknown model")) {
		t.Fatalf("chat error should name the unknown model: %s", raw)
	}
	status, raw = post("/v1/responses", `{"model":"no-such-model","input":"hi"}`)
	if status != http.StatusNotFound {
		t.Fatalf("responses unknown model: got %d %s", status, raw)
	}
	status, raw = post("/v1/messages", `{"model":"no-such-model","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusNotFound {
		t.Fatalf("messages unknown model: got %d %s", status, raw)
	}
	if hits.Load() != before {
		t.Fatalf("unknown model reached upstream %d times", hits.Load()-before)
	}

	status, raw = post("/v1/chat/completions", `{"model":"cosplay-default","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK || !bytes.Contains([]byte(raw), []byte("from-default")) {
		t.Fatalf("slot should still use the default route, got %d %s", status, raw)
	}
	status, raw = post("/v1/chat/completions", `{"model":"real-model","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK {
		t.Fatalf("discovered model should route, got %d %s", status, raw)
	}
	status, raw = post("/v1/chat/completions", `{"model":"`+ref+`","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK {
		t.Fatalf("provider:model should route, got %d %s", status, raw)
	}
}
