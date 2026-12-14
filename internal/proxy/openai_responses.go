package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"cosplay/internal/config"
)

type ResponsesRequest struct {
	Model              string           `json:"model"`
	Input              any              `json:"input"`
	Instructions       string           `json:"instructions,omitempty"`
	MaxOutputTokens    *int             `json:"max_output_tokens,omitempty"`
	Tools              []map[string]any `json:"tools,omitempty"`
	Stream             bool             `json:"stream,omitempty"`
	Temperature        *float64         `json:"temperature,omitempty"`
	TopP               *float64         `json:"top_p,omitempty"`
	OutputConfig       map[string]any   `json:"output_config,omitempty"`
	Reasoning          map[string]any   `json:"reasoning,omitempty"`
	PreviousResponseID string           `json:"previous_response_id,omitempty"`
}

func (r *ResponsesRequest) hasInput() bool {
	switch inp := r.Input.(type) {
	case string:
		return strings.TrimSpace(inp) != ""
	case []any:
		return len(inp) > 0
	default:
		return false
	}
}

func (r *ResponsesRequest) clientEffort() string {
	if r.Reasoning != nil {
		if eff, _ := r.Reasoning["effort"].(string); eff != "" {
			return eff
		}
	}
	if r.OutputConfig != nil {
		if eff, _ := r.OutputConfig["effort"].(string); eff != "" {
			return eff
		}
	}
	return ""
}

func (r *ResponsesRequest) toOpenAIChatPayload(target RouteTarget, directive EffortDirective) map[string]any {
	var messages []any
	if strings.TrimSpace(r.Instructions) != "" {
		messages = append(messages, map[string]any{"role": "system", "content": r.Instructions})
	}

	switch inp := r.Input.(type) {
	case string:
		if inp != "" {
			messages = append(messages, map[string]any{"role": "user", "content": inp})
		}
	case []any:
		for _, itemRaw := range inp {
			switch it := itemRaw.(type) {
			case string:
				messages = append(messages, map[string]any{"role": "user", "content": it})
			case map[string]any:
				typ, _ := it["type"].(string)
				switch typ {
				case "function_call":
					callID, _ := it["call_id"].(string)
					if callID == "" {
						callID, _ = it["id"].(string)
					}
					name, _ := it["name"].(string)
					args, _ := it["arguments"].(string)
					messages = append(messages, map[string]any{
						"role":    "assistant",
						"content": nil,
						"tool_calls": []map[string]any{
							{
								"id":   callID,
								"type": "function",
								"function": map[string]any{
									"name":      name,
									"arguments": args,
								},
							},
						},
					})
				case "input_image", "image_url":
					if part := responsesImagePart(it); part != nil {
						messages = append(messages, map[string]any{
							"role":    "user",
							"content": []any{part},
						})
					}
				case "function_call_output":
					callID, _ := it["call_id"].(string)
					outputText := ""
					switch outVal := it["output"].(type) {
					case string:
						outputText = outVal
					default:
						b, _ := json.Marshal(outVal)
						outputText = string(b)
					}
					messages = append(messages, map[string]any{
						"role":         "tool",
						"tool_call_id": callID,
						"content":      outputText,
					})
				default:
					role, _ := it["role"].(string)
					if role == "" {
						role = "user"
					}
					content := responsesContentToChat(it["content"])
					if responsesContentEmpty(content) {
						break
					}
					messages = append(messages, map[string]any{"role": role, "content": content})
				}
			}
		}
	}

	payload := map[string]any{
		"model":    target.Model,
		"messages": messages,
		"stream":   r.Stream,
	}
	if r.MaxOutputTokens != nil && *r.MaxOutputTokens > 0 {
		payload["max_tokens"] = *r.MaxOutputTokens
	}
	if r.Temperature != nil {
		payload["temperature"] = *r.Temperature
	}
	if r.TopP != nil {
		payload["top_p"] = *r.TopP
	}
	if len(r.Tools) > 0 {
		var tools []map[string]any
		for _, t := range r.Tools {
			name, _ := t["name"].(string)
			if name == "" {
				if fn, ok := t["function"].(map[string]any); ok {
					tools = append(tools, map[string]any{"type": "function", "function": fn})
				}
				continue
			}
			params, _ := t["parameters"].(map[string]any)
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			desc, _ := t["description"].(string)
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        name,
					"description": desc,
					"parameters":  params,
				},
			})
		}
		if len(tools) > 0 {
			payload["tools"] = tools
		}
	}
	ApplyOpenAIEffort(payload, directive)
	return payload
}

// responsesContentToChat keeps text and images. Plain-text extraction drops
// input_image parts, so a vision turn would reach the upstream with no picture.
func responsesContentToChat(content any) any {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []any
		for _, raw := range c {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := p["type"].(string)
			switch typ {
			case "input_image", "image_url":
				if part := responsesImagePart(p); part != nil {
					parts = append(parts, part)
				}
			default:
				if txt, _ := p["text"].(string); txt != "" {
					parts = append(parts, map[string]any{"type": "text", "text": txt})
				}
			}
		}
		return parts
	default:
		return nil
	}
}

func responsesContentEmpty(content any) bool {
	switch c := content.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(c) == ""
	case []any:
		return len(c) == 0
	default:
		return false
	}
}

func responsesImagePart(p map[string]any) map[string]any {
	url, detail := responsesImageURL(p["image_url"])
	if url == "" {
		if u, _ := p["url"].(string); u != "" {
			url = u
		}
	}
	if d, _ := p["detail"].(string); d != "" {
		detail = d
	}
	if strings.TrimSpace(url) == "" {
		return nil
	}
	img := map[string]any{"url": url}
	if detail != "" {
		img["detail"] = detail
	}
	return map[string]any{"type": "image_url", "image_url": img}
}

func responsesImageURL(v any) (string, string) {
	switch iu := v.(type) {
	case string:
		return iu, ""
	case map[string]any:
		url, _ := iu["url"].(string)
		detail, _ := iu["detail"].(string)
		return url, detail
	default:
		return "", ""
	}
}

func messageMaps(v any) []map[string]any {
	switch msgs := v.(type) {
	case []map[string]any:
		return msgs
	case []any:
		out := make([]map[string]any, 0, len(msgs))
		for _, item := range msgs {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func loadPreviousMessages(uc *UpstreamClient, id string) ([]map[string]any, *ProxyError) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, nil
	}
	if uc == nil || uc.responses == nil {
		return nil, NewNotFoundError(fmt.Sprintf("Previous response %q was not found.", id))
	}
	msgs, ok := uc.responses.Get(id)
	if !ok {
		return nil, NewNotFoundError(fmt.Sprintf("Previous response %q was not found.", id))
	}
	return msgs, nil
}

// prependResponseHistory puts the stored turn in front of the new input.
// A system message on the new request replaces one stored from earlier.
func prependResponseHistory(payload map[string]any, prior []map[string]any) {
	fresh := messageMaps(payload["messages"])
	var system map[string]any
	var rest []map[string]any
	for _, m := range fresh {
		role, _ := m["role"].(string)
		if (role == "system" || role == "developer") && system == nil {
			system = m
			continue
		}
		rest = append(rest, m)
	}
	var priorRest []map[string]any
	for _, m := range prior {
		role, _ := m["role"].(string)
		if role == "system" || role == "developer" {
			if system == nil {
				system = m
			}
			continue
		}
		priorRest = append(priorRest, m)
	}
	out := make([]any, 0, 1+len(priorRest)+len(rest))
	if system != nil {
		out = append(out, system)
	}
	for _, m := range priorRest {
		out = append(out, m)
	}
	for _, m := range rest {
		out = append(out, m)
	}
	payload["messages"] = out
}

func assistantMessageFromChat(openAIResp map[string]any) map[string]any {
	out := map[string]any{"role": "assistant", "content": ""}
	choices, _ := openAIResp["choices"].([]any)
	if len(choices) == 0 {
		return out
	}
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	if msg == nil {
		return out
	}
	if msg["content"] != nil {
		out["content"] = msg["content"]
	}
	if tcs, ok := msg["tool_calls"]; ok && tcs != nil {
		out["tool_calls"] = tcs
	}
	return out
}

func HandleOpenAIResponses(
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
		WriteOpenAIError(w, err.Status, err.Type, err.Message)
		return
	}

	var payload ResponsesRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&payload); err != nil {
		WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "Invalid JSON body: "+err.Error())
		return
	}

	gatewayModel := strings.TrimSpace(payload.Model)
	if gatewayModel == "" {
		gatewayModel = "cosplay-default"
	}
	if !payload.hasInput() {
		WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "input is required.")
		return
	}

	primary, attempts, routeErr := AttemptChain(gatewayModel, cfg)
	if routeErr != nil {
		act.Record(ActivityEntry{
			Endpoint:       "/v1/responses",
			RequestedModel: gatewayModel,
			StatusCode:     routeErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         payload.Stream,
			Error:          routeErr.Message,
		})
		WriteOpenAIError(w, routeErr.Status, routeErr.Type, routeErr.Message)
		return
	}
	prevID := strings.TrimSpace(payload.PreviousResponseID)
	prior, prevErr := loadPreviousMessages(uc, prevID)
	if prevErr != nil {
		act.Record(ActivityEntry{
			Endpoint:       "/v1/responses",
			RequestedModel: gatewayModel,
			StatusCode:     prevErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         payload.Stream,
			Error:          prevErr.Message,
		})
		WriteOpenAIError(w, prevErr.Status, prevErr.Type, prevErr.Message)
		return
	}
	rtSettings := cfg.Runtime.Get()
	clientEffort := payload.clientEffort()

	var (
		chosenResp     *http.Response
		chosenBody     []byte
		chosenTarget   RouteTarget
		chosenMessages []map[string]any
		lastErr        *ProxyError
	)

	for _, attempt := range attempts {
		if rlErr := rl.Check(attempt.ProviderID, rtSettings.RateLimitRequests, rtSettings.RateLimitSeconds); rlErr != nil {
			lastErr = rlErr
			continue
		}
		directive := ResolveEffort(cfg, attempt, clientEffort)
		chatPayload := payload.toOpenAIChatPayload(attempt, directive)
		if len(prior) > 0 {
			prependResponseHistory(chatPayload, prior)
		}
		var resp *http.Response
		var upErr *ProxyError

		if attempt.ApiType == config.ApiAnthropic {
			anthPayload := openAIChatToAnthropicPayload(chatPayload, attempt, directive)
			resp, upErr = uc.SendAnthropicMessages(r.Context(), attempt, anthPayload, payload.Stream)
		} else {
			resp, upErr = uc.SendOpenAIChat(r.Context(), attempt, chatPayload, payload.Stream)
		}
		if upErr != nil {
			lastErr = upErr
			continue
		}
		if !payload.Stream {
			body, readErr := readUpstreamBody(resp)
			if readErr != nil {
				lastErr = readErr
				continue
			}
			chosenBody = body
			chosenTarget = attempt
			chosenMessages = messageMaps(chatPayload["messages"])
			break
		}
		chosenResp = resp
		chosenTarget = attempt
		chosenMessages = messageMaps(chatPayload["messages"])
		break
	}

	if chosenResp == nil && chosenBody == nil {
		if lastErr == nil {
			lastErr = NewUpstreamError(http.StatusBadGateway, "All providers failed.")
		}
		act.Record(ActivityEntry{
			Endpoint:       "/v1/responses",
			RequestedModel: gatewayModel,
			ProviderName:   primary.ProviderName,
			UpstreamModel:  primary.Model,
			StatusCode:     lastErr.Status,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         payload.Stream,
			Error:          lastErr.Message,
		})
		WriteOpenAIError(w, lastErr.Status, lastErr.Type, lastErr.Message)
		return
	}
	if chosenResp != nil {
		defer chosenResp.Body.Close()
	}

	cfg.ModelCaps.MarkModelUsed(chosenTarget.ProviderID, chosenTarget.Model, HeuristicRank(chosenTarget.Model))

	responseID := "resp_" + rid
	msgID := "msg_" + rid
	created := time.Now().Unix()

	if !payload.Stream {
		var openAIResp map[string]any
		if chosenTarget.ApiType == config.ApiAnthropic {
			var anth map[string]any
			if err := json.Unmarshal(chosenBody, &anth); err != nil {
				WriteOpenAIError(w, http.StatusBadGateway, "api_error", "Failed decoding upstream response: "+err.Error())
				return
			}
			openAIResp = anthToOpenAIChatShape(anth)
		} else {
			if err := json.Unmarshal(chosenBody, &openAIResp); err != nil {
				WriteOpenAIError(w, http.StatusBadGateway, "api_error", "Failed decoding upstream response: "+err.Error())
				return
			}
		}
		out := buildResponsesObjectFromChat(openAIResp, responseID, msgID, gatewayModel, created, prevID)
		if uc.responses != nil {
			uc.responses.Save(responseID, chosenMessages, assistantMessageFromChat(openAIResp))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
		act.Record(ActivityEntry{
			Endpoint:       "/v1/responses",
			RequestedModel: gatewayModel,
			ProviderName:   chosenTarget.ProviderName,
			UpstreamModel:  chosenTarget.Model,
			StatusCode:     http.StatusOK,
			LatencyMs:      time.Since(start).Milliseconds(),
			Stream:         false,
		})
		return
	}

	// Streaming Responses API
	setSSEHeaders(w, rid)
	flusher, _ := w.(http.Flusher)

	emit := func(ev string, data any) {
		_, _ = io.WriteString(w, FormatAnthropicSSE(ev, data))
		if flusher != nil {
			flusher.Flush()
		}
	}

	emit("response.created", map[string]any{
		"type":     "response.created",
		"response": responseSkeleton(responseID, gatewayModel, created, "in_progress", prevID),
	})
	emit("response.in_progress", map[string]any{
		"type":     "response.in_progress",
		"response": responseSkeleton(responseID, gatewayModel, created, "in_progress", prevID),
	})
	emit("response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": 0,
		"item": map[string]any{
			"id":      msgID,
			"type":    "message",
			"status":  "in_progress",
			"role":    "assistant",
			"content": []any{},
		},
	})
	emit("response.content_part.added", map[string]any{
		"type":          "response.content_part.added",
		"item_id":       msgID,
		"output_index":  0,
		"content_index": 0,
		"part":          map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
	})

	type respToolCall struct {
		itemID      string
		callID      string
		name        string
		args        strings.Builder
		outputIndex int
		added       bool
	}

	var textBuf strings.Builder
	var usageMap map[string]any
	var finishReason string
	tools := make(map[int]*respToolCall)

	handleChunk := func(chunk map[string]any) {
		if u, ok := chunk["usage"].(map[string]any); ok && len(u) > 0 {
			usageMap = u
		}
		choices, _ := chunk["choices"].([]any)
		for _, cRaw := range choices {
			c, ok := cRaw.(map[string]any)
			if !ok {
				continue
			}
			if fr, _ := c["finish_reason"].(string); fr != "" {
				finishReason = fr
			}
			delta, _ := c["delta"].(map[string]any)
			if delta == nil {
				continue
			}
			if txt, _ := delta["content"].(string); txt != "" {
				textBuf.WriteString(txt)
				emit("response.output_text.delta", map[string]any{
					"type":          "response.output_text.delta",
					"item_id":       msgID,
					"output_index":  0,
					"content_index": 0,
					"delta":         txt,
				})
			}
			if tcs, ok := delta["tool_calls"].([]any); ok {
				for _, tcRaw := range tcs {
					tc, ok := tcRaw.(map[string]any)
					if !ok {
						continue
					}
					idx, _ := asInt(tc["index"])
					st, ok := tools[idx]
					if !ok {
						st = &respToolCall{
							itemID:      fmt.Sprintf("fc_%s_%d", rid, idx),
							outputIndex: idx + 1,
						}
						tools[idx] = st
					}
					if id, _ := tc["id"].(string); id != "" {
						st.callID = id
					}
					fn, _ := tc["function"].(map[string]any)
					chunkArgs := ""
					if fn != nil {
						if name, _ := fn["name"].(string); name != "" {
							st.name = name
						}
						if args, _ := fn["arguments"].(string); args != "" {
							chunkArgs = args
							st.args.WriteString(args)
						}
					}
					if !st.added && st.name != "" {
						st.added = true
						cid := st.callID
						if cid == "" {
							cid = fmt.Sprintf("call_%d", idx)
						}
						st.callID = cid
						emit("response.output_item.added", map[string]any{
							"type":         "response.output_item.added",
							"output_index": st.outputIndex,
							"item": map[string]any{
								"id":        st.itemID,
								"type":      "function_call",
								"status":    "in_progress",
								"call_id":   cid,
								"name":      st.name,
								"arguments": "",
							},
						})
						// Arguments may have arrived before the name. Emit the
						// whole buffer once the function call exists.
						if st.args.Len() > 0 {
							emit("response.function_call_arguments.delta", map[string]any{
								"type":         "response.function_call_arguments.delta",
								"item_id":      st.itemID,
								"output_index": st.outputIndex,
								"delta":        st.args.String(),
							})
						}
					} else if st.added && chunkArgs != "" {
						emit("response.function_call_arguments.delta", map[string]any{
							"type":         "response.function_call_arguments.delta",
							"item_id":      st.itemID,
							"output_index": st.outputIndex,
							"delta":        chunkArgs,
						})
					}
				}
			}
		}
	}

	var streamErr error
	if chosenTarget.ApiType == config.ApiAnthropic {
		anthToolMap := make(map[int]int)
		nextAnthTool := 0
		streamErr = IterSSE(chosenResp.Body, func(ev, data string) error {
			var obj map[string]any
			if json.Unmarshal([]byte(data), &obj) != nil {
				return nil
			}
			typ, _ := obj["type"].(string)
			if typ == "" {
				typ = ev
			}
			switch typ {
			case "content_block_start":
				bidx, _ := asInt(obj["index"])
				cb, _ := obj["content_block"].(map[string]any)
				if cb != nil && cb["type"] == "tool_use" {
					ti := nextAnthTool
					nextAnthTool++
					anthToolMap[bidx] = ti
					handleChunk(map[string]any{
						"choices": []map[string]any{{
							"delta": map[string]any{
								"tool_calls": []map[string]any{{
									"index": ti,
									"id":    cb["id"],
									"function": map[string]any{
										"name":      cb["name"],
										"arguments": "",
									},
								}},
							},
						}},
					})
				}
			case "content_block_delta":
				bidx, _ := asInt(obj["index"])
				d, _ := obj["delta"].(map[string]any)
				if d == nil {
					return nil
				}
				switch d["type"] {
				case "text_delta":
					if txt, _ := d["text"].(string); txt != "" {
						handleChunk(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": txt}}}})
					}
				case "input_json_delta":
					if pj, _ := d["partial_json"].(string); pj != "" {
						handleChunk(map[string]any{
							"choices": []map[string]any{{
								"delta": map[string]any{
									"tool_calls": []map[string]any{{
										"index":    anthToolMap[bidx],
										"function": map[string]any{"arguments": pj},
									}},
								},
							}},
						})
					}
				}
			case "message_delta":
				if u, ok := obj["usage"].(map[string]any); ok {
					ot, _ := asInt(u["output_tokens"])
					usageMap = map[string]any{"completion_tokens": ot}
				}
			}
			return nil
		})
	} else {
		streamErr = IterSSE(asChatSSE(chosenResp.Body), func(_ string, data string) error {
			if data == "[DONE]" {
				return io.EOF
			}
			var chunk map[string]any
			if json.Unmarshal([]byte(data), &chunk) == nil {
				handleChunk(chunk)
			}
			return nil
		})
	}

	if streamErr != nil && streamErr != io.EOF {
		failed := responseSkeleton(responseID, gatewayModel, created, "failed", prevID)
		failed["error"] = map[string]any{"code": "server_error", "message": streamErr.Error()}
		emit("response.failed", map[string]any{"type": "response.failed", "response": failed})
		act.Record(ActivityEntry{
			Endpoint:       "/v1/responses",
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

	fullText := textBuf.String()
	emit("response.output_text.done", map[string]any{
		"type":          "response.output_text.done",
		"item_id":       msgID,
		"output_index":  0,
		"content_index": 0,
		"text":          fullText,
	})
	emit("response.content_part.done", map[string]any{
		"type":          "response.content_part.done",
		"item_id":       msgID,
		"output_index":  0,
		"content_index": 0,
		"part":          map[string]any{"type": "output_text", "text": fullText, "annotations": []any{}},
	})

	msgItem := map[string]any{
		"id":     msgID,
		"type":   "message",
		"status": "completed",
		"role":   "assistant",
		"content": []map[string]any{
			{"type": "output_text", "text": fullText, "annotations": []any{}},
		},
	}
	emit("response.output_item.done", map[string]any{
		"type":         "response.output_item.done",
		"output_index": 0,
		"item":         msgItem,
	})

	outputItems := []map[string]any{msgItem}
	toolIDs := make([]int, 0, len(tools))
	for id := range tools {
		toolIDs = append(toolIDs, id)
	}
	sort.Ints(toolIDs)
	for _, i := range toolIDs {
		st := tools[i]
		if st.callID == "" {
			st.callID = fmt.Sprintf("call_%d", i)
		}
		fcItem := map[string]any{
			"id":        st.itemID,
			"type":      "function_call",
			"status":    "completed",
			"call_id":   st.callID,
			"name":      st.name,
			"arguments": st.args.String(),
		}
		emit("response.function_call_arguments.done", map[string]any{
			"type":         "response.function_call_arguments.done",
			"item_id":      st.itemID,
			"output_index": st.outputIndex,
			"arguments":    st.args.String(),
		})
		emit("response.output_item.done", map[string]any{
			"type":         "response.output_item.done",
			"output_index": st.outputIndex,
			"item":         fcItem,
		})
		outputItems = append(outputItems, fcItem)
	}

	inTok, _ := asInt(usageMap["prompt_tokens"])
	outTok, _ := asInt(usageMap["completion_tokens"])
	completed := responseSkeleton(responseID, gatewayModel, created, "completed", prevID)
	if uc.responses != nil {
		asst := map[string]any{"role": "assistant", "content": fullText}
		if len(toolIDs) > 0 {
			var tcs []any
			for _, i := range toolIDs {
				st := tools[i]
				tcs = append(tcs, map[string]any{
					"id":   st.callID,
					"type": "function",
					"function": map[string]any{
						"name":      st.name,
						"arguments": st.args.String(),
					},
				})
			}
			asst["tool_calls"] = tcs
			if fullText == "" {
				asst["content"] = nil
			}
		}
		uc.responses.Save(responseID, chosenMessages, asst)
	}
	completed["output"] = outputItems
	completed["usage"] = map[string]any{
		"input_tokens":          inTok,
		"input_tokens_details":  map[string]any{},
		"output_tokens":         outTok,
		"output_tokens_details": map[string]any{},
		"total_tokens":          inTok + outTok,
	}
	if finishReason == "length" {
		completed["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	emit("response.completed", map[string]any{
		"type":     "response.completed",
		"response": completed,
	})
	act.Record(ActivityEntry{
		Endpoint:       "/v1/responses",
		RequestedModel: gatewayModel,
		ProviderName:   chosenTarget.ProviderName,
		UpstreamModel:  chosenTarget.Model,
		StatusCode:     http.StatusOK,
		LatencyMs:      time.Since(start).Milliseconds(),
		Stream:         true,
	})
}

func anthToOpenAIChatShape(anth map[string]any) map[string]any {
	var txt strings.Builder
	var tcs []map[string]any
	if blocks, ok := anth["content"].([]any); ok {
		for _, bRaw := range blocks {
			b, ok := bRaw.(map[string]any)
			if !ok {
				continue
			}
			switch b["type"] {
			case "text":
				if s, _ := b["text"].(string); s != "" {
					txt.WriteString(s)
				}
			case "tool_use":
				args, _ := json.Marshal(b["input"])
				tcs = append(tcs, map[string]any{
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
	usage, _ := anth["usage"].(map[string]any)
	inTok, _ := asInt(usage["input_tokens"])
	outTok, _ := asInt(usage["output_tokens"])
	return map[string]any{
		"choices": []map[string]any{{
			"message": map[string]any{
				"content":    txt.String(),
				"tool_calls": tcs,
			},
		}},
		"usage": map[string]any{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
		},
	}
}

func buildResponsesObjectFromChat(openAIResp map[string]any, responseID, msgID, gatewayModel string, created int64, previousID string) map[string]any {
	choices, _ := openAIResp["choices"].([]any)
	var choice map[string]any
	if len(choices) > 0 {
		choice, _ = choices[0].(map[string]any)
	}
	msg, _ := choice["message"].(map[string]any)
	txt := extractPlainText(msg["content"])

	output := []map[string]any{
		{
			"id":     msgID,
			"type":   "message",
			"status": "completed",
			"role":   "assistant",
			"content": []map[string]any{
				{"type": "output_text", "text": txt, "annotations": []any{}},
			},
		},
	}
	if tcs, ok := msg["tool_calls"].([]any); ok {
		for i, tcRaw := range tcs {
			tc, ok := tcRaw.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tc["function"].(map[string]any)
			id, _ := tc["id"].(string)
			if id == "" {
				id = fmt.Sprintf("call_%d", i)
			}
			name, _ := fn["name"].(string)
			args, _ := fn["arguments"].(string)
			output = append(output, map[string]any{
				"id":        fmt.Sprintf("fc_%s_%d", responseID, i),
				"type":      "function_call",
				"status":    "completed",
				"call_id":   id,
				"name":      name,
				"arguments": args,
			})
		}
	}

	usage, _ := openAIResp["usage"].(map[string]any)
	inTok, _ := asInt(usage["prompt_tokens"])
	outTok, _ := asInt(usage["completion_tokens"])
	resp := responseSkeleton(responseID, gatewayModel, created, "completed", previousID)
	resp["output"] = output
	resp["usage"] = map[string]any{
		"input_tokens":          inTok,
		"input_tokens_details":  map[string]any{},
		"output_tokens":         outTok,
		"output_tokens_details": map[string]any{},
		"total_tokens":          inTok + outTok,
	}
	return resp
}

func responseSkeleton(id, model string, created int64, status, previousID string) map[string]any {
	var prev any
	if previousID != "" {
		prev = previousID
	}
	return map[string]any{
		"id":                   id,
		"object":               "response",
		"created_at":           created,
		"status":               status,
		"model":                model,
		"output":               []any{},
		"error":                nil,
		"incomplete_details":   nil,
		"instructions":         nil,
		"max_output_tokens":    nil,
		"parallel_tool_calls":  true,
		"previous_response_id": prev,
		"reasoning":            nil,
		"store":                false,
		"temperature":          1.0,
		"text":                 map[string]any{"format": map[string]any{"type": "text"}},
		"tool_choice":          "auto",
		"tools":                []any{},
		"top_p":                1.0,
		"truncation":           "disabled",
		"usage": map[string]any{
			"input_tokens":          0,
			"input_tokens_details":  map[string]any{},
			"output_tokens":         0,
			"output_tokens_details": map[string]any{},
			"total_tokens":          0,
		},
	}
}
