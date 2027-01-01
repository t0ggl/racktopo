package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func testHandler() http.Handler {
	assets := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>RackTopo</title>")},
	}
	return newMux("v0.1.0", assets)
}

func TestHealthzAndVersion(t *testing.T) {
	h := testHandler()

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/version", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "v0.1.0\n" {
		t.Fatalf("GET /version = %d %q, want 200 \"v0.1.0\\n\"", rec.Code, rec.Body.String())
	}
}

func TestAPIEndpoints(t *testing.T) {
	h := testHandler()

	for _, ep := range []string{"/api/session", "/api/topology", "/api/racks", "/api/devices/sw-core", "/api/devices/sw-core/ports", "/api/faceplates", "/api/gear", "/api/ipam"} {
		req := httptest.NewRequest(http.MethodGet, ep, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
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
	}

	req := httptest.NewRequest(http.MethodGet, "/api/devices/missing", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/devices/missing status = %d, want 404", rec.Code)
	}
}
