package proxy

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"cosplay/internal/config"
)

type AnthropicRequest struct {
	Model         string         `json:"model"`
	MaxTokens     *int           `json:"max_tokens,omitempty"`
	Messages      []AnthMessage  `json:"messages"`
	System        any            `json:"system,omitempty"`
	Tools         []AnthTool     `json:"tools,omitempty"`
	ToolChoice    map[string]any `json:"tool_choice,omitempty"`
	Stream        bool           `json:"stream,omitempty"`
	Temperature   *float64       `json:"temperature,omitempty"`
	TopP          *float64       `json:"top_p,omitempty"`
	StopSequences []string       `json:"stop_sequences,omitempty"`
	Thinking      map[string]any `json:"thinking,omitempty"`
	OutputConfig  map[string]any `json:"output_config,omitempty"`
}

type AnthMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type AnthTool struct {
	Type        string         `json:"type,omitempty"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
}

func (req *AnthropicRequest) SystemText() string {
	return extractPlainText(req.System)
}

func (req *AnthropicRequest) ClientEffort() string {
	if req.OutputConfig != nil {
		if eff, ok := req.OutputConfig["effort"].(string); ok && eff != "" {
			return eff
		}
	}
	if req.Thinking != nil {
		if typ, _ := req.Thinking["type"].(string); typ == "disabled" {
			return "off"
		}
		if budget, ok := asInt(req.Thinking["budget_tokens"]); ok {
			switch {
			case budget <= 2048:
				return "low"
			case budget <= 8192:
				return "medium"
			default:
				return "high"
			}
		}
		return "medium"
	}
	return ""
}

func newRequestID(r *http.Request) string {
	if rid := r.Header.Get("x-request-id"); rid != "" {
		return rid
	}
	if rid := r.Header.Get("request-id"); rid != "" {
		return rid
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func HandleAnthropicMessages(
	w http.ResponseWriter,
	r *http.Request,
	cfg *config.Manager,
	uc *UpstreamClient,
	rl *RateLimiter,
	act *ActivityBuffer,
) {
	start := time.Now()
	rid := newRequestID(r)
	if err := RequireProxyAuth(r, cfg); err != nil {
		WriteProxyError(w, r, err, rid)
		return
	}

	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		WriteAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "Failed to read body: "+err.Error(), rid)
		return
	}
	var payload AnthropicRequest
	if err := json.Unmarshal(rawBytes, &payload); err != nil {
		WriteAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "Invalid request body: "+err.Error(), rid)
		return
	}
	if len(payload.Messages) == 0 {
		WriteAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "messages: must provide at least one message.", rid)
		return
	}

	gatewayModel := strings.TrimSpace(payload.Model)
	if gatewayModel == "" {
		gatewayModel = "cosplay-default"
	}

	primary, routeErr := ResolveRoute(gatewayModel, cfg)
	if routeErr != nil {
		act.Record(ActivityEntry{
			Endpoint:       "/v1/messages",
			RequestedModel: gatewayModel,
			StatusCode:     routeErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         payload.Stream,
			Error:          routeErr.Message,
		})
		WriteAnthropicError(w, routeErr.Status, routeErr.Type, routeErr.Message, rid)
		return
	}

	attempts := append([]RouteTarget{primary}, FallbackTargets(primary, cfg)...)
	rtSettings := cfg.Runtime.Get()
	clientEffort := payload.ClientEffort()
	inputTokens := EstimateAnthropicTokens(&payload)

	var (
		chosenResp   *http.Response
		chosenTarget RouteTarget
		lastErr      *ProxyError
	)

	for _, attempt := range attempts {
		if rlErr := rl.Check(attempt.ProviderID, rtSettings.RateLimitRequests, rtSettings.RateLimitSeconds); rlErr != nil {
			lastErr = rlErr
			continue
		}
		directive := ResolveEffort(cfg, attempt, clientEffort)
		var resp *http.Response
		var upErr *ProxyError

		if attempt.ApiType == config.ApiAnthropic {
			var rawMap map[string]any
			_ = json.Unmarshal(rawBytes, &rawMap)
			if rawMap == nil {
				rawMap = map[string]any{}
			}
			delete(rawMap, "output_config")
			ApplyAnthropicEffort(rawMap, directive)
			resp, upErr = uc.SendAnthropicMessages(r.Context(), attempt, rawMap, payload.Stream)
		} else {
			chatBody := BuildOpenAIChatFromAnthropic(&payload, attempt, directive)
			resp, upErr = uc.SendOpenAIChat(r.Context(), attempt, chatBody, payload.Stream)
		}
		if upErr != nil {
			lastErr = upErr
			continue
		}
		chosenResp = resp
		chosenTarget = attempt
		break
	}

	if chosenResp == nil {
		if lastErr == nil {
			lastErr = NewUpstreamError(http.StatusBadGateway, "All providers failed.")
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/messages",
			RequestedModel: gatewayModel,
			ProviderName:   primary.ProviderName,
			UpstreamModel:  primary.Model,
			StatusCode:     lastErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         payload.Stream,
			Error:          lastErr.Message,
		})
		WriteAnthropicError(w, lastErr.Status, lastErr.Type, lastErr.Message, rid)
		return
	}
	defer chosenResp.Body.Close()

	cfg.ModelCaps.MarkModelUsed(chosenTarget.ProviderID, chosenTarget.Model, HeuristicRank(chosenTarget.Model))

	if !payload.Stream {
		if chosenTarget.ApiType == config.ApiAnthropic {
			outBytes, err := io.ReadAll(io.LimitReader(chosenResp.Body, 32<<20))
			if err != nil {
				WriteAnthropicError(w, http.StatusBadGateway, "api_error", "Failed reading upstream response: "+err.Error(), rid)
				return
			}
			var out map[string]any
			if json.Unmarshal(outBytes, &out) == nil {
				out["model"] = gatewayModel
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(out)
			} else {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(outBytes)
			}
		} else {
			var openAIResp map[string]any
			if err := json.NewDecoder(io.LimitReader(chosenResp.Body, 32<<20)).Decode(&openAIResp); err != nil {
				WriteAnthropicError(w, http.StatusBadGateway, "api_error", "Failed decoding upstream response: "+err.Error(), rid)
				return
			}
			anthResp := TranslateOpenAINonStreamToAnthropic(openAIResp, gatewayModel, rid, inputTokens)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(anthResp)
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/messages",
			RequestedModel: gatewayModel,
			ProviderName:   chosenTarget.ProviderName,
			UpstreamModel:  chosenTarget.Model,
			StatusCode:     http.StatusOK,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         false,
		})
		return
	}

	setSSEHeaders(w, rid)
	flusher, _ := w.(http.Flusher)

	if chosenTarget.ApiType == config.ApiAnthropic {
		streamErr := IterSSE(chosenResp.Body, func(ev, data string) error {
			if ev != "" {
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev, data)
			} else {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		})
		status := http.StatusOK
		errMsg := ""
		if streamErr != nil {
			status = http.StatusBadGateway
			errMsg = streamErr.Error()
			_, _ = io.WriteString(w, FormatAnthropicSSE("error", map[string]any{
				"type":  "error",
				"error": map[string]any{"type": "api_error", "message": streamErr.Error()},
			}))
			if flusher != nil {
				flusher.Flush()
			}
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/messages",
			RequestedModel: gatewayModel,
			ProviderName:   chosenTarget.ProviderName,
			UpstreamModel:  chosenTarget.Model,
			StatusCode:     status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         true,
			Error:          errMsg,
		})
		return
	}

	translator := NewAnthropicStreamTranslator(gatewayModel, rid, inputTokens)
	streamErr := IterSSE(chosenResp.Body, func(_ string, data string) error {
		if data == "[DONE]" {
			return io.EOF
		}
		var chunk map[string]any
		if json.Unmarshal([]byte(data), &chunk) != nil {
			return nil
		}
		for _, ev := range translator.Translate(chunk) {
			_, _ = io.WriteString(w, ev)
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
	if streamErr != nil && streamErr != io.EOF {
		_, _ = io.WriteString(w, FormatAnthropicSSE("error", map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "api_error", "message": streamErr.Error()},
		}))
		if flusher != nil {
			flusher.Flush()
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/messages",
			RequestedModel: gatewayModel,
			ProviderName:   chosenTarget.ProviderName,
			UpstreamModel:  chosenTarget.Model,
			StatusCode:     http.StatusBadGateway,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         true,
			Error:          streamErr.Error(),
		})
		return
	}
	for _, ev := range translator.Finish() {
		_, _ = io.WriteString(w, ev)
	}
	if flusher != nil {
		flusher.Flush()
	}
	act.Record(ActivityEntry{
		Endpoint:       "/v1/messages",
		RequestedModel: gatewayModel,
		ProviderName:   chosenTarget.ProviderName,
		UpstreamModel:  chosenTarget.Model,
		StatusCode:     http.StatusOK,
		LatencyMs:      time.Since(start).Milliseconds(),
		Stream:         true,
	})
}

func HandleAnthropicCountTokens(w http.ResponseWriter, r *http.Request, cfg *config.Manager) {
	rid := newRequestID(r)
	if err := RequireProxyAuth(r, cfg); err != nil {
		WriteProxyError(w, r, err, rid)
		return
	}
	var payload AnthropicRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&payload); err != nil {
		WriteAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "Invalid request body: "+err.Error(), rid)
		return
	}
	tokens := EstimateAnthropicTokens(&payload)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"input_tokens":  tokens,
		"output_tokens": 0,
	})
}

// BuildOpenAIChatFromAnthropic converts an Anthropic Messages request to OpenAI Chat format,
// preserving images (`source`) and mixed `tool_result` + text/image blocks in user messages.
func BuildOpenAIChatFromAnthropic(req *AnthropicRequest, target RouteTarget, directive EffortDirective) map[string]any {
	var messages []map[string]any
	if sys := req.SystemText(); sys != "" {
		messages = append(messages, map[string]any{"role": "system", "content": sys})
	}

	for _, msg := range req.Messages {
		switch c := msg.Content.(type) {
		case string:
			if c != "" {
				messages = append(messages, map[string]any{"role": msg.Role, "content": c})
			}
		case []any:
			if msg.Role == "assistant" {
				var textParts []string
				var toolCalls []map[string]any
				for _, bRaw := range c {
					b, ok := bRaw.(map[string]any)
					if !ok {
						continue
					}
					switch b["type"] {
					case "text":
						if t, _ := b["text"].(string); t != "" {
							textParts = append(textParts, t)
						}
					case "tool_use":
						name, _ := b["name"].(string)
						if name == "" {
							continue
						}
						id, _ := b["id"].(string)
						if id == "" {
							id = fmt.Sprintf("toolu_%d", len(toolCalls))
						}
						inp := b["input"]
						if inp == nil {
							inp = map[string]any{}
						}
						args, _ := json.Marshal(inp)
						toolCalls = append(toolCalls, map[string]any{
							"id":   id,
							"type": "function",
							"function": map[string]any{
								"name":      name,
								"arguments": string(args),
							},
						})
					}
				}
				entry := map[string]any{"role": "assistant"}
				joined := strings.Join(textParts, "")
				if joined != "" {
					entry["content"] = joined
				} else {
					entry["content"] = nil
				}
				if len(toolCalls) > 0 {
					entry["tool_calls"] = toolCalls
				}
				messages = append(messages, entry)
				continue
			}

			if msg.Role == "user" {
				var toolMsgs []map[string]any
				var userParts []map[string]any
				for _, bRaw := range c {
					b, ok := bRaw.(map[string]any)
					if !ok {
						continue
					}
					switch b["type"] {
					case "tool_result":
						id, _ := b["tool_use_id"].(string)
						if id == "" {
							continue
						}
						toolMsgs = append(toolMsgs, map[string]any{
							"role":         "tool",
							"tool_call_id": id,
							"content":      extractPlainText(b["content"]),
						})
					case "text":
						if t, _ := b["text"].(string); t != "" {
							userParts = append(userParts, map[string]any{"type": "text", "text": t})
						}
					case "image":
						if imgURL := anthImageToURL(b["source"]); imgURL != "" {
							userParts = append(userParts, map[string]any{
								"type":      "image_url",
								"image_url": map[string]any{"url": imgURL},
							})
						}
					}
				}
				// Emit tool responses first, then ALSO preserve any sibling user text/image parts!
				messages = append(messages, toolMsgs...)
				if len(userParts) == 1 && userParts[0]["type"] == "text" {
					messages = append(messages, map[string]any{"role": "user", "content": userParts[0]["text"]})
				} else if len(userParts) > 0 {
					messages = append(messages, map[string]any{"role": "user", "content": userParts})
				}
				continue
			}

			if txt := extractPlainText(c); txt != "" {
				messages = append(messages, map[string]any{"role": msg.Role, "content": txt})
			}
		}
	}

	payload := map[string]any{
		"model":    target.Model,
		"messages": messages,
		"stream":   req.Stream,
	}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		payload["max_tokens"] = *req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	if len(req.StopSequences) > 0 {
		payload["stop"] = req.StopSequences
	}

	ApplyOpenAIEffort(payload, directive)

	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			if t.Name == "" {
				continue
			}
			schema := t.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  schema,
				},
			})
		}
		if len(tools) > 0 {
			payload["tools"] = tools
			if tc := convertAnthropicToolChoice(req.ToolChoice); tc != nil {
				payload["tool_choice"] = tc
			}
		}
	}
	return payload
}

func anthImageToURL(srcRaw any) string {
	src, ok := srcRaw.(map[string]any)
	if !ok {
		return ""
	}
	switch src["type"] {
	case "base64":
		data, _ := src["data"].(string)
		if data == "" {
			return ""
		}
		mt, _ := src["media_type"].(string)
		if mt == "" {
			mt = "image/jpeg"
		}
		return "data:" + mt + ";base64," + data
	case "url":
		u, _ := src["url"].(string)
		return u
	}
	return ""
}

func convertAnthropicToolChoice(tc map[string]any) any {
	if tc == nil {
		return nil
	}
	switch tc["type"] {
	case "any":
		return "required"
	case "none":
		return "none"
	case "tool":
		if name, _ := tc["name"].(string); name != "" {
			return map[string]any{"type": "function", "function": map[string]any{"name": name}}
		}
	}
	return "auto"
}

// AnthropicStreamTranslator converts OpenAI Chat SSE chunks into compliant Anthropic Messages SSE
// with monotonic, collision-free content_block indices and deferred tool start until name arrives.
type AnthropicStreamTranslator struct {
	gatewayModel string
	messageID    string
	inputTokens  int

	started         bool
	ended           bool
	nextIndex       int
	thinkingStarted bool
	thinkingStopped bool
	thinkingIndex   int
	textStarted     bool
	textStopped     bool
	textIndex       int

	toolBlocks    map[int]*anthToolState
	usage         map[string]any
	stopReason    string
	streamedChars int
}

type anthToolState struct {
	started    bool
	blockIndex int
	id         string
	name       string
	pendingArg strings.Builder
}

func NewAnthropicStreamTranslator(gatewayModel, requestID string, inputTokens int) *AnthropicStreamTranslator {
	if requestID == "" {
		requestID = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return &AnthropicStreamTranslator{
		gatewayModel: gatewayModel,
		messageID:    "msg_" + requestID,
		inputTokens:  inputTokens,
		toolBlocks:   make(map[int]*anthToolState),
	}
}

func (t *AnthropicStreamTranslator) ensureStarted() []string {
	if t.started {
		return nil
	}
	t.started = true
	return []string{
		FormatAnthropicSSE("message_start", map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id":            t.messageID,
				"type":          "message",
				"role":          "assistant",
				"model":         t.gatewayModel,
				"content":       []any{},
				"stop_reason":   nil,
				"stop_sequence": nil,
				"usage": map[string]any{
					"input_tokens":  t.inputTokens,
					"output_tokens": 0,
				},
			},
		}),
	}
}

func (t *AnthropicStreamTranslator) Translate(chunk map[string]any) []string {
	var events []string
	events = append(events, t.ensureStarted()...)

	if u, ok := chunk["usage"].(map[string]any); ok && len(u) > 0 {
		t.usage = u
	}
	choices, _ := chunk["choices"].([]any)
	for _, cRaw := range choices {
		c, ok := cRaw.(map[string]any)
		if !ok {
			continue
		}
		if fr, _ := c["finish_reason"].(string); fr != "" {
			switch fr {
			case "tool_calls", "function_call":
				t.stopReason = "tool_use"
			case "length":
				t.stopReason = "max_tokens"
			default:
				t.stopReason = "end_turn"
			}
		}
		delta, _ := c["delta"].(map[string]any)
		if delta == nil {
			continue
		}
		if rc, _ := delta["reasoning_content"].(string); rc != "" {
			events = append(events, t.onThinking(rc)...)
		} else if r2, _ := delta["reasoning"].(string); r2 != "" {
			events = append(events, t.onThinking(r2)...)
		}
		if txt, _ := delta["content"].(string); txt != "" {
			events = append(events, t.onText(txt)...)
		}
		if tcs, ok := delta["tool_calls"].([]any); ok {
			for _, tcRaw := range tcs {
				if tc, ok := tcRaw.(map[string]any); ok {
					events = append(events, t.onToolCall(tc)...)
				}
			}
		}
	}
	return events
}

func (t *AnthropicStreamTranslator) onThinking(text string) []string {
	var events []string
	if !t.thinkingStarted {
		t.thinkingStarted = true
		t.thinkingIndex = t.nextIndex
		t.nextIndex++
		events = append(events, FormatAnthropicSSE("content_block_start", map[string]any{
			"type":          "content_block_start",
			"index":         t.thinkingIndex,
			"content_block": map[string]any{"type": "thinking", "thinking": ""},
		}))
	}
	if !t.thinkingStopped {
		t.streamedChars += len(text)
		events = append(events, FormatAnthropicSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": t.thinkingIndex,
			"delta": map[string]any{"type": "thinking_delta", "thinking": text},
		}))
	}
	return events
}

func (t *AnthropicStreamTranslator) closeThinking() []string {
	if !t.thinkingStarted || t.thinkingStopped {
		return nil
	}
	t.thinkingStopped = true
	return []string{
		FormatAnthropicSSE("content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": t.thinkingIndex,
		}),
	}
}

func (t *AnthropicStreamTranslator) onText(text string) []string {
	var events []string
	events = append(events, t.closeThinking()...)
	if !t.textStarted {
		t.textStarted = true
		t.textIndex = t.nextIndex
		t.nextIndex++
		events = append(events, FormatAnthropicSSE("content_block_start", map[string]any{
			"type":          "content_block_start",
			"index":         t.textIndex,
			"content_block": map[string]any{"type": "text", "text": ""},
		}))
	}
	if !t.textStopped {
		t.streamedChars += len(text)
		events = append(events, FormatAnthropicSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": t.textIndex,
			"delta": map[string]any{"type": "text_delta", "text": text},
		}))
	}
	return events
}

func (t *AnthropicStreamTranslator) closeText() []string {
	if !t.textStarted || t.textStopped {
		return nil
	}
	t.textStopped = true
	return []string{
		FormatAnthropicSSE("content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": t.textIndex,
		}),
	}
}

func (t *AnthropicStreamTranslator) onToolCall(tc map[string]any) []string {
	var events []string
	idx, _ := asInt(tc["index"])
	st, ok := t.toolBlocks[idx]
	if !ok {
		st = &anthToolState{}
		t.toolBlocks[idx] = st
	}
	if id, _ := tc["id"].(string); id != "" {
		st.id = id
	}
	fn, _ := tc["function"].(map[string]any)
	if fn != nil {
		if name, _ := fn["name"].(string); name != "" {
			st.name = name
		}
		if args, _ := fn["arguments"].(string); args != "" {
			if st.started {
				t.streamedChars += len(args)
				events = append(events, FormatAnthropicSSE("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": st.blockIndex,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": args},
				}))
				return events
			}
			st.pendingArg.WriteString(args)
		}
	}

	if !st.started && st.name != "" {
		events = append(events, t.startToolBlock(idx, st)...)
	}
	return events
}

func (t *AnthropicStreamTranslator) startToolBlock(idx int, st *anthToolState) []string {
	var events []string
	events = append(events, t.closeThinking()...)
	events = append(events, t.closeText()...)

	st.started = true
	st.blockIndex = t.nextIndex
	t.nextIndex++
	id := st.id
	if id == "" {
		id = fmt.Sprintf("toolu_%d", idx)
	}
	events = append(events, FormatAnthropicSSE("content_block_start", map[string]any{
		"type":  "content_block_start",
		"index": st.blockIndex,
		"content_block": map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  st.name,
			"input": map[string]any{},
		},
	}))
	if st.pendingArg.Len() > 0 {
		pj := st.pendingArg.String()
		st.pendingArg.Reset()
		t.streamedChars += len(pj)
		events = append(events, FormatAnthropicSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": st.blockIndex,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": pj},
		}))
	}
	return events
}

func (t *AnthropicStreamTranslator) Finish() []string {
	if t.ended {
		return nil
	}
	t.ended = true
	var events []string
	events = append(events, t.ensureStarted()...)
	events = append(events, t.closeThinking()...)
	events = append(events, t.closeText()...)

	indices := make([]int, 0, len(t.toolBlocks))
	for idx := range t.toolBlocks {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		st := t.toolBlocks[idx]
		if !st.started {
			events = append(events, t.startToolBlock(idx, st)...)
		}
		events = append(events, FormatAnthropicSSE("content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": st.blockIndex,
		}))
	}

	outTok := (t.streamedChars + 3) / 4
	if t.usage != nil {
		if ct, ok := asInt(t.usage["completion_tokens"]); ok {
			outTok = ct
		}
	}
	sr := t.stopReason
	if sr == "" {
		if len(t.toolBlocks) > 0 {
			sr = "tool_use"
		} else {
			sr = "end_turn"
		}
	}
	events = append(events, FormatAnthropicSSE("message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   sr,
			"stop_sequence": nil,
		},
		"usage": map[string]any{
			"input_tokens":  t.inputTokens,
			"output_tokens": outTok,
		},
	}))
	events = append(events, FormatAnthropicSSE("message_stop", map[string]any{"type": "message_stop"}))
	return events
}

func TranslateOpenAINonStreamToAnthropic(data map[string]any, gatewayModel, requestID string, inputTokens int) map[string]any {
	choices, _ := data["choices"].([]any)
	var choice map[string]any
	if len(choices) > 0 {
		choice, _ = choices[0].(map[string]any)
	}
	msg, _ := choice["message"].(map[string]any)
	usage, _ := data["usage"].(map[string]any)

	var content []map[string]any
	if rc, _ := msg["reasoning_content"].(string); rc != "" {
		content = append(content, map[string]any{"type": "thinking", "thinking": rc})
	} else if r2, _ := msg["reasoning"].(string); r2 != "" {
		content = append(content, map[string]any{"type": "thinking", "thinking": r2})
	}
	if txt, _ := msg["content"].(string); txt != "" {
		content = append(content, map[string]any{"type": "text", "text": txt})
	}
	if tcs, ok := msg["tool_calls"].([]any); ok {
		for idx, tcRaw := range tcs {
			tc, ok := tcRaw.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tc["function"].(map[string]any)
			argsStr, _ := fn["arguments"].(string)
			var parsedInput map[string]any
			if argsStr != "" {
				_ = json.Unmarshal([]byte(argsStr), &parsedInput)
			}
			if parsedInput == nil {
				parsedInput = map[string]any{}
			}
			id, _ := tc["id"].(string)
			if id == "" {
				id = fmt.Sprintf("toolu_%d", idx)
			}
			content = append(content, map[string]any{
				"type":  "tool_use",
				"id":    id,
				"name":  fn["name"],
				"input": parsedInput,
			})
		}
	}

	stopReason := "end_turn"
	switch choice["finish_reason"] {
	case "tool_calls", "function_call":
		stopReason = "tool_use"
	case "length":
		stopReason = "max_tokens"
	}

	inTok := inputTokens
	if pt, ok := asInt(usage["prompt_tokens"]); ok && pt > 0 {
		inTok = pt
	}
	outTok, _ := asInt(usage["completion_tokens"])

	return map[string]any{
		"id":            "msg_" + requestID,
		"type":          "message",
		"role":          "assistant",
		"model":         gatewayModel,
		"content":       content,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage": map[string]any{
			"input_tokens":  inTok,
			"output_tokens": outTok,
		},
	}
}

func EstimateAnthropicTokens(req *AnthropicRequest) int {
	chars := len(req.SystemText())
	for _, m := range req.Messages {
		switch c := m.Content.(type) {
		case string:
			chars += len(c)
		case []any:
			for _, bRaw := range c {
				b, ok := bRaw.(map[string]any)
				if !ok {
					continue
				}
				switch b["type"] {
				case "text":
					if t, _ := b["text"].(string); t != "" {
						chars += len(t)
					}
				case "thinking":
					if t, _ := b["thinking"].(string); t != "" {
						chars += len(t)
					}
				case "tool_use":
					raw, _ := json.Marshal(b["input"])
					chars += len(fmt.Sprint(b["name"])) + len(raw)
				case "tool_result":
					chars += len(extractPlainText(b["content"]))
				}
			}
		}
	}
	for _, t := range req.Tools {
		raw, _ := json.Marshal(t.InputSchema)
		chars += len(t.Name) + len(t.Description) + len(raw)
	}
	toks := (chars + 3) / 4
	if toks < 1 && chars > 0 {
		return 1
	}
	return toks
}
