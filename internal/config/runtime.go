package config

import (
	"crypto/rand"
	"encoding/base64"
	"path/filepath"
	"strings"
	"sync"
)

// RuntimeSettings mirrors ~/.cosplay/runtime.json.
type RuntimeSettings struct {
	APIAuthToken        string `json:"api_auth_token"`
	ServerPort          int    `json:"server_port"`
	ConnectionTimeout   int    `json:"connection_timeout"`
	HTTPReadTimeout     int    `json:"http_read_timeout"`
	RateLimitRequests   int    `json:"rate_limit_requests"`
	RateLimitSeconds    int    `json:"rate_limit_seconds"`
	SkipTitleGeneration bool   `json:"skip_title_generation,omitempty"`
}

// RuntimePatch supports partial updates without clobbering omitted fields.
type RuntimePatch struct {
	ServerPort        *int `json:"server_port"`
	ConnectionTimeout *int `json:"connection_timeout"`
	HTTPReadTimeout   *int `json:"http_read_timeout"`
	RateLimitRequests *int `json:"rate_limit_requests"`
	RateLimitSeconds  *int `json:"rate_limit_seconds"`
}

// RuntimeView is the sanitized public representation returned on GET /api/runtime.
type RuntimeView struct {
	APIAuthTokenMasked string `json:"api_auth_token_masked"`
	HasToken           bool   `json:"has_token"`
	ServerHost         string `json:"server_host"`
	ServerPort         int    `json:"server_port"`
	ConnectionTimeout  int    `json:"connection_timeout"`
	HTTPReadTimeout    int    `json:"http_read_timeout"`
	RateLimitRequests  int    `json:"rate_limit_requests"`
	RateLimitSeconds   int    `json:"rate_limit_seconds"`
}

func defaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		APIAuthToken:      generateToken(),
		ServerPort:        8082,
		ConnectionTimeout: 30,
		HTTPReadTimeout:   300,
		RateLimitRequests: 60,
		RateLimitSeconds:  60,
	}
}

func generateToken() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand only fails in catastrophic OS states; panic rather than issuing a predictable token.
		panic("crypto/rand failed: " + err.Error())
	}
	return "csk-" + base64.RawURLEncoding.EncodeToString(buf)
}

func MaskToken(tok string) string {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return ""
	}
	if len(tok) <= 10 {
		return "****"
	}
	return tok[:6] + "..." + tok[len(tok)-4:]
}

// RuntimeStore manages runtime.json thread-safely.
type RuntimeStore struct {
	mu       sync.RWMutex
	dir      string
	settings RuntimeSettings
}

func NewRuntimeStore(dir string) *RuntimeStore {
	s := &RuntimeStore{
		dir:      dir,
		settings: defaultRuntimeSettings(),
	}
	_ = s.Load()
	return s
}

func (s *RuntimeStore) path() string {
	return filepath.Join(s.dir, "runtime.json")
}

func (s *RuntimeStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cur := defaultRuntimeSettings()
	exists, _, err := ReadJSONFile(s.path(), &cur)
	if err != nil {
		return err
	}
	needSave := !exists
	if strings.TrimSpace(cur.APIAuthToken) == "" {
		cur.APIAuthToken = generateToken()
		needSave = true
	}
	if cur.ServerPort < 1 || cur.ServerPort > 65535 {
		cur.ServerPort = 8082
		needSave = true
	}
	if cur.ConnectionTimeout < 1 {
		cur.ConnectionTimeout = 30
		needSave = true
	}
	if cur.HTTPReadTimeout < 5 {
		cur.HTTPReadTimeout = 300
		needSave = true
	}
	if cur.RateLimitRequests < 0 {
		cur.RateLimitRequests = 0
		needSave = true
	}
	if cur.RateLimitSeconds < 1 {
		cur.RateLimitSeconds = 60
		needSave = true
	}
	s.settings = cur
	if needSave {
		return WriteJSONAtomic(s.path(), s.settings)
	}
	return nil
}

func (s *RuntimeStore) Get() RuntimeSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *RuntimeStore) View(host string) RuntimeView {
	st := s.Get()
	if host == "" {
		host = "127.0.0.1"
	}
	return RuntimeView{
		APIAuthTokenMasked: MaskToken(st.APIAuthToken),
		HasToken:           strings.TrimSpace(st.APIAuthToken) != "",
		ServerHost:         host,
		ServerPort:         st.ServerPort,
		ConnectionTimeout:  st.ConnectionTimeout,
		HTTPReadTimeout:    st.HTTPReadTimeout,
		RateLimitRequests:  st.RateLimitRequests,
		RateLimitSeconds:   st.RateLimitSeconds,
	}
}

func (s *RuntimeStore) Update(patch RuntimePatch) (RuntimeSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.settings
	if patch.ServerPort != nil {
		next.ServerPort = *patch.ServerPort
	}
	if patch.ConnectionTimeout != nil {
		next.ConnectionTimeout = *patch.ConnectionTimeout
	}
	if patch.HTTPReadTimeout != nil {
		next.HTTPReadTimeout = *patch.HTTPReadTimeout
	}
	if patch.RateLimitRequests != nil {
		next.RateLimitRequests = *patch.RateLimitRequests
	}
	if patch.RateLimitSeconds != nil {
		next.RateLimitSeconds = *patch.RateLimitSeconds
	}
	if err := WriteJSONAtomic(s.path(), next); err != nil {
		return s.settings, err
	}
	s.settings = next
	return s.settings, nil
}

func (s *RuntimeStore) RegenerateToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.settings
	next.APIAuthToken = generateToken()
	if err := WriteJSONAtomic(s.path(), next); err != nil {
		return "", err
	}
	s.settings = next
	return next.APIAuthToken, nil
}
