package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"cosplay/internal/config"
)

func TestCheckModelWorkingRetriesMaxCompletionTokens(t *testing.T) {
	var sawCompletion bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if _, ok := body["max_tokens"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: max_tokens is not supported with this model. Use max_completion_tokens instead."}}`))
			return
		}
		if _, ok := body["max_completion_tokens"]; ok {
			sawCompletion = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"}}]}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	res := CheckModelWorking(context.Background(), config.ApiOpenAICompat, srv.URL+"/v1", "o3", "k", nil)
	if !res.Success || !sawCompletion {
		t.Fatalf("working check did not retry with max_completion_tokens: %+v saw=%v", res, sawCompletion)
	}
}
