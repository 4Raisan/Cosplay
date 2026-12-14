package proxy

import (
	"fmt"
	"strings"

	"cosplay/internal/config"
)

var GatewaySlotAliases = map[string]string{
	// Primary general gateway aliases
	"cosplay-default":   "default",
	"cosplay-coding":    "primary_coding",
	"cosplay-fast":      "fast_tasks",
	"cosplay-reasoning": "heavy_analysis",
	"cosplay-research":  "research",
	// Backward-compatible Claude Code & v3 aliases
	"claude-cosplay-default":   "default",
	"claude-cosplay-coding":    "primary_coding",
	"claude-cosplay-fast":      "fast_tasks",
	"claude-cosplay-reasoning": "heavy_analysis",
	"claude-cosplay-research":  "research",
	"cosplay-sonnet-coding":    "primary_coding",
	"cosplay-haiku-tasks":      "fast_tasks",
	"cosplay-opus-analysis":    "heavy_analysis",
	"cosplay-fable-research":   "research",
}

var anthropicAliases = []struct {
	Prefix string
	Slot   string
}{
	{"claude-sonnet", "primary_coding"},
	{"claude-opus", "heavy_analysis"},
	{"claude-haiku", "fast_tasks"},
	{"claude-fable", "research"},
}

type RouteTarget struct {
	ProviderID    string
	ProviderName  string
	ApiType       config.ApiType
	Model         string
	BaseURL       string
	APIKey        string
	CustomHeaders map[string]string
	Slot          string
}

func (rt RouteTarget) Ref() string {
	return rt.ProviderID + ":" + rt.Model
}

func ResolveSlot(gatewayModel string) string {
	g := strings.TrimSpace(gatewayModel)
	if g == "" {
		return "default"
	}
	if slot, ok := GatewaySlotAliases[g]; ok {
		return slot
	}
	low := strings.ToLower(g)
	for _, a := range anthropicAliases {
		if strings.HasPrefix(low, a.Prefix) {
			return a.Slot
		}
	}
	return "default"
}

func ResolveRoute(gatewayModel string, cfg *config.Manager) (RouteTarget, *ProxyError) {
	routing := cfg.Routing.Get()
	g := strings.TrimSpace(gatewayModel)

	if g == "" {
		ref := routing.EffectiveDefault()
		if ref == "" {
			return RouteTarget{}, NewNotFoundError("No default model configured in Routing.")
		}
		return refToTarget(ref, "default", cfg)
	}

	// 1. Explicit gateway slot aliases
	if slot, ok := GatewaySlotAliases[g]; ok {
		ref := routing.EffectiveForSlot(slot)
		if ref == "" {
			return RouteTarget{}, NewNotFoundError(fmt.Sprintf("No model configured for slot %q.", slot))
		}
		return refToTarget(ref, slot, cfg)
	}

	// 2. Direct provider_id:model_id or provider_name:model_id (split on first colon only!)
	if pid, model, ok := strings.Cut(g, ":"); ok && model != "" {
		if target, matched := matchProviderPrefix(pid, model, "default", cfg); matched {
			return target, nil
		}
	}

	// 3. Direct provider_id/model_id
	if pid, model, ok := strings.Cut(g, "/"); ok && model != "" {
		if p, found := cfg.Providers.Get(pid); found && p.Enabled {
			return providerToTarget(p, model, "default"), nil
		}
	}

	// 4. Exact match against any enabled provider's discovered models (supports colons like llama3.2:latest)
	if p, found := cfg.Providers.FindProviderForBareModel(g); found {
		return providerToTarget(p, g, "default"), nil
	}

	// 5. Match bare or short model name against configured routing refs
	for _, ref := range routing.AllConfiguredRefs() {
		_, modelPart, ok := strings.Cut(ref, ":")
		if !ok {
			continue
		}
		shortName := modelPart
		if idx := strings.LastIndex(modelPart, "/"); idx >= 0 {
			shortName = modelPart[idx+1:]
		}
		if g == modelPart || g == shortName {
			return refToTarget(ref, "default", cfg)
		}
	}

	// 6. Anthropic family aliases (claude-sonnet*, claude-opus*, etc.) when not directly matched above
	low := strings.ToLower(g)
	for _, a := range anthropicAliases {
		if strings.HasPrefix(low, a.Prefix) {
			if ref := routing.EffectiveForSlot(a.Slot); ref != "" {
				return refToTarget(ref, a.Slot, cfg)
			}
		}
	}

	// 7. Fall back to configured default model
	if def := routing.EffectiveDefault(); def != "" {
		return refToTarget(def, "default", cfg)
	}

	return RouteTarget{}, NewNotFoundError(fmt.Sprintf("Unknown model %q and no default route is configured.", g))
}

// AttemptChain resolves the primary route and appends configured fallbacks.
// When the primary provider is missing or disabled, the fallbacks are still
// tried. The original resolve error is returned only when nothing usable remains.
func AttemptChain(gatewayModel string, cfg *config.Manager) (RouteTarget, []RouteTarget, *ProxyError) {
	primary, err := ResolveRoute(gatewayModel, cfg)
	if err == nil {
		return primary, append([]RouteTarget{primary}, FallbackTargets(primary, cfg)...), nil
	}
	chain := FallbackTargets(RouteTarget{}, cfg)
	if len(chain) == 0 {
		return RouteTarget{}, nil, err
	}
	return chain[0], chain, nil
}

func FallbackTargets(primary RouteTarget, cfg *config.Manager) []RouteTarget {
	routing := cfg.Routing.Get()
	var out []RouteTarget
	for _, fb := range routing.Fallbacks() {
		target, err := refToTarget(fb.Ref, fb.Slot, cfg)
		if err != nil {
			continue
		}
		if target.ProviderID == primary.ProviderID && target.Model == primary.Model {
			continue
		}
		out = append(out, target)
	}
	return out
}

func matchProviderPrefix(prefix, model, slot string, cfg *config.Manager) (RouteTarget, bool) {
	if p, ok := cfg.Providers.Get(prefix); ok {
		if !p.Enabled {
			return RouteTarget{}, false
		}
		return providerToTarget(p, model, slot), true
	}
	for _, p := range cfg.Providers.List() {
		if p.Enabled && strings.EqualFold(p.Name, prefix) {
			return providerToTarget(p, model, slot), true
		}
	}
	return RouteTarget{}, false
}

func refToTarget(ref, slot string, cfg *config.Manager) (RouteTarget, *ProxyError) {
	providerID, model, ok := strings.Cut(ref, ":")
	if !ok || model == "" {
		return RouteTarget{}, NewInvalidRequest(fmt.Sprintf("Configured model reference %q is invalid (expected provider_id:model).", ref))
	}
	p, found := cfg.Providers.Get(providerID)
	if !found {
		return RouteTarget{}, NewNotFoundError(fmt.Sprintf("Configured provider %q no longer exists.", providerID))
	}
	if !p.Enabled {
		return RouteTarget{}, NewNotFoundError(fmt.Sprintf("Provider %q is disabled.", p.Name))
	}
	return providerToTarget(p, model, slot), nil
}

func providerToTarget(p config.ProviderRecord, model, slot string) RouteTarget {
	return RouteTarget{
		ProviderID:    p.ID,
		ProviderName:  p.Name,
		ApiType:       p.ApiType,
		Model:         model,
		BaseURL:       p.BaseURL,
		APIKey:        p.APIKey,
		CustomHeaders: p.CustomHeaders,
		Slot:          slot,
	}
}
