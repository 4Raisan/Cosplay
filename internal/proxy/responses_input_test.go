package proxy_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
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
