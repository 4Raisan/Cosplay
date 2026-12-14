package proxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"cosplay/internal/config"
	"cosplay/internal/providers"
)

type UpstreamClient struct {
	cfg          *config.Manager
	noStreamOpts sync.Map // providerID -> bool
}

func NewUpstreamClient(cfg *config.Manager) *UpstreamClient {
	return &UpstreamClient{cfg: cfg}
}

func (uc *UpstreamClient) SendOpenAIChat(ctx context.Context, target RouteTarget, payload map[string]any, stream bool) (*http.Response, *ProxyError) {
	url := providers.ChatCompletionsURL(target.ApiType, target.BaseURL)
	if url == "" {
		return nil, NewUpstreamError(http.StatusBadGateway, "Provider "+target.ProviderName+" has no base URL configured.")
	}

	body := cloneMap(payload)
	body["model"] = target.Model
	body["stream"] = stream

	sentStreamOpts := false
	if stream {
		if _, skip := uc.noStreamOpts.Load(target.ProviderID); !skip {
			body["stream_options"] = map[string]any{"include_usage": true}
			sentStreamOpts = true
		}
	} else {
		delete(body, "stream_options")
	}

	resp, rawErr, pErr := uc.doJSONPost(ctx, url, target, body, stream)
	if pErr != nil && sentStreamOpts && resp != nil && resp.StatusCode == http.StatusBadRequest {
		low := strings.ToLower(rawErr)
		if strings.Contains(low, "stream_options") || strings.Contains(low, "include_usage") || strings.Contains(low, "unrecognized") || strings.Contains(low, "extra") {
			uc.noStreamOpts.Store(target.ProviderID, true)
			delete(body, "stream_options")
			resp, _, pErr = uc.doJSONPost(ctx, url, target, body, stream)
		}
	}
	return resp, pErr
}

func (uc *UpstreamClient) SendAnthropicMessages(ctx context.Context, target RouteTarget, payload map[string]any, stream bool) (*http.Response, *ProxyError) {
	url := providers.AnthropicMessagesURL(target.BaseURL)
	if url == "" {
		return nil, NewUpstreamError(http.StatusBadGateway, "Provider "+target.ProviderName+" has no base URL configured.")
	}
	body := cloneMap(payload)
	body["model"] = target.Model
	body["stream"] = stream
	resp, _, pErr := uc.doJSONPost(ctx, url, target, body, stream)
	return resp, pErr
}

func (uc *UpstreamClient) doJSONPost(ctx context.Context, targetURL string, target RouteTarget, body map[string]any, stream bool) (*http.Response, string, *ProxyError) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, "", NewInvalidRequest("Failed to encode upstream request: " + err.Error())
	}

	rt := uc.cfg.Runtime.Get()
	ctx = providers.WithDialTimeout(ctx, time.Duration(rt.ConnectionTimeout)*time.Second)

	// Streaming responses stay open for the life of the generation. The read
	// timeout bounds non-streaming calls, whose body is consumed before return.
	var cancel context.CancelFunc
	if !stream && rt.HTTPReadTimeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(rt.HTTPReadTimeout)*time.Second)
	}
	keepCancel := false
	if cancel != nil {
		defer func() {
			if !keepCancel {
				cancel()
			}
		}()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		return nil, "", NewUpstreamError(http.StatusBadGateway, "Invalid upstream URL: "+err.Error())
	}
	providers.ApplyAuthHeaders(req, target.ApiType, target.APIKey, target.CustomHeaders)

	resp, err := providers.StreamClient.Do(req)
	if err != nil {
		return nil, "", NewUpstreamError(http.StatusBadGateway, "Upstream connection failed: "+err.Error())
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		snippet := extractUpstreamErrorMessage(resp.Body)
		if snippet == "" {
			snippet = http.StatusText(resp.StatusCode)
		}
		return resp, snippet, NewUpstreamError(resp.StatusCode, snippet)
	}
	if cancel != nil {
		resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
		keepCancel = true
	}
	return resp, "", nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.once.Do(c.cancel)
	return err
}

func extractUpstreamErrorMessage(r io.Reader) string {
	b, err := io.ReadAll(io.LimitReader(r, 8192))
	if err != nil || len(b) == 0 {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(b, &obj) == nil {
		if e, ok := obj["error"].(map[string]any); ok {
			if msg, ok := e["message"].(string); ok && msg != "" {
				return trimLen(msg, 500)
			}
		}
		if e, ok := obj["error"].(string); ok && e != "" {
			return trimLen(e, 500)
		}
		if msg, ok := obj["message"].(string); ok && msg != "" {
			return trimLen(msg, 500)
		}
	}
	return trimLen(strings.TrimSpace(string(b)), 500)
}

func trimLen(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// IterSSE parses standard SSE events (supporting both `event:` + `data:` blocks and `data:`-only lines).
func IterSSE(r io.Reader, fn func(eventName, data string) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	var eventName string
	var dataLines []string

	flush := func() error {
		if len(dataLines) == 0 {
			eventName = ""
			return nil
		}
		data := strings.Join(dataLines, "\n")
		ev := eventName
		eventName = ""
		dataLines = dataLines[:0]
		return fn(ev, data)
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(line[len("event:"):])
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(line[len("data:"):]))
			continue
		}
	}
	if len(dataLines) > 0 {
		if err := flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}
