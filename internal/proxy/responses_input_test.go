package proxy_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"cosplay/internal/config"
)

func TestResponsesRequiresInput(t *testing.T) {
	_, ts, token := setupTestEnv(t)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/responses", strings.NewReader(`{"model":"cosplay-default"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 400 for missing input, got %d: %s", resp.StatusCode, raw)
	}
}

func TestResponsesCarriesImagesAndPreviousID(t *testing.T) {
	var mu sync.Mutex
	var seen []json.RawMessage
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, append(json.RawMessage(nil), raw...))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "chatcmpl-cat",
			"object": "chat.completion",
			"choices": []any{map[string]any{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": "a cat",
				},
				"finish_reason": "stop",
			}},
		})
	}))
	defer mock.Close()

	cfg, ts, token := setupTestEnv(t)
	prov, err := cfg.Providers.Add(config.ProviderRecord{
		Name:    "Vision",
		ApiType: config.ApiOpenAICompat,
		BaseURL: mock.URL + "/v1",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := prov.ID + ":vision-model"
	if _, err := cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	}); err != nil {
		t.Fatal(err)
	}

	post := func(body string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/responses", strings.NewReader(body))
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
		var out map[string]any
		raw, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("status %d body %s", resp.StatusCode, raw)
		}
		return resp.StatusCode, out
	}

	status, first := post(`{
		"model": "cosplay-default",
		"input": [{
			"role": "user",
			"content": [
				{"type": "input_text", "text": "what is this"},
				{"type": "input_image", "image_url": "https://example.com/cat.png", "detail": "high"}
			]
		}]
	}`)
	if status != http.StatusOK {
		t.Fatalf("first response status %d: %+v", status, first)
	}
	if first["previous_response_id"] != nil {
		t.Fatalf("first previous_response_id = %#v", first["previous_response_id"])
	}
	respID, _ := first["id"].(string)
	if respID == "" {
		t.Fatal("missing response id")
	}
	mu.Lock()
	if len(seen) != 1 || !bytes.Contains(seen[0], []byte("https://example.com/cat.png")) || !bytes.Contains(seen[0], []byte("what is this")) || !bytes.Contains(seen[0], []byte(`"detail":"high"`)) {
		got := ""
		if len(seen) > 0 {
			got = string(seen[0])
		}
		mu.Unlock()
		t.Fatalf("upstream dropped the image or the text: %s", got)
	}
	mu.Unlock()

	status, second := post(`{"model":"cosplay-default","previous_response_id":"` + respID + `","input":"thanks"}`)
	if status != http.StatusOK {
		t.Fatalf("continued response status %d: %+v", status, second)
	}
	if second["previous_response_id"] != respID {
		t.Fatalf("previous_response_id = %#v, want %s", second["previous_response_id"], respID)
	}
	mu.Lock()
	if len(seen) != 2 {
		mu.Unlock()
		t.Fatalf("upstream calls = %d", len(seen))
	}
	continued := string(seen[1])
	mu.Unlock()
	for _, want := range []string{"https://example.com/cat.png", "what is this", "a cat", "thanks"} {
		if !strings.Contains(continued, want) {
			t.Fatalf("continued turn missing %q: %s", want, continued)
		}
	}

	status, missing := post(`{"model":"cosplay-default","previous_response_id":"resp_missing","input":"again"}`)
	if status != http.StatusNotFound {
		t.Fatalf("unknown previous_response_id status %d: %+v", status, missing)
	}
	mu.Lock()
	n := len(seen)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("unknown previous_response_id reached upstream (%d calls)", n)
	}
}
