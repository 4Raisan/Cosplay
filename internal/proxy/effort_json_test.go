package proxy_test

import (
	"testing"

	"cosplay/internal/proxy"
)

func TestApplyAnthropicEffortClampsJSONNumberMaxTokens(t *testing.T) {
	rank := 3
	payload := map[string]any{"max_tokens": float64(512)}
	proxy.ApplyAnthropicEffort(payload, proxy.EffortDirective{Rank: &rank, Explicit: true})
	if _, ok := payload["thinking"]; ok {
		t.Fatalf("thinking budget 16384 should be dropped when max_tokens is 512, got %#v", payload["thinking"])
	}

	wider := map[string]any{"max_tokens": float64(4096)}
	proxy.ApplyAnthropicEffort(wider, proxy.EffortDirective{Rank: &rank, Explicit: true})
	thinking, ok := wider["thinking"].(map[string]any)
	if !ok {
		t.Fatal("expected thinking to stay enabled when max_tokens can cover a reduced budget")
	}
	budget, ok := thinking["budget_tokens"].(int)
	if !ok || budget != 4096-512 {
		t.Fatalf("budget = %#v, want 3584", thinking["budget_tokens"])
	}
}
