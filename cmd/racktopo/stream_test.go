package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/t0ggl/racktopo/internal/gear"
	"github.com/t0ggl/racktopo/internal/store"
)

type sseFrame struct {
	Event string
	Data  string
}

func readSSE(t *testing.T, r *bufio.Reader, ch chan<- sseFrame) {
	t.Helper()
	var ev string
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			close(ch)
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if ev != "" || data.Len() > 0 {
				ch <- sseFrame{Event: ev, Data: data.String()}
				ev = ""
				data.Reset()
			}
		case strings.HasPrefix(line, "event:"):
			ev = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
}

func openSSEClient(t *testing.T, url string) (<-chan sseFrame, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/stream", nil)
	if err != nil {
		cancel()
		t.Fatalf("new SSE request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("GET /api/stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("GET /api/stream status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("GET /api/stream Content-Type = %q, want text/event-stream", ct)
	}

	ch := make(chan sseFrame, 64)
	go func() {
		defer func() { _ = resp.Body.Close() }()
		readSSE(t, bufio.NewReader(resp.Body), ch)
	}()

	hello := waitSSE(t, ch, 2*time.Second)
	if hello.Event != "hello" {
		cancel()
		t.Fatalf("first SSE event = %q, want hello", hello.Event)
	}
	return ch, cancel
}

func waitSSE(t *testing.T, ch <-chan sseFrame, timeout time.Duration) sseFrame {
	t.Helper()
	select {
	case frame, ok := <-ch:
		if !ok {
			t.Fatal("SSE stream closed unexpectedly")
		}
		return frame
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for SSE event", timeout)
		return sseFrame{}
	}
}

func waitCycleEvent(t *testing.T, ch <-chan sseFrame, wantResource, wantAction string) cycleEvent {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case frame, ok := <-ch:
			if !ok {
				t.Fatalf("SSE stream closed while waiting for %s/%s", wantResource, wantAction)
			}
			if frame.Event != "cycle" {
				continue
			}
			var ev cycleEvent
			if err := json.Unmarshal([]byte(frame.Data), &ev); err != nil {
				t.Fatalf("unmarshal cycle payload %q: %v", frame.Data, err)
			}
			if ev.Started == "" || ev.Events <= 0 {
				t.Fatalf("invalid cycle event payload: %+v", ev)
			}
			if ev.Resource == wantResource && ev.Action == wantAction {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for cycle event %s/%s", wantResource, wantAction)
			return cycleEvent{}
		}
	}
}

func postJSON(t *testing.T, client *http.Client, method, url string, body any) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode %s %s: %v", method, url, err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

func TestStreamHubNonBlockingAndCleanup(t *testing.T) {
	hub := newStreamHub()

	// Slow subscriber that never drains its channel.
	_, unsubSlow := hub.subscribe()
	// Fast subscriber.
	fastCh, unsubFast := hub.subscribe()
	if got := hub.clientCount(); got != 2 {
		t.Fatalf("clientCount = %d, want 2", got)
	}

	// Broadcasting far more messages than the buffer must never block.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < streamClientBuf*4; i++ {
			hub.notify("devices", "update")
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("broadcast blocked on slow client")
	}

	// Fast client receives buffered messages.
	received := 0
	for len(fastCh) > 0 {
		<-fastCh
		received++
	}
	if received == 0 {
		t.Fatal("expected fast client to receive at least one event")
	}

	// Unsubscribe is idempotent and cleans up all clients.
	unsubSlow()
	unsubSlow()
	unsubFast()
	if got := hub.clientCount(); got != 0 {
		t.Fatalf("clientCount after unsub = %d, want 0", got)
	}
}

func TestStreamBroadcastsMutationsToMultipleClients(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "racktopo.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	hub := newStreamHub()
	ts := httptest.NewServer(newMuxWithHub("v0.8.0", testAssets(), s, false, &gear.CatalogClient{}, hub))
	defer ts.Close()

	ch1, cancel1 := openSSEClient(t, ts.URL)
	defer cancel1()
	ch2, cancel2 := openSSEClient(t, ts.URL)
	defer cancel2()

	// Wait briefly until both subscribers are registered.
	deadline := time.Now().Add(time.Second)
	for hub.clientCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := hub.clientCount(); got != 2 {
		t.Fatalf("clientCount = %d, want 2", got)
	}

	// Create two devices via store then mutate via HTTP endpoints.
	devA, err := s.AddDevice(store.Map{"name": "sw-a", "kind": "switch"})
	if err != nil {
		t.Fatalf("AddDevice A: %v", err)
	}
	devB, err := s.AddDevice(store.Map{"name": "srv-b", "kind": "server"})
	if err != nil {
		t.Fatalf("AddDevice B: %v", err)
	}

	assertBoth := func(resource, action string) {
		t.Helper()
		waitCycleEvent(t, ch1, resource, action)
		waitCycleEvent(t, ch2, resource, action)
	}

	// Failed mutation must not broadcast.
	if code := postJSON(t, ts.Client(), http.MethodDelete, ts.URL+"/api/devices/nonexistent", nil); code != http.StatusNotFound {
		t.Fatalf("DELETE nonexistent status = %d, want 404", code)
	}

	// Trigger representative mutations across all covered resources.
	if code := postJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/devices", store.Map{"name": "ap-1", "kind": "ap"}); code != http.StatusCreated {
		t.Fatalf("POST /api/devices status = %d", code)
	}
	assertBoth("devices", "create")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/devices/"+devA, map[string]any{
		"faceplate": map[string]any{"height_u": 1, "ports": []any{}},
	}); code != http.StatusOK {
		t.Fatalf("PUT /api/devices/{id} faceplate status = %d", code)
	}
	assertBoth("faceplates", "update")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/layout", map[string]any{
		"positions": []map[string]any{{"device_id": devA, "x": 100, "y": 200}},
	}); code != http.StatusOK {
		t.Fatalf("PUT /api/layout status = %d", code)
	}
	assertBoth("layout", "update")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/wifi-groups/"+devA, map[string]any{"mode": "ring"}); code != http.StatusOK {
		t.Fatalf("PUT /api/wifi-groups status = %d", code)
	}
	assertBoth("wifi_groups", "update")

	if code := postJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/links", map[string]any{
		"a": map[string]any{"device_id": devA, "interface": "eth0"},
		"b": map[string]any{"device_id": devB, "interface": "eth0"},
	}); code != http.StatusCreated {
		t.Fatalf("POST /api/links status = %d", code)
	}
	assertBoth("links", "create")

	if code := postJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/racks", map[string]any{"name": "Main", "units": 42, "width": 19}); code != http.StatusCreated {
		t.Fatalf("POST /api/racks status = %d", code)
	}
	assertBoth("racks", "create")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/bmcs/"+devA, map[string]any{"host_device_id": devB}); code != http.StatusOK {
		t.Fatalf("PUT /api/bmcs status = %d", code)
	}
	assertBoth("bmcs", "update")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/assets/"+devA, map[string]any{"notes": "core switch"}); code != http.StatusOK {
		t.Fatalf("PUT /api/assets status = %d", code)
	}
	assertBoth("assets", "update")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/gear/my/test-sw", map[string]any{
		"brand": "Acme", "model": "Test Switch", "kind": "switch", "category": "network", "mount": "rack19", "u": 1,
		"front": map[string]any{"checked": true, "groups": []map[string]any{{"type": "rj45", "count": 4}}},
	}); code != http.StatusOK {
		t.Fatalf("PUT /api/gear/my/{slug} status = %d", code)
	}
	assertBoth("gear", "update")

	if code := postJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/settings", map[string]any{"theme": "dark"}); code != http.StatusNoContent {
		t.Fatalf("PUT /api/settings status = %d", code)
	}
	assertBoth("settings", "update")

	// Verify clean disconnect removes both clients from the hub.
	cancel1()
	cancel2()
	deadline = time.Now().Add(2 * time.Second)
	for hub.clientCount() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := hub.clientCount(); got != 0 {
		t.Fatalf("clientCount after disconnect = %d, want 0", got)
	}
}
