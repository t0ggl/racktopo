package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/t0ggl/racktopo/internal/demo"
	"github.com/t0ggl/racktopo/internal/gear"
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

	for _, ep := range []string{"/api/session", "/api/topology", "/api/racks", "/api/devices/sw-core", "/api/devices/sw-core/ports", "/api/faceplates", "/api/gear", "/api/settings", "/api/ipam", "/api/sources", "/api/bmcs", "/api/assets", "/api/alerts"} {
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
		if ep == "/api/assets" {
			obj := v.(map[string]any)
			if _, ok := obj["items"].([]any); !ok {
				t.Fatalf("GET /api/assets missing array field %q", "items")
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

func TestDeviceFaceplateUpdate(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	h := newMux("v0.1.0", testAssets(), s, false)

	rec := doJSON(t, h, http.MethodPost, "/api/devices", map[string]any{
		"name": "sw-1", "kind": "switch", "ports": 24,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/devices status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	// Missing both manual and faceplate -> 400.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+created.ID, map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty body status = %d, want 400", rec.Code)
	}

	// Malformed faceplate -> 400.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+created.ID, map[string]any{"faceplate": "not-an-object"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid faceplate status = %d, want 400", rec.Code)
	}

	// Missing device -> 404.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/missing", map[string]any{"faceplate": map[string]any{"model": "crs326"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT missing device faceplate status = %d, want 404", rec.Code)
	}

	// Faceplate-only update.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+created.ID, map[string]any{
		"faceplate": map[string]any{
			"model":  "mikrotik/crs326",
			"parts":  map[string]any{"sfp1": "dac"},
			"layout": nil,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT faceplate-only status = %d body=%s", rec.Code, rec.Body.String())
	}
	var fpResp struct {
		ID        string         `json:"id"`
		Faceplate map[string]any `json:"faceplate"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &fpResp); err != nil {
		t.Fatalf("unmarshal faceplate response: %v", err)
	}
	if fpResp.ID != created.ID || fpResp.Faceplate["source"] != "override" || fpResp.Faceplate["gear"] != "mikrotik/crs326" {
		t.Fatalf("unexpected faceplate response: %#v", fpResp)
	}
	override, _ := fpResp.Faceplate["override"].(map[string]any)
	if override["device_id"] != created.ID || override["model"] != "mikrotik/crs326" {
		t.Fatalf("unexpected override: %#v", override)
	}

	// Combined manual + faceplate update.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+created.ID, map[string]any{
		"manual": map[string]any{"name": "core-sw", "model": "CRS326-24G"},
		"faceplate": map[string]any{
			"model":  "nb/mikrotik-crs326",
			"layout": map[string]any{"model": "CRS326", "height_u": 2, "groups": []any{}},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT manual+faceplate status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Verify both device and ports reflect the updates.
	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+created.ID, nil)
	var dev map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &dev)
	if dev["name"] != "core-sw" || dev["model"] != "CRS326-24G" {
		t.Fatalf("device after combined update = %#v", dev)
	}

	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+created.ID+"/ports", nil)
	var ports map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &ports)
	fp, _ := ports["faceplate"].(map[string]any)
	if fp["gear"] != "nb/mikrotik-crs326" || fp["height_u"] != float64(2) {
		t.Fatalf("ports faceplate after combined update = %#v", fp)
	}

	// Clear faceplate with null.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+created.ID, map[string]any{"faceplate": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT clear faceplate status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+created.ID+"/ports", nil)
	ports = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &ports)
	if ports["faceplate"] != nil {
		t.Fatalf("ports faceplate after clear = %#v, want nil", ports["faceplate"])
	}
}

func TestPortMapAndDeviceExports(t *testing.T) {
	s, err := store.OpenDemo(demo.Build())
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer func() { _ = s.Close() }()
	h := newMux("v0.1.0", testAssets(), s, true)

	// GET /api/portmap?format=csv
	rec := doJSON(t, h, http.MethodGet, "/api/portmap?format=csv", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/portmap?format=csv status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("portmap csv Content-Type = %q", ct)
	}
	rows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil || len(rows) < 2 {
		t.Fatalf("portmap csv parse failed: err=%v rows=%d", err, len(rows))
	}

	// Filtered by device.
	rec = doJSON(t, h, http.MethodGet, "/api/portmap?format=csv&device=sw-core", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/portmap?format=csv&device=sw-core status = %d", rec.Code)
	}
	filteredRows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil || len(filteredRows) < 2 || len(filteredRows) >= len(rows) {
		t.Fatalf("filtered portmap rows = %d, full = %d, err = %v", len(filteredRows), len(rows), err)
	}

	// GET /api/portmap?format=cables
	rec = doJSON(t, h, http.MethodGet, "/api/portmap?format=cables", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/portmap?format=cables status = %d body=%s", rec.Code, rec.Body.String())
	}
	cableRows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil || len(cableRows) != 7 { // 1 header + 6 demo cables
		t.Fatalf("cables csv rows = %d, want 7 (err=%v)", len(cableRows), err)
	}

	// GET /api/portmap?format=pdf
	rec = doJSON(t, h, http.MethodGet, "/api/portmap?format=pdf", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/portmap?format=pdf status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("portmap pdf Content-Type = %q", ct)
	}
	pdf := rec.Body.String()
	if !strings.HasPrefix(pdf, "%PDF-1.4\n") || !strings.HasSuffix(pdf, "%%EOF\n") {
		t.Fatalf("invalid PDF wrapper: start=%q end=%q", pdf[:min(16, len(pdf))], pdf[max(0, len(pdf)-16):])
	}

	// Error cases for /api/portmap
	rec = doJSON(t, h, http.MethodGet, "/api/portmap?format=xml", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/portmap?format=xml status = %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/portmap?format=csv&device=missing", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/portmap?device=missing status = %d, want 404", rec.Code)
	}

	// GET /api/devices.csv
	rec = doJSON(t, h, http.MethodGet, "/api/devices.csv", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices.csv status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("devices.csv Content-Type = %q", ct)
	}
	devRows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil || len(devRows) != 12 { // 1 header + 11 demo devices
		t.Fatalf("devices.csv rows = %d, want 12 (err=%v)", len(devRows), err)
	}

	// GET /api/devices.md
	rec = doJSON(t, h, http.MethodGet, "/api/devices.md", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices.md status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("devices.md Content-Type = %q", ct)
	}
	md := rec.Body.String()
	if !strings.Contains(md, "| Name | Kind |") || !strings.Contains(md, "crs326-core") {
		t.Fatalf("unexpected devices.md content: %q", md[:min(200, len(md))])
	}

	// Unsupported extension -> 404
	rec = doJSON(t, h, http.MethodGet, "/api/devices.xml", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/devices.xml status = %d, want 404", rec.Code)
	}
}

func TestBMCEndpointsAndHydration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	h := newMux("v0.1.0", testAssets(), s, false)

	// Empty list returns {"bmcs": []}.
	rec := doJSON(t, h, http.MethodGet, "/api/bmcs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bmcs status = %d", rec.Code)
	}
	var listResp struct {
		BMCs []map[string]any `json:"bmcs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal GET /api/bmcs: %v", err)
	}
	if listResp.BMCs == nil || len(listResp.BMCs) != 0 {
		t.Fatalf("initial bmcs = %#v, want empty non-nil slice", listResp.BMCs)
	}

	// Create host device, controller device, and rack item.
	create := func(path string, body map[string]any) map[string]any {
		t.Helper()
		r := doJSON(t, h, http.MethodPost, path, body)
		if r.Code != http.StatusCreated {
			t.Fatalf("POST %s status = %d body=%s", path, r.Code, r.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal POST %s: %v", path, err)
		}
		return out
	}

	hostID := create("/api/devices", map[string]any{"name": "pve-01", "kind": "server", "vendor": "Dell Inc."})["id"].(string)
	ctlID := create("/api/devices", map[string]any{"name": "idrac-01", "kind": "client", "vendor": "Dell", "mgmt_ip": "10.0.0.50"})["id"].(string)
	rackID := int64(create("/api/racks", map[string]any{"name": "Main", "units": 42, "width": 19})["id"].(float64))
	itemID := int64(create("/api/rack-items", map[string]any{
		"rack_id": rackID, "kind": "server", "label": "off-srv", "preset": "dl380", "position": 10, "height": 2, "side": "front",
	})["id"].(float64))

	// Error cases: 400.
	for _, tc := range []struct {
		name   string
		device string
		body   any
	}{
		{"empty body", ctlID, map[string]any{}},
		{"both fields", ctlID, map[string]any{"host_device_id": hostID, "host_item_id": itemID}},
		{"zero item id", ctlID, map[string]any{"host_item_id": 0}},
		{"self link", hostID, map[string]any{"host_device_id": hostID}},
	} {
		rec = doJSON(t, h, http.MethodPut, "/api/bmcs/"+tc.device, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: PUT /api/bmcs status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Error cases: 404.
	rec = doJSON(t, h, http.MethodPut, "/api/bmcs/missing", map[string]any{"host_device_id": hostID})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT missing ctl status = %d, want 404", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPut, "/api/bmcs/"+ctlID, map[string]any{"host_device_id": "missing"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT missing host status = %d, want 404", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPut, "/api/bmcs/"+ctlID, map[string]any{"host_item_id": 9999})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT missing item status = %d, want 404", rec.Code)
	}
	rec = doJSON(t, h, http.MethodDelete, "/api/bmcs/"+ctlID, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE unlinked ctl status = %d, want 404", rec.Code)
	}

	// Link controller to host device.
	rec = doJSON(t, h, http.MethodPut, "/api/bmcs/"+ctlID, map[string]any{"host_device_id": hostID})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/bmcs device link status = %d body=%s", rec.Code, rec.Body.String())
	}
	var putResp struct {
		DeviceID string `json:"device_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &putResp)
	if putResp.DeviceID != ctlID {
		t.Fatalf("PUT response device_id = %q, want %q", putResp.DeviceID, ctlID)
	}

	// Check GET /api/bmcs.
	rec = doJSON(t, h, http.MethodGet, "/api/bmcs", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.BMCs) != 1 || listResp.BMCs[0]["device_id"] != ctlID || listResp.BMCs[0]["host_device_id"] != hostID {
		t.Fatalf("GET /api/bmcs = %#v", listResp.BMCs)
	}

	// Check GET /api/devices/{id} and GET /api/topology include bmc and bmc_of.
	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+hostID, nil)
	var hostDev map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &hostDev)
	bmcRef, ok := hostDev["bmc"].(map[string]any)
	if !ok || bmcRef["device_id"] != ctlID || bmcRef["name"] != "idrac-01" || bmcRef["mgmt_ip"] != "10.0.0.50" || bmcRef["status"] != "up" {
		t.Fatalf("host device bmc = %#v", hostDev["bmc"])
	}

	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+ctlID, nil)
	var ctlDev map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &ctlDev)
	bmcOf, ok := ctlDev["bmc_of"].(map[string]any)
	if !ok || bmcOf["device_id"] != hostID || bmcOf["name"] != "pve-01" || bmcOf["vendor"] != "Dell Inc." {
		t.Fatalf("ctl device bmc_of = %#v", ctlDev["bmc_of"])
	}

	rec = doJSON(t, h, http.MethodGet, "/api/topology", nil)
	var topo struct {
		Nodes []map[string]any `json:"nodes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &topo)
	var foundHost, foundCtl bool
	for _, n := range topo.Nodes {
		if n["id"] == hostID && n["bmc"] != nil {
			foundHost = true
		}
		if n["id"] == ctlID && n["bmc_of"] != nil {
			foundCtl = true
		}
	}
	if !foundHost || !foundCtl {
		t.Fatalf("topology missing hydrated fields: foundHost=%v foundCtl=%v", foundHost, foundCtl)
	}

	// Re-link controller to rack item.
	rec = doJSON(t, h, http.MethodPut, "/api/bmcs/"+ctlID, map[string]any{"host_item_id": itemID})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/bmcs item link status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+hostID, nil)
	hostDev = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &hostDev)
	if hostDev["bmc"] != nil {
		t.Fatalf("old host still has bmc after re-link: %#v", hostDev["bmc"])
	}
	rec = doJSON(t, h, http.MethodGet, "/api/devices/"+ctlID, nil)
	ctlDev = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &ctlDev)
	bmcOf, ok = ctlDev["bmc_of"].(map[string]any)
	if !ok || int64(bmcOf["item_id"].(float64)) != itemID || bmcOf["name"] != "off-srv" || bmcOf["item_kind"] != "server" {
		t.Fatalf("ctl device bmc_of after re-link = %#v", ctlDev["bmc_of"])
	}

	// Clear link via DELETE without deleting either device.
	rec = doJSON(t, h, http.MethodDelete, "/api/bmcs/"+ctlID, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/bmcs status = %d, want 204", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/bmcs", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.BMCs) != 0 {
		t.Fatalf("bmcs after DELETE = %#v, want empty", listResp.BMCs)
	}
	if r := doJSON(t, h, http.MethodGet, "/api/devices/"+hostID, nil); r.Code != http.StatusOK {
		t.Fatalf("host missing after DELETE /api/bmcs: status=%d", r.Code)
	}
	if r := doJSON(t, h, http.MethodGet, "/api/devices/"+ctlID, nil); r.Code != http.StatusOK {
		t.Fatalf("ctl missing after DELETE /api/bmcs: status=%d", r.Code)
	}
}

func TestAssetsEndpoints(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	h := newMux("v0.1.0", testAssets(), s, false)

	// Empty report returns {"items": [], ...}.
	rec := doJSON(t, h, http.MethodGet, "/api/assets", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/assets status = %d", rec.Code)
	}
	var report struct {
		Items              []map[string]any `json:"items"`
		WarrantyWindowDays int              `json:"warranty_window_days"`
		Currency           string           `json:"currency"`
		Today              string           `json:"today"`
		Counts             map[string]any   `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal GET /api/assets: %v", err)
	}
	if report.Items == nil || len(report.Items) != 0 {
		t.Fatalf("initial items = %#v, want empty non-nil slice", report.Items)
	}
	if report.WarrantyWindowDays != 90 || report.Currency != "USD" || report.Today == "" {
		t.Fatalf("unexpected report metadata: %+v", report)
	}

	// Create two devices.
	createDev := func(name string) string {
		t.Helper()
		r := doJSON(t, h, http.MethodPost, "/api/devices", map[string]any{"name": name, "kind": "switch"})
		if r.Code != http.StatusCreated {
			t.Fatalf("POST /api/devices status = %d body=%s", r.Code, r.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(r.Body.Bytes(), &out)
		return out["id"].(string)
	}
	devA := createDev("sw-a")
	devB := createDev("sw-b")

	// Error cases.
	rec = doJSON(t, h, http.MethodPut, "/api/assets", map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/assets missing device_id status = %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPut, "/api/assets/"+devA, map[string]any{"device_id": devB})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/assets/{device} mismatched body status = %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPut, "/api/assets/missing", map[string]any{"warranty_until": "2028-01-01"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT /api/assets/missing status = %d, want 404", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPut, "/api/assets/"+devA, map[string]any{"warranty_until": "not-a-date"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid date status = %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, http.MethodDelete, "/api/assets/"+devA, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing asset status = %d, want 404", rec.Code)
	}

	today := time.Now().UTC()
	future := today.AddDate(0, 0, 200).Format("2006-01-02")
	past := today.AddDate(0, 0, -5).Format("2006-01-02")

	// Upsert via PUT /api/assets.
	rec = doJSON(t, h, http.MethodPut, "/api/assets", map[string]any{
		"device_id":      devA,
		"vendor":         "MikroTik",
		"warranty_until": future,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/assets status = %d body=%s", rec.Code, rec.Body.String())
	}
	var saved map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved["device_id"] != devA || saved["warranty"] != "ok" {
		t.Fatalf("unexpected PUT /api/assets response: %#v", saved)
	}

	// Upsert via PUT /api/assets/{device}.
	rec = doJSON(t, h, http.MethodPut, "/api/assets/"+devB, map[string]any{
		"warranty_until": past,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/assets/{device} status = %d body=%s", rec.Code, rec.Body.String())
	}
	saved = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved["device_id"] != devB || saved["warranty"] != "ended" {
		t.Fatalf("unexpected PUT /api/assets/{device} response: %#v", saved)
	}

	// Verify GET /api/assets returns both with expected warranty states and counts.
	rec = doJSON(t, h, http.MethodGet, "/api/assets", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/assets status = %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &report)
	if len(report.Items) != 2 {
		t.Fatalf("GET /api/assets items = %d, want 2", len(report.Items))
	}
	if report.Counts["warranty_active"] != float64(1) || report.Counts["warranty_ended"] != float64(1) {
		t.Fatalf("unexpected counts = %#v", report.Counts)
	}

	// Delete one asset.
	rec = doJSON(t, h, http.MethodDelete, "/api/assets/"+devB, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/assets/{device} status = %d, want 204", rec.Code)
	}
}

func TestGearCatalogAndCustomGearAPI(t *testing.T) {
	// Mock NetBox REST server.
	nb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/dcim/device-types/":
			if slug := r.URL.Query().Get("slug"); slug != "" {
				if slug == "usw-pro-24" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"results": []map[string]any{{
							"id":                       42,
							"slug":                     "usw-pro-24",
							"model":                    "USW-Pro-24",
							"part_number":              "USW-Pro-24",
							"u_height":                 1,
							"interface_template_count": 26,
							"manufacturer":             map[string]any{"name": "Ubiquiti", "slug": "ubiquiti"},
						}},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
				return
			}
			if r.URL.Query().Get("q") == "fail" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{
					"id":                       42,
					"slug":                     "usw-pro-24",
					"model":                    "USW-Pro-24",
					"part_number":              "USW-Pro-24",
					"u_height":                 1,
					"interface_template_count": 26,
					"manufacturer":             map[string]any{"name": "Ubiquiti", "slug": "ubiquiti"},
				}},
			})
		case "/api/dcim/interface-templates/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"name": "eth0", "type": map[string]any{"value": "1000base-t"}},
					{"name": "eth1", "type": map[string]any{"value": "1000base-t"}},
					{"name": "sfp0", "type": map[string]any{"value": "10gbase-x-sfpp"}},
					{"name": "mgmt0", "mgmt_only": true, "type": map[string]any{"value": "1000base-t"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer nb.Close()

	dbPath := filepath.Join(t.TempDir(), "racktopo.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	h := newMuxWithCatalog("v0.1.0", testAssets(), s, false, &gear.CatalogClient{
		BaseURL:    nb.URL,
		HTTPClient: nb.Client(),
	})

	// Empty GET /api/gear returns non-nil gear and parts arrays.
	rec := doJSON(t, h, http.MethodGet, "/api/gear", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/gear status = %d", rec.Code)
	}
	var listResp struct {
		Gear  []gear.Gear     `json:"gear"`
		Parts []gear.GearPart `json:"parts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("GET /api/gear unmarshal: %v", err)
	}
	if listResp.Gear == nil || len(listResp.Gear) != 0 || listResp.Parts == nil {
		t.Fatalf("GET /api/gear = %+v, want empty non-nil arrays", listResp)
	}

	// POST /api/gear/preview builds socket layout without requiring brand/model.
	rec = doJSON(t, h, http.MethodPost, "/api/gear/preview", map[string]any{
		"kind": "switch", "mount": "rack19", "u": 1,
		"front": map[string]any{
			"checked": true,
			"groups": []map[string]any{
				{"type": "rj45", "speed": "1G", "count": 4},
				{"type": "sfp+", "speed": "10G", "count": 2, "break": true},
			},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/gear/preview status = %d body=%s", rec.Code, rec.Body.String())
	}
	var preview gear.Gear
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("preview unmarshal: %v", err)
	}
	if preview.Faces.Front == nil || len(preview.Faces.Front.Lines) != 2 {
		t.Fatalf("preview lines = %+v, want 2 lines", preview.Faces.Front)
	}

	// Invalid preview input returns 400.
	rec = doJSON(t, h, http.MethodPost, "/api/gear/preview", map[string]any{
		"kind": "switch", "mount": "rack19", "u": 1,
		"front": map[string]any{"checked": true, "groups": []map[string]any{{"type": "rj45", "count": 999}}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/gear/preview invalid count status = %d, want 400", rec.Code)
	}

	// PUT /api/gear/my/{slug} validates and persists.
	rec = doJSON(t, h, http.MethodPut, "/api/gear/my/BAD!", map[string]any{"brand": "Acme", "model": "X", "mount": "rack19", "u": 1})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/gear/my/BAD! status = %d, want 400", rec.Code)
	}

	rec = doJSON(t, h, http.MethodPut, "/api/gear/my/acme-patch-12", map[string]any{
		"brand": "Acme", "model": "Patch 12", "kind": "patch", "category": "cabling", "mount": "rack19", "u": 1,
		"front": map[string]any{"checked": true, "groups": []map[string]any{{"type": "rj45", "count": 12}}},
		"rear":  map[string]any{"checked": true, "groups": []map[string]any{{"type": "rj45", "count": 12}}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/gear/my/acme-patch-12 status = %d body=%s", rec.Code, rec.Body.String())
	}
	var saved gear.Gear
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.ID != "my/acme-patch-12" || !saved.Own || saved.Faces.Rear != nil {
		t.Fatalf("unexpected saved patch panel: %+v", saved)
	}

	// GET /api/gear now includes the saved item.
	rec = doJSON(t, h, http.MethodGet, "/api/gear", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Gear) != 1 || listResp.Gear[0].ID != "my/acme-patch-12" {
		t.Fatalf("GET /api/gear after save = %+v", listResp.Gear)
	}

	// GET /api/gear/copy works for custom gear, NetBox gear, missing id, and unknown id.
	rec = doJSON(t, h, http.MethodGet, "/api/gear/copy", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/gear/copy missing id status = %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/gear/copy?id=my/acme-patch-12", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/gear/copy?id=my/acme-patch-12 status = %d body=%s", rec.Code, rec.Body.String())
	}
	var copied gear.GearCopy
	_ = json.Unmarshal(rec.Body.Bytes(), &copied)
	if copied.Front == nil || len(copied.Front.Groups) != 1 || copied.Front.Groups[0].Role != "patch" {
		t.Fatalf("unexpected copied custom gear: %+v", copied)
	}

	rec = doJSON(t, h, http.MethodGet, "/api/gear/copy?id=nb/usw-pro-24", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/gear/copy?id=nb/usw-pro-24 status = %d body=%s", rec.Code, rec.Body.String())
	}
	copied = gear.GearCopy{}
	_ = json.Unmarshal(rec.Body.Bytes(), &copied)
	if copied.NetBox != "usw-pro-24" || copied.Front == nil || copied.Rear == nil {
		t.Fatalf("unexpected copied NetBox gear: %+v", copied)
	}

	// GET /api/catalog/search returns results and propagates upstream errors as 502.
	rec = doJSON(t, h, http.MethodGet, "/api/catalog/search?q=usw&vendor=ubiquiti", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/catalog/search status = %d body=%s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Types []gear.CatalogEntry `json:"types"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &searchResp)
	if len(searchResp.Types) != 1 || searchResp.Types[0].Slug != "usw-pro-24" || searchResp.Types[0].Ports != 26 {
		t.Fatalf("unexpected catalog search response: %+v", searchResp)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/catalog/search?q=fail", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("GET /api/catalog/search upstream failure status = %d, want 502", rec.Code)
	}

	// GET /api/gear/nb/{slug} returns Gear DTO, 404 for unknown, 400 for invalid slug.
	rec = doJSON(t, h, http.MethodGet, "/api/gear/nb/usw-pro-24", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/gear/nb/usw-pro-24 status = %d body=%s", rec.Code, rec.Body.String())
	}
	var nbGear gear.Gear
	_ = json.Unmarshal(rec.Body.Bytes(), &nbGear)
	if nbGear.ID != "nb/usw-pro-24" || nbGear.Brand != "Ubiquiti" || nbGear.Faces.Front == nil {
		t.Fatalf("unexpected NetBox gear: %+v", nbGear)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/gear/nb/missing-model", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/gear/nb/missing-model status = %d, want 404", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/gear/nb/INVALID!", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/gear/nb/INVALID! status = %d, want 400", rec.Code)
	}

	// DELETE /api/gear/my/{slug} returns 204 then 404.
	rec = doJSON(t, h, http.MethodDelete, "/api/gear/my/acme-patch-12", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/gear/my/acme-patch-12 status = %d, want 204", rec.Code)
	}
	rec = doJSON(t, h, http.MethodDelete, "/api/gear/my/acme-patch-12", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE /api/gear/my/acme-patch-12 again status = %d, want 404", rec.Code)
	}
}
