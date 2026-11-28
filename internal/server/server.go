package server

import (
	"net/http"
	"strings"

	"cosplay/internal/api"
	"cosplay/internal/config"
	"cosplay/internal/providers"
	"cosplay/internal/proxy"
	"cosplay/web"
)

func NewHandler(cfg *config.Manager, version, bindHost string, allowLAN bool) http.Handler {
	tracker := providers.NewCheckTracker()
	limiter := proxy.NewRateLimiter()
	activity := proxy.NewActivityBuffer(100)
	uc := proxy.NewUpstreamClient(cfg)
	h := api.NewHandler(cfg, tracker, limiter, activity, version, bindHost)

	staticHandler := http.StripPrefix("/static/", web.StaticHandler())

	admin := func(fn http.HandlerFunc) http.HandlerFunc {
		return api.RequireAdmin(cfg, allowLAN, fn)
	}

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path

		// Static UI
		if p == "/" && r.Method == http.MethodGet {
			data, err := web.IndexHTML()
			if err != nil {
				http.Error(w, "UI missing", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(data)
			return
		}
		if strings.HasPrefix(p, "/static/") && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			staticHandler.ServeHTTP(w, r)
			return
		}
		if p == "/favicon.ico" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			data, err := web.FaviconICO()
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/x-icon")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if r.Method == http.MethodGet {
				_, _ = w.Write(data)
			}
			return
		}

		// Health
		if p == "/health" && r.Method == http.MethodGet {
			h.Health(w, r)
			return
		}

		// Proxy endpoints (/v1/*)
		switch {
		case p == "/v1/chat/completions" && r.Method == http.MethodPost:
			proxy.HandleOpenAIChatCompletions(w, r, cfg, uc, limiter, activity)
			return
		case p == "/v1/messages" && r.Method == http.MethodPost:
			proxy.HandleAnthropicMessages(w, r, cfg, uc, limiter, activity)
			return
		case p == "/v1/messages/count_tokens" && r.Method == http.MethodPost:
			proxy.HandleAnthropicCountTokens(w, r, cfg)
			return
		case p == "/v1/responses" && r.Method == http.MethodPost:
			proxy.HandleOpenAIResponses(w, r, cfg, uc, limiter, activity)
			return
		case p == "/v1/models" && r.Method == http.MethodGet:
			proxy.HandleListModels(w, r, cfg)
			return
		case strings.HasPrefix(p, "/v1/models/") && r.Method == http.MethodGet:
			modelID := strings.TrimPrefix(p, "/v1/models/")
			proxy.HandleGetModel(w, r, cfg, modelID)
			return
		}

		// Admin API (/api/*)
		if strings.HasPrefix(p, "/api/") {
			switch {
			case p == "/api/providers" && r.Method == http.MethodGet:
				admin(h.ListProviders)(w, r)
				return
			case p == "/api/providers" && r.Method == http.MethodPost:
				admin(h.AddProvider)(w, r)
				return
			case p == "/api/providers/validate" && r.Method == http.MethodPost:
				admin(h.ValidateProvider)(w, r)
				return
			case strings.HasPrefix(p, "/api/providers/"):
				rest := strings.TrimPrefix(p, "/api/providers/")
				pid, sub, hasSub := strings.Cut(rest, "/")
				if pid == "" {
					http.NotFound(w, r)
					return
				}
				if !hasSub {
					switch r.Method {
					case http.MethodPut:
						admin(func(w http.ResponseWriter, r *http.Request) { h.UpdateProvider(w, r, pid) })(w, r)
						return
					case http.MethodDelete:
						admin(func(w http.ResponseWriter, r *http.Request) { h.DeleteProvider(w, r, pid) })(w, r)
						return
					}
				} else {
					switch {
					case sub == "refresh-models" && r.Method == http.MethodPost:
						admin(func(w http.ResponseWriter, r *http.Request) { h.RefreshModels(w, r, pid) })(w, r)
						return
					case sub == "models" && r.Method == http.MethodGet:
						admin(func(w http.ResponseWriter, r *http.Request) { h.GetModels(w, r, pid) })(w, r)
						return
					case sub == "check-working" && r.Method == http.MethodPost:
						admin(func(w http.ResponseWriter, r *http.Request) { h.CheckWorkingModels(w, r, pid) })(w, r)
						return
					case sub == "check-model" && r.Method == http.MethodPost:
						admin(func(w http.ResponseWriter, r *http.Request) { h.CheckSingleModel(w, r, pid) })(w, r)
						return
					}
				}
			case p == "/api/routing" && r.Method == http.MethodGet:
				admin(h.GetRouting)(w, r)
				return
			case p == "/api/routing" && r.Method == http.MethodPut:
				admin(h.UpdateRouting)(w, r)
				return
			case p == "/api/thinking" && r.Method == http.MethodGet:
				admin(h.GetThinking)(w, r)
				return
			case p == "/api/thinking" && r.Method == http.MethodPut:
				admin(h.UpdateThinking)(w, r)
				return
			case p == "/api/thinking/capabilities" && r.Method == http.MethodGet:
				admin(h.GetThinkingCapabilities)(w, r)
				return
			case p == "/api/thinking/capabilities" && r.Method == http.MethodPut:
				admin(h.UpdateThinkingCapabilities)(w, r)
				return
			case p == "/api/runtime" && r.Method == http.MethodGet:
				admin(h.GetRuntime)(w, r)
				return
			case p == "/api/runtime" && r.Method == http.MethodPut:
				admin(h.UpdateRuntime)(w, r)
				return
			case p == "/api/runtime/reveal-token" && r.Method == http.MethodPost:
				admin(h.RevealRuntimeToken)(w, r)
				return
			case p == "/api/runtime/regenerate-token" && r.Method == http.MethodPost:
				admin(h.RegenerateToken)(w, r)
				return
			case p == "/api/activity" && r.Method == http.MethodGet:
				admin(h.GetActivity)(w, r)
				return
			case p == "/api/diagnostics" && r.Method == http.MethodGet:
				admin(h.Diagnostics)(w, r)
				return
			case p == "/api/reset-data" && r.Method == http.MethodPost:
				admin(h.ResetData)(w, r)
				return
			}
		}

		http.NotFound(w, r)
	})

	return api.SecurityHeaders(mux)
}
