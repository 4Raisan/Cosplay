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
	responses    *responseMemory
}

func NewUpstreamClient(cfg *config.Manager) *UpstreamClient {
	return &UpstreamClient{cfg: cfg, responses: newResponseMemory(128)}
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

	// http_read_timeout bounds the whole upstream call. That includes a stream:
	// the cancel stays on the body until it is closed, so a slow SSE read stops
	// at the same deadline as a non-streaming body.
	var cancel context.CancelFunc
	if rt.HTTPReadTimeout > 0 {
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

// asChatSSE passes an SSE body through. When an upstream ignores stream=true
// and returns one JSON chat completion, that body is turned into a single
// SSE chunk so the client does not finish on an empty [DONE].
func asChatSSE(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	var skipped []byte
	for {
		b, err := br.ReadByte()
		if err != nil {
			return io.MultiReader(bytes.NewReader(skipped), br)
		}
		if b == ' ' || b == '\n' || b == '\r' || b == '\t' {
			skipped = append(skipped, b)
			continue
		}
		if b != '{' {
			_ = br.UnreadByte()
			return io.MultiReader(bytes.NewReader(skipped), br)
		}
		rest, readErr := io.ReadAll(io.LimitReader(br, 32<<20))
		raw := append([]byte{'{'}, rest...)
		if readErr != nil {
			return bytes.NewReader(append(skipped, raw...))
		}
		var obj map[string]any
		if json.Unmarshal(raw, &obj) != nil {
			return bytes.NewReader(append(skipped, raw...))
		}
		return strings.NewReader(jsonChatCompletionToSSE(obj))
	}
}

func jsonChatCompletionToSSE(obj map[string]any) string {
	choices, _ := obj["choices"].([]any)
	for _, cRaw := range choices {
		c, ok := cRaw.(map[string]any)
		if !ok {
			continue
		}
		if _, hasDelta := c["delta"]; hasDelta {
			continue
		}
		msg, _ := c["message"].(map[string]any)
		if msg == nil {
			continue
		}
		delta := map[string]any{}
		if txt := extractPlainText(msg["content"]); txt != "" {
			delta["content"] = txt
		}
		if tcs, ok := msg["tool_calls"]; ok {
			delta["tool_calls"] = tcs
		}
		if rc, _ := msg["reasoning_content"].(string); rc != "" {
			delta["reasoning_content"] = rc
		}
		c["delta"] = delta
		delete(c, "message")
	}
	if obj["object"] == nil || obj["object"] == "chat.completion" {
		obj["object"] = "chat.completion.chunk"
	}
	raw, _ := json.Marshal(obj)
	return "data: " + string(raw) + "\n\n"
}

// readUpstreamBody reads a non-streaming upstream body and closes it.
// A read error is a failed attempt, so the caller can try the next fallback
// before anything has been written to the client.
func readUpstreamBody(resp *http.Response) ([]byte, *ProxyError) {
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, NewUpstreamError(http.StatusBadGateway, "Failed reading upstream response: "+err.Error())
	}
	return b, nil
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
