package proxy

import (
	"encoding/json"
	"sync"
)

// responseMemory keeps recent /v1/responses turns so a later call can pass
// previous_response_id and still send the earlier text and images upstream.
type responseMemory struct {
	mu    sync.Mutex
	max   int
	order []string
	items map[string][]map[string]any
}

func newResponseMemory(max int) *responseMemory {
	if max < 1 {
		max = 1
	}
	return &responseMemory{
		max:   max,
		items: map[string][]map[string]any{},
	}
}

func (m *responseMemory) Get(id string) ([]map[string]any, bool) {
	if m == nil || id == "" {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	msgs, ok := m.items[id]
	if !ok {
		return nil, false
	}
	return cloneMessages(msgs), true
}

func (m *responseMemory) Save(id string, messages []map[string]any, assistant map[string]any) {
	if m == nil || id == "" {
		return
	}
	hist := cloneMessages(messages)
	if assistant != nil {
		raw, err := json.Marshal(assistant)
		if err == nil {
			var cp map[string]any
			if json.Unmarshal(raw, &cp) == nil {
				hist = append(hist, cp)
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.items[id]; !exists {
		m.order = append(m.order, id)
	}
	m.items[id] = hist
	for len(m.order) > m.max {
		drop := m.order[0]
		m.order = m.order[1:]
		delete(m.items, drop)
	}
}

func cloneMessages(in []map[string]any) []map[string]any {
	if in == nil {
		return nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out []map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return in
	}
	return out
}
