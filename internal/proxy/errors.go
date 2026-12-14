package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
)

type ProxyError struct {
	Status  int
	Type    string
	Message string
	// unknownModel is set when the client named something that is not a slot
	// and not a known provider model. Callers must not substitute another route.
	unknownModel bool
}

func (e *ProxyError) Error() string {
	return e.Message
}

func NewAuthError(msg string) *ProxyError {
	return &ProxyError{Status: http.StatusUnauthorized, Type: "authentication_error", Message: msg}
}

func NewInvalidRequest(msg string) *ProxyError {
	return &ProxyError{Status: http.StatusBadRequest, Type: "invalid_request_error", Message: msg}
}

func NewNotFoundError(msg string) *ProxyError {
	return &ProxyError{Status: http.StatusNotFound, Type: "not_found_error", Message: msg}
}

func newUnknownModelError(name string) *ProxyError {
	return &ProxyError{
		Status:       http.StatusNotFound,
		Type:         "not_found_error",
		Message:      fmt.Sprintf("Unknown model %q.", name),
		unknownModel: true,
	}
}

func NewRateLimitError(msg string) *ProxyError {
	return &ProxyError{Status: http.StatusTooManyRequests, Type: "rate_limit_error", Message: msg}
}

func NewUpstreamError(status int, msg string) *ProxyError {
	if status < 400 {
		status = http.StatusBadGateway
	}
	errType := "api_error"
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		errType = "authentication_error"
	case http.StatusNotFound:
		errType = "not_found_error"
	case http.StatusTooManyRequests:
		errType = "rate_limit_error"
	case http.StatusBadRequest:
		errType = "invalid_request_error"
	}
	return &ProxyError{Status: status, Type: errType, Message: msg}
}

func WriteOpenAIError(w http.ResponseWriter, status int, errType, message string) {
	if status < 400 {
		status = http.StatusBadGateway
	}
	if errType == "" {
		errType = "api_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errType,
			"param":   nil,
			"code":    nil,
		},
	})
}

func WriteAnthropicError(w http.ResponseWriter, status int, errType, message, requestID string) {
	if status < 400 {
		status = http.StatusBadGateway
	}
	if errType == "" {
		errType = "api_error"
	}
	payload := map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    errType,
			"message": message,
		},
	}
	if requestID != "" {
		payload["request_id"] = requestID
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func WriteProxyError(w http.ResponseWriter, r *http.Request, err *ProxyError, requestID string) {
	if len(r.URL.Path) >= 12 && r.URL.Path[:12] == "/v1/messages" {
		WriteAnthropicError(w, err.Status, err.Type, err.Message, requestID)
		return
	}
	WriteOpenAIError(w, err.Status, err.Type, err.Message)
}

func FormatAnthropicSSE(event string, data any) string {
	raw, _ := json.Marshal(data)
	return fmt.Sprintf("event: %s\ndata: %s\n\n", event, string(raw))
}

func FormatOpenAISSE(data any) string {
	raw, _ := json.Marshal(data)
	return fmt.Sprintf("data: %s\n\n", string(raw))
}
