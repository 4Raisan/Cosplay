package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cosplay/internal/config"
)

func HandleOpenAIChatCompletions(
	w http.ResponseWriter,
	r *http.Request,
	cfg *config.Manager,
	uc *UpstreamClient,
	rl *RateLimiter,
	act *ActivityBuffer,
) {
	start := time.Now()
	if err := RequireProxyAuth(r, cfg); err != nil {
		WriteProxyError(w, r, err, "")
		return
	}

	var payload map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&payload); err != nil {
		WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "Invalid JSON body: "+err.Error())
		return
	}

	msgs, _ := payload["messages"].([]any)
	if len(msgs) == 0 {
		WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "messages must be a non-empty array.")
		return
	}

	gatewayModel, _ := payload["model"].(string)
	if strings.TrimSpace(gatewayModel) == "" {
		gatewayModel = "cosplay-default"
	}
	stream, _ := payload["stream"].(bool)
	clientEffort := extractOpenAIClientEffort(payload)

	primary, attempts, routeErr := AttemptChain(gatewayModel, cfg)
	if routeErr != nil {
		act.Record(ActivityEntry{
			Endpoint:       "/v1/chat/completions",
			RequestedModel: gatewayModel,
			StatusCode:     routeErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         stream,
			Error:          routeErr.Message,
		})
		WriteProxyError(w, r, routeErr, "")
		return
	}
	rtSettings := cfg.Runtime.Get()

	var (
		chosenResp   *http.Response
		chosenBody   []byte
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
			anthPayload := openAIChatToAnthropicPayload(payload, attempt, directive)
			resp, upErr = uc.SendAnthropicMessages(r.Context(), attempt, anthPayload, stream)
		} else {
			attemptBody := cloneMap(payload)
			ApplyOpenAIEffort(attemptBody, directive)
			resp, upErr = uc.SendOpenAIChat(r.Context(), attempt, attemptBody, stream)
		}

		if upErr != nil {
			lastErr = upErr
			continue
		}
		if !stream {
			body, readErr := readUpstreamBody(resp)
			if readErr != nil {
				lastErr = readErr
				continue
			}
			chosenBody = body
			chosenTarget = attempt
			break
		}
		chosenResp = resp
		chosenTarget = attempt
		break
	}

	if chosenResp == nil && chosenBody == nil {
		if lastErr == nil {
			lastErr = NewUpstreamError(http.StatusBadGateway, "All configured providers failed.")
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/chat/completions",
			RequestedModel: gatewayModel,
			ProviderName:   primary.ProviderName,
			UpstreamModel:  primary.Model,
			StatusCode:     lastErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         stream,
			Error:          lastErr.Message,
		})
		WriteProxyError(w, r, lastErr, "")
		return
	}
	if chosenResp != nil {
		defer chosenResp.Body.Close()
	}

	cfg.ModelCaps.MarkModelUsed(chosenTarget.ProviderID, chosenTarget.Model, HeuristicRank(chosenTarget.Model))

	if !stream {
		if chosenTarget.ApiType == config.ApiAnthropic {
			handleOpenAIChatFromAnthropicNonStream(w, chosenBody, gatewayModel, chosenTarget, act, start)
			return
		}
		rawBytes := chosenBody
		var out map[string]any
		if json.Unmarshal(rawBytes, &out) == nil {
			out["model"] = gatewayModel
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(rawBytes)
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/chat/completions",
			RequestedModel: gatewayModel,
			ProviderName:   chosenTarget.ProviderName,
			UpstreamModel:  chosenTarget.Model,
			StatusCode:     http.StatusOK,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         false,
		})
		return
	}

	// Streaming response
	setSSEHeaders(w, "")
	flusher, _ := w.(http.Flusher)

	if chosenTarget.ApiType == config.ApiAnthropic {
		streamErr := translateAnthropicSSEToOpenAIChat(w, flusher, chosenResp.Body, gatewayModel)
		status := http.StatusOK
		errMsg := ""
		if streamErr != nil {
			status = http.StatusBadGateway
			errMsg = streamErr.Error()
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/chat/completions",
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

	err := IterSSE(asChatSSE(chosenResp.Body), func(_ string, data string) error {
		if data == "[DONE]" {
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			return io.EOF
		}
		var chunk map[string]any
		if json.Unmarshal([]byte(data), &chunk) == nil {
			chunk["model"] = gatewayModel
			_, _ = io.WriteString(w, FormatOpenAISSE(chunk))
		} else {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
	if err != nil && err != io.EOF {
		_, _ = io.WriteString(w, FormatOpenAISSE(map[string]any{
			"error": map[string]any{"message": err.Error(), "type": "api_error"},
		}))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/chat/completions",
			RequestedModel: gatewayModel,
			ProviderName:   chosenTarget.ProviderName,
			UpstreamModel:  chosenTarget.Model,
			StatusCode:     http.StatusBadGateway,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         true,
			Error:          err.Error(),
		})
		return
	}
	if err == nil {
		// Upstream ended without explicit [DONE]
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}
	act.Record(ActivityEntry{
		Endpoint:       "/v1/chat/completions",
		RequestedModel: gatewayModel,
		ProviderName:   chosenTarget.ProviderName,
		UpstreamModel:  chosenTarget.Model,
		StatusCode:     http.StatusOK,
		LatencyMs:      time.Since(start).Milliseconds(),
		Stream:         true,
	})
}

func extractOpenAIClientEffort(payload map[string]any) string {
	if re, ok := payload["reasoning_effort"].(string); ok && re != "" {
		return re
	}
	if oc, ok := payload["output_config"].(map[string]any); ok {
		if eff, ok := oc["effort"].(string); ok {
			return eff
		}
	}
	return ""
}

func setSSEHeaders(w http.ResponseWriter, requestID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	if requestID != "" {
		w.Header().Set("request-id", requestID)
		w.Header().Set("x-request-id", requestID)
	}
}

func openAIChatToAnthropicPayload(payload map[string]any, target RouteTarget, directive EffortDirective) map[string]any {
	rawMsgs, _ := payload["messages"].([]any)
	var systemParts []string
	var anthMsgs []map[string]any

	for _, item := range rawMsgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		switch role {
		case "system", "developer":
			if txt := extractPlainText(m["content"]); txt != "" {
				systemParts = append(systemParts, txt)
			}
		case "assistant":
			var blocks []map[string]any
			if txt := extractPlainText(m["content"]); txt != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": txt})
			}
			if tcs, ok := m["tool_calls"].([]any); ok {
				for idx, tcRaw := range tcs {
					tc, ok := tcRaw.(map[string]any)
					if !ok {
						continue
					}
					fn, _ := tc["function"].(map[string]any)
					name, _ := fn["name"].(string)
					if name == "" {
						continue
					}
					id, _ := tc["id"].(string)
					if id == "" {
						id = fmt.Sprintf("toolu_%d", idx)
					}
					argsStr, _ := fn["arguments"].(string)
					var inputObj map[string]any
					if argsStr != "" {
						_ = json.Unmarshal([]byte(argsStr), &inputObj)
					}
					if inputObj == nil {
						inputObj = map[string]any{}
					}
					blocks = append(blocks, map[string]any{
						"type":  "tool_use",
						"id":    id,
						"name":  name,
						"input": inputObj,
					})
				}
			}
			if len(blocks) > 0 {
				anthMsgs = append(anthMsgs, map[string]any{"role": "assistant", "content": blocks})
			}
		case "tool":
			callID, _ := m["tool_call_id"].(string)
			txt := extractPlainText(m["content"])
			trBlock := map[string]any{
				"type":        "tool_result",
				"tool_use_id": callID,
				"content":     txt,
			}
			// Anthropic rejects back-to-back user turns. Tool results and a
			// following user message have to share one user turn.
			anthMsgs = appendAnthropicUserBlocks(anthMsgs, []map[string]any{trBlock})
		default:
			blocks := openAIUserContentToAnthropicBlocks(m["content"])
			anthMsgs = appendAnthropicUserBlocks(anthMsgs, blocks)
		}
	}

	maxTokens := 4096
	if mt, ok := asInt(payload["max_completion_tokens"]); ok && mt > 0 {
		maxTokens = mt
	} else if mt, ok := asInt(payload["max_tokens"]); ok && mt > 0 {
		maxTokens = mt
	}

	out := map[string]any{
		"model":      target.Model,
		"max_tokens": maxTokens,
		"messages":   anthMsgs,
	}
	if len(systemParts) > 0 {
		out["system"] = strings.Join(systemParts, "\n\n")
	}
	if v, ok := payload["temperature"]; ok && v != nil {
		out["temperature"] = v
	}
	if v, ok := payload["top_p"]; ok && v != nil {
		out["top_p"] = v
	}
	if stop, ok := payload["stop"]; ok && stop != nil {
		switch s := stop.(type) {
		case string:
			if s != "" {
				out["stop_sequences"] = []string{s}
			}
		case []any:
			var seq []string
			for _, x := range s {
				if str, ok := x.(string); ok {
					seq = append(seq, str)
				}
			}
			if len(seq) > 0 {
				out["stop_sequences"] = seq
			}
		}
	}
	if tools, ok := payload["tools"].([]any); ok && len(tools) > 0 {
		var anthTools []map[string]any
		for _, tRaw := range tools {
			tMap, ok := tRaw.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tMap["function"].(map[string]any)
			if fn == nil {
				continue
			}
			name, _ := fn["name"].(string)
			if name == "" {
				continue
			}
			params, _ := fn["parameters"].(map[string]any)
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			desc, _ := fn["description"].(string)
			anthTools = append(anthTools, map[string]any{
				"name":         name,
				"description":  desc,
				"input_schema": params,
			})
		}
		if len(anthTools) > 0 {
			out["tools"] = anthTools
		}
	}
	ApplyAnthropicEffort(out, directive)
	return out
}

func openAIUserContentToAnthropicBlocks(content any) []map[string]any {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []map[string]any{{"type": "text", "text": c}}
	case []any:
		var blocks []map[string]any
		for _, partRaw := range c {
			p, ok := partRaw.(map[string]any)
			if !ok {
				continue
			}
			ptype, _ := p["type"].(string)
			switch ptype {
			case "text", "input_text":
				if txt, _ := p["text"].(string); txt != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": txt})
				}
			case "image_url":
				if iu, ok := p["image_url"].(map[string]any); ok {
					if u, _ := iu["url"].(string); u != "" {
						if strings.HasPrefix(u, "data:") {
							if meta, b64, ok := strings.Cut(u[5:], ";base64,"); ok {
								blocks = append(blocks, map[string]any{
									"type": "image",
									"source": map[string]any{
										"type":       "base64",
										"media_type": meta,
										"data":       b64,
									},
								})
							}
						} else {
							blocks = append(blocks, map[string]any{
								"type": "image",
								"source": map[string]any{
									"type": "url",
									"url":  u,
								},
							})
						}
					}
				}
			}
		}
		return blocks
	}
	return nil
}

func appendAnthropicUserBlocks(msgs []map[string]any, blocks []map[string]any) []map[string]any {
	if len(blocks) == 0 {
		return msgs
	}
	if n := len(msgs); n > 0 && msgs[n-1]["role"] == "user" {
		if prev, ok := msgs[n-1]["content"].([]map[string]any); ok {
			msgs[n-1]["content"] = append(prev, blocks...)
			return msgs
		}
	}
	return append(msgs, map[string]any{
		"role":    "user",
		"content": blocks,
	})
}

func handleOpenAIChatFromAnthropicNonStream(w http.ResponseWriter, raw []byte, gatewayModel string, target RouteTarget, act *ActivityBuffer, start time.Time) {
	var anth map[string]any
	if err := json.Unmarshal(raw, &anth); err != nil {
		WriteOpenAIError(w, http.StatusBadGateway, "api_error", "Failed decoding Anthropic response: "+err.Error())
		return
	}

	var textParts []string
	var reasoningParts []string
	var toolCalls []map[string]any

	if blocks, ok := anth["content"].([]any); ok {
		for _, bRaw := range blocks {
			b, ok := bRaw.(map[string]any)
			if !ok {
				continue
			}
			switch b["type"] {
			case "thinking":
				if t, _ := b["thinking"].(string); t != "" {
					reasoningParts = append(reasoningParts, t)
				}
			case "text":
				if t, _ := b["text"].(string); t != "" {
					textParts = append(textParts, t)
				}
			case "tool_use":
				args, _ := json.Marshal(b["input"])
				toolCalls = append(toolCalls, map[string]any{
					"id":   b["id"],
					"type": "function",
					"function": map[string]any{
						"name":      b["name"],
						"arguments": string(args),
					},
				})
			}
		}
	}

	finishReason := "stop"
	switch anth["stop_reason"] {
	case "tool_use":
		finishReason = "tool_calls"
	case "max_tokens":
		finishReason = "length"
	}

	msg := map[string]any{
		"role":    "assistant",
		"content": strings.Join(textParts, ""),
	}
	if len(reasoningParts) > 0 {
		msg["reasoning_content"] = strings.Join(reasoningParts, "")
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
		if msg["content"] == "" {
			msg["content"] = nil
		}
	}

	usageMap, _ := anth["usage"].(map[string]any)
	inTok, _ := asInt(usageMap["input_tokens"])
	outTok, _ := asInt(usageMap["output_tokens"])

	out := map[string]any{
		"id":      anth["id"],
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   gatewayModel,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       msg,
				"finish_reason": finishReason,
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
			"total_tokens":      inTok + outTok,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
	act.Record(ActivityEntry{
		Endpoint:       "/v1/chat/completions",
		RequestedModel: gatewayModel,
		ProviderName:   target.ProviderName,
		UpstreamModel:  target.Model,
		StatusCode:     http.StatusOK,
		LatencyMs:      time.Since(start).Milliseconds(),
		Stream:         false,
	})
}

func translateAnthropicSSEToOpenAIChat(w http.ResponseWriter, flusher http.Flusher, body io.Reader, gatewayModel string) error {
	id := fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	toolIdx := -1
	blockToolIdx := make(map[int]int)
	var inTok, outTok int
	var stopReason string

	emitChunk := func(delta map[string]any, finish *string, usage map[string]any) {
		choice := map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finish,
		}
		chunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   gatewayModel,
			"choices": []map[string]any{choice},
		}
		if usage != nil {
			chunk["usage"] = usage
		}
		_, _ = io.WriteString(w, FormatOpenAISSE(chunk))
		if flusher != nil {
			flusher.Flush()
		}
	}

	err := IterSSE(body, func(ev, data string) error {
		var obj map[string]any
		if json.Unmarshal([]byte(data), &obj) != nil {
			return nil
		}
		typ, _ := obj["type"].(string)
		if typ == "" {
			typ = ev
		}
		switch typ {
		case "message_start":
			if msg, ok := obj["message"].(map[string]any); ok {
				if u, ok := msg["usage"].(map[string]any); ok {
					inTok, _ = asInt(u["input_tokens"])
				}
			}
			emitChunk(map[string]any{"role": "assistant", "content": ""}, nil, nil)
		case "content_block_start":
			idx, _ := asInt(obj["index"])
			cb, _ := obj["content_block"].(map[string]any)
			if cb != nil && cb["type"] == "tool_use" {
				toolIdx++
				blockToolIdx[idx] = toolIdx
				emitChunk(map[string]any{
					"tool_calls": []map[string]any{
						{
							"index": toolIdx,
							"id":    cb["id"],
							"type":  "function",
							"function": map[string]any{
								"name":      cb["name"],
								"arguments": "",
							},
						},
					},
				}, nil, nil)
			}
		case "content_block_delta":
			idx, _ := asInt(obj["index"])
			delta, _ := obj["delta"].(map[string]any)
			if delta == nil {
				return nil
			}
			switch delta["type"] {
			case "text_delta":
				if txt, _ := delta["text"].(string); txt != "" {
					emitChunk(map[string]any{"content": txt}, nil, nil)
				}
			case "thinking_delta":
				if th, _ := delta["thinking"].(string); th != "" {
					emitChunk(map[string]any{"reasoning_content": th}, nil, nil)
				}
			case "input_json_delta":
				if pj, _ := delta["partial_json"].(string); pj != "" {
					ti := blockToolIdx[idx]
					emitChunk(map[string]any{
						"tool_calls": []map[string]any{
							{
								"index": ti,
								"function": map[string]any{
									"arguments": pj,
								},
							},
						},
					}, nil, nil)
				}
			}
		case "message_delta":
			if d, ok := obj["delta"].(map[string]any); ok {
				if sr, _ := d["stop_reason"].(string); sr != "" {
					stopReason = sr
				}
			}
			if u, ok := obj["usage"].(map[string]any); ok {
				if ot, ok := asInt(u["output_tokens"]); ok {
					outTok = ot
				}
			}
		case "message_stop":
			fr := "stop"
			switch stopReason {
			case "tool_use":
				fr = "tool_calls"
			case "max_tokens":
				fr = "length"
			}
			emitChunk(map[string]any{}, &fr, map[string]any{
				"prompt_tokens":     inTok,
				"completion_tokens": outTok,
				"total_tokens":      inTok + outTok,
			})
		}
		return nil
	})
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
	return err
}

func extractPlainText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if txt, ok := m["text"].(string); ok && txt != "" {
				parts = append(parts, txt)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	}
	return 0, false
}
