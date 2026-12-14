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
	"time"

	"cosplay/internal/config"
)

func flushThenStall(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	time.Sleep(3 * time.Second)
	_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"too late"}}]}`))
}

func TestNonStreamBodyStallUsesFallback(t *testing.T) {
	stall := httptest.NewServer(http.HandlerFunc(flushThenStall))
	defer stall.Close()
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","choices":[{"index":0,"message":{"role":"assistant","content":"from-fallback"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer ok.Close()

	cfg, ts, token := setupTestEnv(t)
	one := 1
	if _, err := cfg.Runtime.Update(config.RuntimePatch{HTTPReadTimeout: &one}); err != nil {
		t.Fatal(err)
	}
	slowProv, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "Stall", ApiType: config.ApiOpenAICompat, BaseURL: stall.URL + "/v1", Enabled: true,
	})
	okProv, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "OK", ApiType: config.ApiOpenAICompat, BaseURL: ok.URL + "/v1", Enabled: true,
	})
	defRef := slowProv.ID + ":slow-model"
	fbRef := okProv.ID + ":ok-model"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &defRef},
		Fallback1:    config.PatchString{Set: true, Value: &fbRef},
	})

	client := &http.Client{Timeout: 8 * time.Second}
	post := func(path string, body any) (int, []byte) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("x-api-key", token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, out
	}

	code, out := post("/v1/chat/completions", map[string]any{
		"model":    "cosplay-default",
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	if code != http.StatusOK || !strings.Contains(string(out), "from-fallback") {
		t.Fatalf("chat body stall should fall back, got %d %s", code, out)
	}

	code, out = post("/v1/messages", map[string]any{
		"model":      "cosplay-default",
		"max_tokens": 32,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	})
	if code != http.StatusOK || !strings.Contains(string(out), "from-fallback") {
		t.Fatalf("messages body stall should fall back, got %d %s", code, out)
	}

	code, out = post("/v1/responses", map[string]any{
		"model": "cosplay-default",
		"input": "hi",
	})
	if code != http.StatusOK || !strings.Contains(string(out), "from-fallback") {
		t.Fatalf("responses body stall should fall back, got %d %s", code, out)
	}
}

func TestResponsesKeepsToolCallWhenIndexIsNotZero(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":2,\"id\":\"call_2\",\"function\":{\"name\":\"lookup\",\"arguments\":\"{}\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "Mock", ApiType: config.ApiOpenAICompat, BaseURL: mock.URL + "/v1", Enabled: true,
	})
	ref := prov.ID + ":m"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	})

	body, _ := json.Marshal(map[string]any{
		"model":  "cosplay-default",
		"input":  "find it",
		"stream": true,
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/responses", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	completed := ""
	for _, block := range strings.Split(string(raw), "\n\n") {
		if strings.Contains(block, "event: response.completed") {
			completed = block
		}
	}
	if !strings.Contains(completed, `"type":"function_call"`) || !strings.Contains(completed, `"name":"lookup"`) {
		t.Fatalf("completed response dropped the tool call:\n%s", raw)
	}
}

func TestResponsesEmitsArgumentsThatArriveBeforeTheName(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"q\\\":\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_x\",\"function\":{\"name\":\"lookup\",\"arguments\":\"1}\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "Mock", ApiType: config.ApiOpenAICompat, BaseURL: mock.URL + "/v1", Enabled: true,
	})
	ref := prov.ID + ":m"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	})

	body, _ := json.Marshal(map[string]any{"model": "cosplay-default", "input": "find it", "stream": true})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/responses", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	found := false
	for _, block := range strings.Split(string(raw), "\n\n") {
		if !strings.Contains(block, "function_call_arguments.delta") {
			continue
		}
		for _, line := range strings.Split(block, "\n") {
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var obj map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &obj) != nil {
				continue
			}
			if strings.Contains(fmt.Sprint(obj["delta"]), `{"q":`) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("argument prefix was not streamed:\n%s", raw)
	}
}

func TestJSONCompletionIsPromotedToSSE(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"chat-ok"},"finish_reason":"stop"}]}`))
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "JSON", ApiType: config.ApiOpenAICompat, BaseURL: mock.URL + "/v1", Enabled: true,
	})
	ref := prov.ID + ":m"
	_, _ = cfg.Routing.Update(config.RoutingPatch{DefaultModel: config.PatchString{Set: true, Value: &ref}})

	body, _ := json.Marshal(map[string]any{
		"model":    "cosplay-default",
		"stream":   true,
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "chat-ok") || !strings.Contains(string(raw), "[DONE]") {
		t.Fatalf("json completion was not promoted to SSE: %d %s", resp.StatusCode, raw)
	}
}

func TestEmptyProviderNameIsRejected(t *testing.T) {
	cfg, ts, _ := setupTestEnv(t)
	added, err := cfg.Providers.Add(config.ProviderRecord{
		Name: "Keep", ApiType: config.ApiLocal, BaseURL: "http://127.0.0.1:9", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/providers/"+added.ID, strings.NewReader(`{"name":"   "}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cosplay-Admin", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("blank name should be 400, got %d %s", resp.StatusCode, raw)
	}
	got, _ := cfg.Providers.Get(added.ID)
	if got.Name != "Keep" {
		t.Fatalf("blank name was saved as %q", got.Name)
	}
}

func TestAnthropicTranslationMergesUserTurns(t *testing.T) {
	var seen map[string]any
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &seen)
		msgs, _ := seen["messages"].([]any)
		for i := 1; i < len(msgs); i++ {
			prev, _ := msgs[i-1].(map[string]any)
			cur, _ := msgs[i].(map[string]any)
			if prev["role"] == cur["role"] {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"roles must alternate"}}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`))
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "Anth", ApiType: config.ApiAnthropic, BaseURL: mock.URL, Enabled: true,
	})
	ref := prov.ID + ":claude-test"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	})

	body, _ := json.Marshal(map[string]any{
		"model": "cosplay-default",
		"messages": []any{
			map[string]string{"role": "user", "content": "hi"},
			map[string]any{
				"role":    "assistant",
				"content": nil,
				"tool_calls": []any{
					map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "read", "arguments": "{}"}},
				},
			},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "file"},
			map[string]string{"role": "user", "content": "thanks"},
		},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("consecutive user turns were rejected, got %d %s", resp.StatusCode, out)
	}
}

func TestContentPartsAreNotDropped(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","choices":[{"index":0,"message":{"role":"assistant","content":[{"type":"text","text":"part-text"}]},"finish_reason":"stop"}]}`))
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name: "Parts", ApiType: config.ApiOpenAICompat, BaseURL: mock.URL + "/v1", Enabled: true,
	})
	ref := prov.ID + ":m"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	})

	body, _ := json.Marshal(map[string]any{
		"model":      "cosplay-default",
		"max_tokens": 16,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/messages", bytes.NewReader(body))
	req.Header.Set("x-api-key", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(out), "part-text") {
		t.Fatalf("content parts dropped: %d %s", resp.StatusCode, out)
	}
}
