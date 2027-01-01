package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/t0ggl/racktopo/internal/demo"
	"github.com/t0ggl/racktopo/internal/store"
)

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>RackTopo</title>")},
	}
}

func doJSON(t *testing.T, h http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode %s %s: %v", method, target, err)
		}
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzAndVersion(t *testing.T) {
	s, err := store.OpenDemo(demo.Build())
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer func() { _ = s.Close() }()
	h := newMux("v0.1.0", testAssets(), s, true)

	rec := doJSON(t, h, http.MethodGet, "/healthz", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}

	rec = doJSON(t, h, http.MethodGet, "/version", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "v0.1.0\n" {
		t.Fatalf("GET /version = %d %q, want 200 \"v0.1.0\\n\"", rec.Code, rec.Body.String())
	}
}

func TestDemoAPIEndpoints(t *testing.T) {
	s, err := store.OpenDemo(demo.Build())
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer func() { _ = s.Close() }()
	h := newMux("v0.1.0", testAssets(), s, true)

	for _, ep := range []string{"/api/session", "/api/topology", "/api/racks", "/api/devices/sw-core", "/api/devices/sw-core/ports", "/api/faceplates", "/api/gear", "/api/settings", "/api/ipam", "/api/sources", "/api/bmcs", "/api/alerts"} {
		rec := doJSON(t, h, http.MethodGet, ep, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", ep, rec.Code)
		}
		var v any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatalf("GET %s invalid JSON: %v", ep, err)
		}
		if ep == "/api/ipam" {
			obj := v.(map[string]any)
			for _, field := range []string{"subnets", "outside", "conflicts", "vlans", "switches"} {
				if _, ok := obj[field].([]any); !ok {
					t.Fatalf("GET /api/ipam missing array field %q", field)
				}
			}
		}
		if ep == "/api/alerts" {
			obj := v.(map[string]any)
			for _, field := range []string{"incidents", "targets", "tests", "rules"} {
				if _, ok := obj[field].([]any); !ok {
					t.Fatalf("GET /api/alerts missing array field %q", field)
				}
			}
		}
		if ep == "/api/sources" {
			obj := v.(map[string]any)
			for _, field := range []string{"sources", "kinds", "categories"} {
				if _, ok := obj[field].([]any); !ok {
					t.Fatalf("GET /api/sources missing array field %q", field)
				}
			}
		}
		if ep == "/api/bmcs" {
			obj := v.(map[string]any)
			if _, ok := obj["bmcs"].([]any); !ok {
				t.Fatalf("GET /api/bmcs missing array field %q", "bmcs")
			}
		}
	}

	rec := doJSON(t, h, http.MethodGet, "/api/devices/missing", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/devices/missing status = %d, want 404", rec.Code)
	}

	rec = doJSON(t, h, http.MethodGet, "/api/session", nil)
	var sess map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	if sess["demo"] != true {
		t.Fatalf("demo session demo=%v, want true", sess["demo"])
	}
}

func TestSQLiteCRUDAndRestartPersistence(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")

	s1, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	h1 := newMux("v0.1.0", testAssets(), s1, false)

	// Verify demo=false when backed by persistent SQLite.
	rec := doJSON(t, h1, http.MethodGet, "/api/session", nil)
	var sess map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	if sess["demo"] != false {
		t.Fatalf("persistent session demo=%v, want false", sess["demo"])
	}

	// Create a device and move it on the map.
	rec = doJSON(t, h1, http.MethodPost, "/api/devices", map[string]any{
		"name": "gw-1", "kind": "router", "ports": 4,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/devices status = %d body=%s", rec.Code, rec.Body.String())
	}
	var devResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &devResp)

	rec = doJSON(t, h1, http.MethodPut, "/api/layout", map[string]any{
		"positions": []map[string]any{{"device_id": devResp.ID, "x": 300, "y": 150}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/layout status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Create a rack, mount an item, add a cable, and update settings.
	rec = doJSON(t, h1, http.MethodPost, "/api/racks", map[string]any{
		"name": "Main", "units": 24, "width": 19,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/racks status = %d body=%s", rec.Code, rec.Body.String())
	}
	var rackResp struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rackResp)

	rec = doJSON(t, h1, http.MethodPost, "/api/rack-items", map[string]any{
		"rack_id": rackResp.ID, "kind": "router", "device_id": devResp.ID, "label": "gw-1", "position": 20, "height": 1, "side": "front",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/rack-items status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h1, http.MethodPut, "/api/settings", map[string]any{"default_page": "racks"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT /api/settings status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = s1.Close()

	// Reopen server on the same SQLite DB and verify state survived.
	s2, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = s2.Close() }()
	h2 := newMux("v0.1.0", testAssets(), s2, false)

	rec = doJSON(t, h2, http.MethodGet, "/api/devices/"+devResp.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET persisted device status = %d", rec.Code)
	}
	var dev map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &dev)
	pos, _ := dev["position"].(map[string]any)
	if pos["x"] != float64(300) || pos["y"] != float64(150) {
		t.Fatalf("persisted position = %v, want (300, 150)", pos)
	}

	rec = doJSON(t, h2, http.MethodGet, "/api/racks", nil)
	var racksDTO struct {
		Racks []struct {
			Name  string           `json:"name"`
			Items []map[string]any `json:"items"`
		} `json:"racks"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &racksDTO)
	if len(racksDTO.Racks) != 1 || racksDTO.Racks[0].Name != "Main" || len(racksDTO.Racks[0].Items) != 1 {
		t.Fatalf("persisted racks = %+v, want 1 rack named Main with 1 item", racksDTO.Racks)
	}

	rec = doJSON(t, h2, http.MethodGet, "/api/settings", nil)
	var cfg map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if cfg["default_page"] != "racks" {
		t.Fatalf("persisted settings default_page = %v, want racks", cfg["default_page"])
	}
}
