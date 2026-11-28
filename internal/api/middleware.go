package api

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"cosplay/internal/config"
)

func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func RequireAdmin(cfg *config.Manager, allowLAN bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowLAN {
			if !isLoopbackRemote(r.RemoteAddr) {
				writeJSONErr(w, http.StatusForbidden, "Admin API is restricted to loopback clients.")
				return
			}
			if !isLoopbackHost(r.Host) {
				writeJSONErr(w, http.StatusForbidden, "Invalid Host header for local admin endpoint.")
				return
			}
		}

		if origin := r.Header.Get("Origin"); origin != "" && !allowLAN {
			if !isLoopbackOrigin(origin) {
				writeJSONErr(w, http.StatusForbidden, "Cross-origin admin requests are blocked.")
				return
			}
		}

		if isMutatingMethod(r.Method) {
			if r.Header.Get("X-Cosplay-Admin") != "1" && !hasValidBearer(r, cfg) {
				writeJSONErr(w, http.StatusForbidden, "Missing X-Cosplay-Admin header or bearer token.")
				return
			}
		}

		next(w, r)
	}
}

func isMutatingMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func isLoopbackRemote(remoteAddr string) bool {
	if remoteAddr == "" {
		return false
	}
	if ap, err := netip.ParseAddrPort(remoteAddr); err == nil {
		return ap.Addr().Unmap().IsLoopback()
	}
	if addr, err := netip.ParseAddr(remoteAddr); err == nil {
		return addr.Unmap().IsLoopback()
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr.Unmap().IsLoopback()
		}
	}
	return false
}

func isLoopbackHost(hostHeader string) bool {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return true
	}
	if strings.HasPrefix(h, "[") {
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		} else {
			h = strings.Trim(h, "[]")
		}
	} else if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.ToLower(h)
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return isLoopbackHost(u.Host)
}

func hasValidBearer(r *http.Request, cfg *config.Manager) bool {
	expected := strings.TrimSpace(cfg.Runtime.Get().APIAuthToken)
	if expected == "" {
		return false
	}
	auth := r.Header.Get("Authorization")
	parts := strings.SplitN(strings.TrimSpace(auth), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return false
	}
	got := strings.TrimSpace(parts[1])
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

func writeJSONErr(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"detail": detail})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
