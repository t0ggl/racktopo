package main

import (
	"encoding/json"
	"sync"
	"time"
)

const streamClientBuf = 16

type streamMessage struct {
	Event string
	Data  []byte
}

type cycleEvent struct {
	Started  string `json:"started"`
	TookMS   int64  `json:"took_ms"`
	Devices  int    `json:"devices"`
	Links    int    `json:"links"`
	Events   int    `json:"events"`
	Resource string `json:"resource,omitempty"`
	Action   string `json:"action,omitempty"`
}

// streamHub is a thread-safe in-process pub/sub hub for SSE clients.
// Broadcasts are non-blocking so slow clients never stall API handlers.
type streamHub struct {
	mu      sync.RWMutex
	clients map[chan streamMessage]struct{}
}

func newStreamHub() *streamHub {
	return &streamHub{
		clients: make(map[chan streamMessage]struct{}),
	}
}

func (h *streamHub) subscribe() (<-chan streamMessage, func()) {
	ch := make(chan streamMessage, streamClientBuf)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.clients[ch]; ok {
				delete(h.clients, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
}

func (h *streamHub) broadcast(event string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	msg := streamMessage{Event: event, Data: data}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
			// Drop for slow clients so API mutations never block.
		}
	}
}

func (h *streamHub) notify(resource, action string) {
	h.broadcast("cycle", cycleEvent{
		Started:  time.Now().UTC().Format(time.RFC3339Nano),
		TookMS:   0,
		Devices:  0,
		Links:    0,
		Events:   1,
		Resource: resource,
		Action:   action,
	})
}

func (h *streamHub) clientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}
