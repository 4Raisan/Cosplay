package proxy

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"cosplay/internal/config"
)

// RequireProxyAuth validates Bearer or x-api-key against RuntimeSettings.APIAuthToken.
// Fails closed if the configured token is empty.
func RequireProxyAuth(r *http.Request, cfg *config.Manager) *ProxyError {
	expected := strings.TrimSpace(cfg.Runtime.Get().APIAuthToken)
	if expected == "" {
		return NewAuthError("Proxy authentication token is not configured.")
	}
	got := extractProxyToken(r)
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		return NewAuthError("Invalid or missing proxy authentication token.")
	}
	return nil
}

func extractProxyToken(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); auth != "" {
		parts := strings.SplitN(strings.TrimSpace(auth), " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "bearer") {
			return strings.TrimSpace(parts[1])
		}
	}
	if key := r.Header.Get("x-api-key"); key != "" {
		return strings.TrimSpace(key)
	}
	return ""
}
