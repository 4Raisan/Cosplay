package proxy_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cosplay/internal/config"
)

func TestNonStreamReadTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(3 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"late","choices":[{"message":{"role":"assistant","content":"too late"}}]}`))
	}))
	defer slow.Close()

	cfg, ts, token := setupTestEnv(t)
	one := 1
	if _, err := cfg.Runtime.Update(config.RuntimePatch{HTTPReadTimeout: &one}); err != nil {
		t.Fatal(err)
	}
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name:    "Slow",
		ApiType: config.ApiOpenAICompat,
		BaseURL: slow.URL + "/v1",
		Enabled: true,
	})
	ref := prov.ID + ":slow-model"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	})

	body, _ := json.Marshal(map[string]any{
		"model":    "cosplay-default",
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 8 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 when read timeout is 1s, got %d in %s: %s", resp.StatusCode, elapsed, raw)
	}
	if elapsed > 2500*time.Millisecond {
		t.Fatalf("read timeout did not fire, elapsed %s", elapsed)
	}
}

func TestStreamReadTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"early\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"late\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}
	}))
	defer slow.Close()

	cfg, ts, token := setupTestEnv(t)
	one := 1
	if _, err := cfg.Runtime.Update(config.RuntimePatch{HTTPReadTimeout: &one}); err != nil {
		t.Fatal(err)
	}
	prov, _ := cfg.Providers.Add(config.ProviderRecord{
		Name:    "SlowStream",
		ApiType: config.ApiOpenAICompat,
		BaseURL: slow.URL + "/v1",
		Enabled: true,
	})
	ref := prov.ID + ":slow-model"
	_, _ = cfg.Routing.Update(config.RoutingPatch{
		DefaultModel: config.PatchString{Set: true, Value: &ref},
	})

	body, _ := json.Marshal(map[string]any{
		"model":    "cosplay-default",
		"stream":   true,
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 8 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	elapsed := time.Since(start)
	if elapsed > 2500*time.Millisecond {
		t.Fatalf("streaming read timeout did not fire, elapsed %s: %s", elapsed, raw)
	}
	if !bytes.Contains(raw, []byte("early")) {
		t.Fatalf("expected the chunk sent before the deadline, got %s", raw)
	}
	if bytes.Contains(raw, []byte("late")) {
		t.Fatalf("stream continued past http_read_timeout: %s", raw)
	}
}
