package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cosplay/internal/config"
)

func TestStaticLogoAndFavicon(t *testing.T) {
	t.Setenv("COSPLAY_HOME", t.TempDir())
	cfg, err := config.NewManager()
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	h := NewHandler(cfg, "5.0.0", "127.0.0.1", false)

	// 1. Index HTML references new logo and favicon
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/static/logo.png") || !strings.Contains(body, "/favicon.ico") {
		t.Fatalf("GET / missing /static/logo.png or /favicon.ico references")
	}

	// 2. /static/logo.png
	reqLogo := httptest.NewRequest(http.MethodGet, "/static/logo.png", nil)
	recLogo := httptest.NewRecorder()
	h.ServeHTTP(recLogo, reqLogo)
	if recLogo.Code != http.StatusOK {
		t.Fatalf("GET /static/logo.png status = %d, want 200", recLogo.Code)
	}
	if ct := recLogo.Header().Get("Content-Type"); !strings.Contains(ct, "image/png") {
		t.Fatalf("GET /static/logo.png Content-Type = %q, want image/png", ct)
	}
	if recLogo.Body.Len() == 0 {
		t.Fatalf("GET /static/logo.png returned empty body")
	}

	// 3. /favicon.ico
	reqFav := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	recFav := httptest.NewRecorder()
	h.ServeHTTP(recFav, reqFav)
	if recFav.Code != http.StatusOK {
		t.Fatalf("GET /favicon.ico status = %d, want 200", recFav.Code)
	}
	if ct := recFav.Header().Get("Content-Type"); !strings.Contains(ct, "image/x-icon") {
		t.Fatalf("GET /favicon.ico Content-Type = %q, want image/x-icon", ct)
	}
	if recFav.Body.Len() == 0 {
		t.Fatalf("GET /favicon.ico returned empty body")
	}
}
