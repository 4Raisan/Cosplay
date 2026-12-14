package proxy

import (
	"strings"

	"cosplay/internal/config"
)

var adminRank = map[string]*int{
	"auto":     nil,
	"off":      intPtr(0),
	"light":    intPtr(1),
	"balanced": intPtr(2),
	"deep":     intPtr(3),
	"xhigh":    intPtr(4),
	"max":      intPtr(5),
}

var clientRank = map[string]int{
	"low":    1,
	"mid":    2,
	"medium": 2,
	"high":   3,
	"xhigh":  4,
	"max":    5,
}

var rankKnob = map[int]string{
	1: "low",
	2: "medium",
	3: "high",
	4: "high",
	5: "high",
}

var rankBudgetTokens = map[int]int{
	1: 2048,
	2: 8192,
	3: 16384,
	4: 24576,
	5: 32000,
}

type EffortDirective struct {
	Rank      *int
	Explicit  bool
	ClampedTo *int
	Source    string
	MaxRank   int
}

func intPtr(v int) *int { return &v }

func HeuristicRank(modelID string) int {
	low := strings.ToLower(modelID)
	markers := []string{"reasoning", "deepseek", "-r1", "/r1"}
	for _, m := range markers {
		if strings.Contains(low, m) {
			return 2
		}
	}
	return 5
}

func abilityFor(cfg *config.Manager, target RouteTarget) (maxRank int, explicitCap bool, supports bool) {
	if saved, ok := cfg.ModelCaps.Get(target.ProviderID, target.Model); ok {
		exp := saved.SupportsThinking && (saved.Source == "admin" || saved.MaxRank < 5)
		return saved.MaxRank, exp, saved.SupportsThinking
	}
	hr := HeuristicRank(target.Model)
	return hr, hr < 5, true
}

func ResolveEffort(cfg *config.Manager, target RouteTarget, clientEffort string) EffortDirective {
	maxRank, explicitCap, supports := abilityFor(cfg, target)
	if !supports {
		return EffortDirective{Rank: intPtr(0), Explicit: true, Source: "off", MaxRank: maxRank}
	}

	adminLevel := cfg.Thinking.Get().LevelForSlot(target.Slot)
	if adminLevel == "off" {
		return EffortDirective{Rank: intPtr(0), Explicit: true, Source: "off", MaxRank: maxRank}
	}

	var rank *int
	source := "auto"
	if adminLevel != "auto" {
		if r := adminRank[adminLevel]; r != nil {
			v := *r
			rank = &v
			source = "admin"
		}
	} else {
		ce := strings.ToLower(strings.TrimSpace(clientEffort))
		if r, ok := clientRank[ce]; ok {
			v := r
			rank = &v
			source = "client"
		}
	}

	d := EffortDirective{
		Rank:    rank,
		Source:  source,
		MaxRank: maxRank,
	}
	if rank == nil {
		return d
	}

	d.Explicit = true
	if explicitCap && *rank > maxRank {
		clamped := maxRank
		d.ClampedTo = &clamped
		d.Rank = &clamped
	}
	return d
}

func ApplyOpenAIEffort(payload map[string]any, d EffortDirective) {
	if d.Rank == nil {
		return
	}
	if *d.Rank == 0 {
		delete(payload, "reasoning_effort")
		return
	}
	knob := rankKnob[*d.Rank]
	if knob == "" {
		knob = "medium"
	}
	payload["reasoning_effort"] = knob
}

func ApplyAnthropicEffort(payload map[string]any, d EffortDirective) {
	if d.Rank == nil {
		return
	}
	if *d.Rank == 0 {
		delete(payload, "thinking")
		return
	}
	budget := rankBudgetTokens[*d.Rank]
	if budget <= 0 {
		budget = 8192
	}
	// Anthropic requires max_tokens > budget_tokens when thinking is enabled.
	// Native /v1/messages bodies are decoded as map[string]any, so max_tokens
	// arrives as float64 rather than int.
	if mt, ok := asInt(payload["max_tokens"]); ok && mt <= budget {
		budget = mt - 512
		if budget < 1024 {
			delete(payload, "thinking")
			return
		}
	}
	payload["thinking"] = map[string]any{
		"type":          "enabled",
		"budget_tokens": budget,
	}
}
