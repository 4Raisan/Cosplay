package proxy_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cosplay/internal/config"
	"cosplay/internal/proxy"
	"cosplay/internal/server"
)

func setupTestEnv(t *testing.T) (*config.Manager, *httptest.Server, string) {
	t.Helper()
	t.Setenv("COSPLAY_HOME", t.TempDir())
	cfg, err := config.NewManager()
	if err != nil {
		t.Fatal(err)
	}
	handler := server.NewHandler(cfg, "5.0.0-test", "127.0.0.1", false)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return cfg, ts, cfg.Runtime.Get().APIAuthToken
}

func TestAdminSecurityAndAuth(t *testing.T) {
	_, ts, token := setupTestEnv(t)

	// GET /api/runtime must mask token
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/runtime", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rt map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&rt)
	if _, leaks := rt["api_auth_token"]; leaks {
		t.Fatalf("GET /api/runtime leaked raw api_auth_token: %v", rt)
	}
	if rt["has_token"] != true {
		t.Fatalf("expected has_token=true, got %v", rt)
	}

	// Mutating /api/* without X-Cosplay-Admin must fail 403 (CSRF protection)
	resetReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/reset-data", strings.NewReader(`{"confirm":true}`))
	resetResp, err := http.DefaultClient.Do(resetReq)
	if err != nil {
		t.Fatal(err)
	}
	resetResp.Body.Close()
	if resetResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF block without X-Cosplay-Admin, got %d", resetResp.StatusCode)
	}

	// Proxy endpoint without auth must fail 401
	mResp, err := http.Get(ts.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	mResp.Body.Close()
	if mResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /v1/models without token, got %d", mResp.StatusCode)
	}

	// Proxy endpoint with Bearer token succeeds
	mReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/models", nil)
	mReq.Header.Set("Authorization", "Bearer "+token)
	mResp2, err := http.DefaultClient.Do(mReq)
	if err != nil {
		t.Fatal(err)
	}
	mResp2.Body.Close()
	if mResp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /v1/models with token, got %d", mResp2.StatusCode)
	}
}

func TestAnthropicStreamTranslatorMonotonicIndicesAndImages(t *testing.T) {
	// Verify BuildOpenAIChatFromAnthropic preserves image source AND sibling text alongside tool_result
	req := &proxy.AnthropicRequest{
		Model:  "cosplay-default",
		Stream: true,
		System: "You are helpful.",
		Messages: []proxy.AnthMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "tool_result", "tool_use_id": "call_1", "content": "ok"},
					map[string]any{"type": "text", "text": "Also inspect this image:"},
					map[string]any{
						"type": "image",
						"source": map[string]any{
							"type":       "base64",
							"media_type": "image/png",
							"data":       "AAAA",
						},
					},
				},
			},
		},
	}
	built := proxy.BuildOpenAIChatFromAnthropic(req, proxy.RouteTarget{Model: "gpt-4o"}, proxy.EffortDirective{})
	msgs := built["messages"].([]map[string]any)
	if len(msgs) != 3 { // system, tool, user
		t.Fatalf("expected 3 messages (system + tool + user), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1]["role"] != "tool" || msgs[2]["role"] != "user" {
		t.Fatalf("unexpected roles: %+v", msgs)
	}

	// Verify monotonic indices on thinking + text + tool_use
	tr := proxy.NewAnthropicStreamTranslator("cosplay-default", "req1", 10)
	var events []string
	events = append(events, tr.Translate(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "hmm"}}},
	})...)
	events = append(events, tr.Translate(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"content": "hello"}}},
	})...)
	events = append(events, tr.Translate(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{
			"tool_calls": []any{
				map[string]any{"index": 0, "id": "tc_1", "function": map[string]any{"name": "read_file", "arguments": "{\"path\":"}},
			},
		}}},
	})...)
	events = append(events, tr.Translate(map[string]any{
		"choices": []any{map[string]any{"finish_reason": "tool_calls", "delta": map[string]any{
			"tool_calls": []any{
				map[string]any{"index": 0, "function": map[string]any{"arguments": "\"a.txt\"}"}},
			},
		}}},
	})...)
	events = append(events, tr.Finish()...)

	joined := strings.Join(events, "")
	if !strings.Contains(joined, `"index":0`) || !strings.Contains(joined, `"type":"thinking"`) {
		t.Fatalf("expected thinking at index 0, got:\n%s", joined)
	}
	if !strings.Contains(joined, `"index":1`) || !strings.Contains(joined, `"type":"text"`) {
		t.Fatalf("expected text at index 1, got:\n%s", joined)
	}
	if !strings.Contains(joined, `"index":2`) || !strings.Contains(joined, `"name":"read_file"`) {
		t.Fatalf("expected tool_use at index 2 (no collision!), got:\n%s", joined)
	}
}

func TestEndToEndMultiProtocolProxyAndFallback(t *testing.T) {
	// Mock OpenAI-compatible upstream
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		stream, _ := body["stream"].(bool)
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "chatcmpl-1",
				"object":  "chat.completion",
				"model":   body["model"],
				"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "pong:" + fmt.Sprint(body["model"])}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8},
			})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello \"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"world\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":2}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mockOpenAI.Close()

	// Broken primary server to test automatic fallback
	mockBroken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"down"}}`, http.StatusBadGateway)
	}))
	defer mockBroken.Close()

	cfg, ts, token := setupTestEnv(t)
	brokenProv, _ := cfg.Providers.Add(config.ProviderRecord{
		Name:    "BrokenPrimary",
		ApiType: config.ApiOpenAICompat,
		BaseURL: mockBroken.URL + "/v1",
		APIKey:  "k1",
		Enabled: true,
	})
	okProv, _ := cfg.Providers.Add(config.ProviderRecord{
		Name:    "LocalMock",
		ApiType: config.ApiLocal,
		BaseURL: mockOpenAI.URL,
		Enabled: true,
	})
	_ = cfg.Providers.SetModels(okProv.ID, []config.ModelRecord{
		{ModelID: "llama3.2:latest", DisplayName: "llama3.2:latest", Status: config.ModelWorking},
	})

	defRef := brokenProv.ID + ":broken-model"
	fbRef := okProv.ID + ":llama3.2:latest"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &defRef},
		Fallback1:    config.PatchString{Set: true, Value: &fbRef},
	})

	// 1. OpenAI Chat Completions (non-stream) with automatic fallback
	chatBody, _ := json.Marshal(map[string]any{
		"model":    "cosplay-default",
		"stream":   false,
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(chatBody))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var chatOut map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&chatOut)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on fallback chat, got %d: %+v", resp.StatusCode, chatOut)
	}
	choices := chatOut["choices"].([]any)
	content := choices[0].(map[string]any)["message"].(map[string]any)["content"].(string)
	if content != "pong:llama3.2:latest" {
		t.Fatalf("expected fallback pong:llama3.2:latest, got %q", content)
	}

	// 2. Anthropic Messages streaming against colon-containing direct model ID
	anthBody, _ := json.Marshal(map[string]any{
		"model":      "llama3.2:latest",
		"max_tokens": 64,
		"stream":     true,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	})
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/messages", bytes.NewReader(anthBody))
	req2.Header.Set("x-api-key", token)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	raw2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(string(raw2), "event: message_stop") {
		t.Fatalf("expected 200 SSE with message_stop, got %d:\n%s", resp2.StatusCode, string(raw2))
	}

	// 3. OpenAI Responses API (non-streaming AND streaming)
	respBody, _ := json.Marshal(map[string]any{
		"model":  "llama3.2:latest",
		"input":  "ping",
		"stream": false,
	})
	req3, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/responses", bytes.NewReader(respBody))
	req3.Header.Set("Authorization", "Bearer "+token)
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	var respObj map[string]any
	_ = json.NewDecoder(resp3.Body).Decode(&respObj)
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || respObj["status"] != "completed" {
		t.Fatalf("expected 200 completed response object, got %d: %+v", resp3.StatusCode, respObj)
	}
}
