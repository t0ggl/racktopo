package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/t0ggl/racktopo/internal/demo"
	"github.com/t0ggl/racktopo/internal/gear"
	"github.com/t0ggl/racktopo/internal/store"
	"github.com/t0ggl/racktopo/web"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if errors.Is(err, store.ErrInvalid) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func parseID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func newMux(version string, assets fs.FS, s *store.Store, demoMode bool) http.Handler {
	catalog := &gear.CatalogClient{
		BaseURL: os.Getenv("NETBOX_URL"),
		Token:   os.Getenv("NETBOX_TOKEN"),
	}
	return newMuxWithCatalog(version, assets, s, demoMode, catalog)
}

func newMuxWithCatalog(version string, assets fs.FS, s *store.Store, demoMode bool, catalog *gear.CatalogClient) http.Handler {
	return newMuxWithHub(version, assets, s, demoMode, catalog, newStreamHub())
}

func newMuxWithHub(version string, assets fs.FS, s *store.Store, demoMode bool, catalog *gear.CatalogClient, hub *streamHub) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(version + "\n"))
	})

	// Session & metadata
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"mode":          "none",
			"authenticated": true,
			"demo":          demoMode,
		})
	})
	mux.HandleFunc("GET /api/about", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"version":           version,
			"ask_releases":      false,
			"racktopo_releases": false,
		})
	})
	mux.HandleFunc("GET /api/setup", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"done": true})
	})

	// Topology & map layout
	mux.HandleFunc("GET /api/topology", func(w http.ResponseWriter, _ *http.Request) {
		topo, err := s.Topology()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, topo)
	})
	mux.HandleFunc("PUT /api/layout", func(w http.ResponseWriter, r *http.Request) {
		var req store.LayoutUpdate
		if err := decodeJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		saved, skipped, err := s.SaveLayout(req)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("layout", "update")
		writeJSON(w, http.StatusOK, map[string]any{"saved": saved, "skipped": skipped})
	})
	mux.HandleFunc("PUT /api/wifi-groups/{ap}", func(w http.ResponseWriter, r *http.Request) {
		var cfg store.Map
		if err := decodeJSON(r, &cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.SaveWiFiGroup(r.PathValue("ap"), cfg); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("wifi_groups", "update")
		writeJSON(w, http.StatusOK, map[string]any{"saved": true})
	})
	mux.HandleFunc("DELETE /api/wifi-groups/{ap}", func(w http.ResponseWriter, r *http.Request) {
		deleted, err := s.DeleteWiFiGroup(r.PathValue("ap"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("wifi_groups", "delete")
		writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
	})
	mux.HandleFunc("PUT /api/wifi-groups/{ap}/out", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			DeviceID string `json:"device_id"`
			Out      bool   `json:"out"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.SetWiFiGroupOut(r.PathValue("ap"), body.DeviceID, body.Out); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("wifi_groups", "update")
		writeJSON(w, http.StatusOK, map[string]any{"saved": true})
	})

	// Devices & manual links
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.Devices()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": list})
	})
	mux.HandleFunc("GET /api/devices.csv", func(w http.ResponseWriter, _ *http.Request) {
		handleDevicesExport(w, s, "csv")
	})
	mux.HandleFunc("GET /api/devices.md", func(w http.ResponseWriter, _ *http.Request) {
		handleDevicesExport(w, s, "md")
	})
	mux.HandleFunc("GET /api/portmap", func(w http.ResponseWriter, r *http.Request) {
		handlePortMapExport(w, r, s)
	})
	mux.HandleFunc("POST /api/devices", func(w http.ResponseWriter, r *http.Request) {
		var input store.Map
		if err := decodeJSON(r, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		id, err := s.AddDevice(input)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("devices", "create")
		writeJSON(w, http.StatusCreated, map[string]string{"id": id})
	})
	mux.HandleFunc("GET /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		dev, err := s.Device(r.PathValue("id"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dev)
	})
	mux.HandleFunc("PUT /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Manual    store.Map       `json:"manual"`
			Faceplate json.RawMessage `json:"faceplate"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		id := r.PathValue("id")
		hasFaceplate := len(body.Faceplate) > 0
		if body.Manual == nil && !hasFaceplate {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing manual or faceplate fields"})
			return
		}

		// Parse faceplate payload before mutating state so malformed JSON fails cleanly.
		var fpInput store.Map
		if hasFaceplate {
			trimmed := bytes.TrimSpace(body.Faceplate)
			if !bytes.Equal(trimmed, []byte("null")) {
				if err := json.Unmarshal(trimmed, &fpInput); err != nil || fpInput == nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid faceplate payload"})
					return
				}
			}
		}

		if body.Manual != nil {
			if err := s.EditDevice(id, body.Manual); err != nil {
				writeStoreErr(w, err)
				return
			}
			hub.notify("devices", "update")
		}

		resp := map[string]any{"id": id}
		if hasFaceplate {
			saved, err := s.SaveDeviceFaceplate(id, fpInput)
			if err != nil {
				writeStoreErr(w, err)
				return
			}
			hub.notify("faceplates", "update")
			resp["faceplate"] = saved
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("DELETE /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DeleteDevice(r.PathValue("id")); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("devices", "delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/devices/{id}/ports", func(w http.ResponseWriter, r *http.Request) {
		p, err := s.DevicePorts(r.PathValue("id"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("POST /api/links", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			A store.Map `json:"a"`
			B store.Map `json:"b"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		id, err := s.AddLink(body.A, body.B)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("links", "create")
		writeJSON(w, http.StatusCreated, map[string]string{"id": id})
	})
	mux.HandleFunc("DELETE /api/links/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DeleteLink(r.PathValue("id")); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("links", "delete")
		w.WriteHeader(http.StatusNoContent)
	})

	// Racks, items, cables, routes, undo
	mux.HandleFunc("GET /api/racks", func(w http.ResponseWriter, _ *http.Request) {
		racks, err := s.Racks()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, racks)
	})
	mux.HandleFunc("POST /api/racks", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name  string `json:"name"`
			Units int    `json:"units"`
			Width int    `json:"width"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		id, err := s.AddRack(body.Name, body.Units, body.Width)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("racks", "create")
		writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
	})
	mux.HandleFunc("PUT /api/racks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid rack id"})
			return
		}
		var body struct {
			Name  string `json:"name"`
			Units int    `json:"units"`
			Width int    `json:"width"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.EditRack(id, body.Name, body.Units, body.Width); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("racks", "update")
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	})
	mux.HandleFunc("DELETE /api/racks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid rack id"})
			return
		}
		if err := s.DeleteRack(id); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("racks", "delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/racks/undo", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID int64 `json:"id"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		what, err := s.UndoRack(body.ID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("racks", "undo")
		writeJSON(w, http.StatusOK, map[string]string{"what": what})
	})
	mux.HandleFunc("POST /api/rack-items", func(w http.ResponseWriter, r *http.Request) {
		var item store.Map
		if err := decodeJSON(r, &item); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		id, err := s.AddRackItem(item)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_items", "create")
		writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
	})
	mux.HandleFunc("PUT /api/rack-items/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid item id"})
			return
		}
		var item store.Map
		if err := decodeJSON(r, &item); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.EditRackItem(id, item); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_items", "update")
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	})
	mux.HandleFunc("POST /api/rack-items/{id}/swap", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid item id"})
			return
		}
		var body struct {
			With int64 `json:"with"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.SwapRackItems(id, body.With); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_items", "swap")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/rack-items/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid item id"})
			return
		}
		if err := s.DeleteRackItem(id); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_items", "delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/rack-cables", func(w http.ResponseWriter, r *http.Request) {
		var cable store.Map
		if err := decodeJSON(r, &cable); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		id, err := s.AddRackCable(cable)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_cables", "create")
		writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
	})
	mux.HandleFunc("PUT /api/rack-cables/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid cable id"})
			return
		}
		var patch store.Map
		if err := decodeJSON(r, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.EditRackCable(id, patch); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_cables", "update")
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	})
	mux.HandleFunc("DELETE /api/rack-cables/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid cable id"})
			return
		}
		if err := s.DeleteRackCable(id); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_cables", "delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/rack-routes", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Cables []store.Map `json:"cables"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		ids, err := s.AddRackRoute(body.Cables)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_routes", "create")
		writeJSON(w, http.StatusCreated, map[string]any{"ids": ids})
	})
	mux.HandleFunc("DELETE /api/rack-routes/{link}", func(w http.ResponseWriter, r *http.Request) {
		removed, err := s.DeleteRackRoute(r.PathValue("link"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("rack_routes", "delete")
		writeJSON(w, http.StatusOK, map[string]int64{"removed": removed})
	})

	// BMCs
	mux.HandleFunc("GET /api/bmcs", func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.BMCs()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bmcs": list})
	})
	mux.HandleFunc("PUT /api/bmcs/{device}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			HostDeviceID string `json:"host_device_id"`
			HostItemID   *int64 `json:"host_item_id"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		hasDev := body.HostDeviceID != ""
		hasItem := body.HostItemID != nil
		if hasDev == hasItem {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provide exactly one of host_device_id or host_item_id"})
			return
		}
		var itemID int64
		if hasItem {
			itemID = *body.HostItemID
			if itemID <= 0 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "host_item_id must be positive"})
				return
			}
		}
		device := r.PathValue("device")
		if err := s.SetBMC(device, body.HostDeviceID, itemID); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("bmcs", "update")
		writeJSON(w, http.StatusOK, map[string]string{"device_id": device})
	})
	mux.HandleFunc("DELETE /api/bmcs/{device}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.ClearBMC(r.PathValue("device")); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("bmcs", "delete")
		w.WriteHeader(http.StatusNoContent)
	})

	// Assets & warranties
	mux.HandleFunc("GET /api/assets", func(w http.ResponseWriter, _ *http.Request) {
		report, err := s.Assets()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
	})
	mux.HandleFunc("PUT /api/assets", func(w http.ResponseWriter, r *http.Request) {
		var input store.Map
		if err := decodeJSON(r, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		item, err := s.UpsertAsset(input)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("assets", "update")
		writeJSON(w, http.StatusOK, item)
	})
	mux.HandleFunc("PUT /api/assets/{device}", func(w http.ResponseWriter, r *http.Request) {
		var input store.Map
		if err := decodeJSON(r, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if input == nil {
			input = store.Map{}
		}
		device := r.PathValue("device")
		if bodyDev, ok := input["device_id"].(string); ok && bodyDev != "" && bodyDev != device {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id in body must match path"})
			return
		}
		input["device_id"] = device
		item, err := s.UpsertAsset(input)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("assets", "update")
		writeJSON(w, http.StatusOK, item)
	})
	mux.HandleFunc("DELETE /api/assets/{device}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DeleteAsset(r.PathValue("device")); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("assets", "delete")
		w.WriteHeader(http.StatusNoContent)
	})

	// Placeholder read-only endpoints expected by the shared shell
	mux.HandleFunc("GET /api/faceplates", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"devices": []any{},
			"catalog": map[string]any{"commit": "", "commit_date": "", "types": 0},
		})
	})
	// Gear catalog & custom gear
	mux.HandleFunc("GET /api/gear", func(w http.ResponseWriter, _ *http.Request) {
		items, err := s.ListCustomGear()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"gear": items, "parts": []gear.GearPart{}})
	})
	mux.HandleFunc("GET /api/gear/copy", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id parameter"})
			return
		}
		if strings.HasPrefix(id, "nb/") {
			slug := strings.TrimPrefix(id, "nb/")
			gc, err := catalog.Lookup(r.Context(), slug)
			if err != nil {
				writeGearErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, gc)
			return
		}
		slug := strings.TrimPrefix(id, "my/")
		gc, err := s.GetCustomGear(slug)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, gc)
	})
	mux.HandleFunc("POST /api/gear/preview", func(w http.ResponseWriter, r *http.Request) {
		var own gear.OwnGear
		if err := decodeJSON(r, &own); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		g, err := gear.Build("preview", own, false)
		if err != nil {
			writeGearErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, g)
	})
	mux.HandleFunc("PUT /api/gear/my/{slug}", func(w http.ResponseWriter, r *http.Request) {
		var own gear.OwnGear
		if err := decodeJSON(r, &own); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		g, err := s.SaveCustomGear(r.PathValue("slug"), own)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("gear", "update")
		writeJSON(w, http.StatusOK, g)
	})
	mux.HandleFunc("DELETE /api/gear/my/{slug}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DeleteCustomGear(r.PathValue("slug")); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("gear", "delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/catalog/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		vendor := r.URL.Query().Get("vendor")
		types, err := catalog.Search(r.Context(), q, vendor)
		if err != nil {
			writeGearErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"types": types})
	})
	mux.HandleFunc("GET /api/gear/nb/{slug}", func(w http.ResponseWriter, r *http.Request) {
		gc, err := catalog.Lookup(r.Context(), r.PathValue("slug"))
		if err != nil {
			writeGearErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, gc.Gear)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"events": []any{}})
	})
	mux.HandleFunc("GET /api/services", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"services": []any{}})
	})
	mux.HandleFunc("GET /api/power", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"racks": []any{}, "meters": []any{}, "total": map[string]any{"watts": 0}})
	})
	mux.HandleFunc("GET /api/ipam", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"subnets":   []any{},
			"outside":   []any{},
			"conflicts": []any{},
			"vlans":     []any{},
			"switches":  []any{},
			"have":      map[string]int{"routers": 0, "dhcp": 0, "port_vlans": 0},
		})
	})
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
	})
	mux.HandleFunc("GET /api/sources", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"sources":    []any{},
			"kinds":      []any{},
			"categories": []any{},
		})
	})
	mux.HandleFunc("GET /api/alerts", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"open":            0,
			"incidents":       []any{},
			"targets":         []any{},
			"tests":           []any{},
			"rules":           []any{},
			"group_wait_s":    0,
			"recovery_wait_s": 0,
		})
	})
	mux.HandleFunc("GET /api/suggestions", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"suggestions": []any{}})
	})
	mux.HandleFunc("GET /api/media/apps", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"apps": []any{}})
	})
	mux.HandleFunc("GET /api/home/backdrop", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/incidents", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"incidents": []any{}})
	})

	// UI settings
	getSettings := func(w http.ResponseWriter, _ *http.Request) {
		cfg, err := s.Settings()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, cfg)
	}
	mux.HandleFunc("GET /api/settings", getSettings)
	mux.HandleFunc("GET /api/settings/ui", getSettings)
	mux.HandleFunc("PUT /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var patch store.Map
		if err := decodeJSON(r, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.SaveSettings(patch); err != nil {
			writeStoreErr(w, err)
			return
		}
		hub.notify("settings", "update")
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		ch, unsub := hub.subscribe()
		defer unsub()

		_, _ = fmt.Fprintf(w, "event: hello\ndata: {\"demo\":%t}\n\n", demoMode)
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.Event, msg.Data); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})

	fileServer := http.FileServerFS(assets)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			fileServer.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(assets, clean); err != nil && !strings.HasPrefix(clean, "api/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})

	return mux
}

func writeGearErr(w http.ResponseWriter, err error) {
	if errors.Is(err, gear.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if errors.Is(err, gear.ErrInvalid) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

func envBool(key string) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func readVersion() string {
	data, err := os.ReadFile("/version")
	if err != nil {
		return "dev"
	}
	v := strings.TrimSpace(string(data))
	if v == "" {
		return "dev"
	}
	return v
}

func main() {
	defaultAddr := os.Getenv("LISTEN_ADDR")
	if defaultAddr == "" {
		defaultAddr = ":8080"
	}
	defaultDB := os.Getenv("DB_PATH")
	if defaultDB == "" {
		defaultDB = "data/racktopo.db"
	}
	defaultDemo := envBool("DEMO_MODE")

	addr := flag.String("addr", defaultAddr, "listen address (env: LISTEN_ADDR)")
	dbPath := flag.String("db", defaultDB, "path to SQLite database file (env: DB_PATH)")
	demoFlag := flag.Bool("demo", defaultDemo, "run in ephemeral in-memory demo mode (env: DEMO_MODE)")
	flag.Parse()

	var (
		s   *store.Store
		err error
	)
	if *demoFlag {
		s, err = store.OpenDemo(demo.Build())
	} else {
		s, err = store.Open(*dbPath)
	}
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()

	assets, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		log.Fatalf("load embedded web assets: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newMux(readVersion(), assets, s, *demoFlag),
		ReadHeaderTimeout: 5 * time.Second,
	}

	if *demoFlag {
		log.Printf("racktopo listening on %s (demo mode, in-memory sqlite)", *addr)
	} else {
		log.Printf("racktopo listening on %s (sqlite: %s)", *addr, *dbPath)
	}
	log.Fatal(srv.ListenAndServe())
}
