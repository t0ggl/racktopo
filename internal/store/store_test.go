package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/t0ggl/racktopo/internal/demo"
	"github.com/t0ggl/racktopo/internal/gear"
)

func TestStorePersistenceAcrossReopen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	devID, err := s.AddDevice(Map{"name": "core-sw", "kind": "switch", "ports": 24})
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	anchor := "ap-1"
	w := 320.0
	saved, skipped, err := s.SaveLayout(LayoutUpdate{
		Positions: []LayoutPosition{{DeviceID: devID, X: 120, Y: 240, Anchor: &anchor}},
		Cards:     []LayoutCard{{DeviceID: devID, W: &w, Look: []string{"no-drives"}}},
	})
	if err != nil {
		t.Fatalf("SaveLayout: %v", err)
	}
	if saved != 2 || len(skipped) != 0 {
		t.Fatalf("SaveLayout = (%d, %v), want (2, [])", saved, skipped)
	}

	rackID, err := s.AddRack("Lab Rack", 42, 19)
	if err != nil {
		t.Fatalf("AddRack: %v", err)
	}
	itemID, err := s.AddRackItem(Map{"rack_id": rackID, "kind": "switch", "label": "core-sw", "position": 40, "height": 1, "side": "front"})
	if err != nil {
		t.Fatalf("AddRackItem: %v", err)
	}
	cableID, err := s.AddRackCable(Map{"a_item": itemID, "a_port": "1", "exit": "Wall", "color": "blue"})
	if err != nil {
		t.Fatalf("AddRackCable: %v", err)
	}
	if err := s.SaveSettings(Map{"default_page": "racks"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopen from disk and verify everything persisted.
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = s2.Close() }()

	dev, err := s2.Device(devID)
	if err != nil {
		t.Fatalf("Device after reopen: %v", err)
	}
	pos, _ := dev["position"].(map[string]any)
	if pos["x"] != float64(120) || pos["y"] != float64(240) {
		t.Fatalf("persisted position = %v, want (120, 240)", pos)
	}
	if dev["anchor"] != anchor {
		t.Fatalf("persisted anchor = %v, want %q", dev["anchor"], anchor)
	}

	racksDTO, err := s2.Racks()
	if err != nil {
		t.Fatalf("Racks after reopen: %v", err)
	}
	racks := racksDTO["racks"].([]Map)
	if len(racks) != 1 || racks[0]["name"] != "Lab Rack" {
		t.Fatalf("persisted racks = %v, want 1 Lab Rack", racks)
	}
	items := racks[0]["items"].([]Map)
	if len(items) != 1 || asInt64(items[0]["id"]) != itemID {
		t.Fatalf("persisted items = %v, want item %d", items, itemID)
	}
	cables := racksDTO["cables"].([]Map)
	if len(cables) != 1 || asInt64(cables[0]["id"]) != cableID {
		t.Fatalf("persisted cables = %v, want cable %d", cables, cableID)
	}

	cfg, err := s2.Settings()
	if err != nil {
		t.Fatalf("Settings after reopen: %v", err)
	}
	if cfg["default_page"] != "racks" {
		t.Fatalf("persisted default_page = %v, want racks", cfg["default_page"])
	}
}

func TestDemoUndoAndSwap(t *testing.T) {
	s, err := OpenDemo(demo.Build())
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer func() { _ = s.Close() }()

	if err := s.DeleteRack(1); err != nil {
		t.Fatalf("DeleteRack: %v", err)
	}
	dto, err := s.Racks()
	if err != nil {
		t.Fatalf("Racks: %v", err)
	}
	if len(dto["racks"].([]Map)) != 1 {
		t.Fatalf("expected 1 rack after delete, got %d", len(dto["racks"].([]Map)))
	}
	undo, ok := dto["undo"].(Map)
	if !ok {
		t.Fatalf("expected undo metadata, got %T", dto["undo"])
	}
	if _, err := s.UndoRack(asInt64(undo["id"])); err != nil {
		t.Fatalf("UndoRack: %v", err)
	}
	dto, err = s.Racks()
	if err != nil {
		t.Fatalf("Racks after undo: %v", err)
	}
	if len(dto["racks"].([]Map)) != 2 {
		t.Fatalf("expected 2 racks after undo, got %d", len(dto["racks"].([]Map)))
	}

	if err := s.SwapRackItems(103, 105); err != nil {
		t.Fatalf("SwapRackItems: %v", err)
	}
	dto, _ = s.Racks()
	var pos103, pos105 int64
	for _, it := range dto["racks"].([]Map)[0]["items"].([]Map) {
		switch asInt64(it["id"]) {
		case 103:
			pos103 = asInt64(it["position"])
		case 105:
			pos105 = asInt64(it["position"])
		}
	}
	if pos103 != 20 || pos105 != 22 {
		t.Fatalf("after swap positions = (103:%d, 105:%d), want (20, 22)", pos103, pos105)
	}
}

func TestSaveDeviceFaceplate(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	devID, err := s.AddDevice(Map{"name": "sw-1", "kind": "switch", "ports": 24})
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	if _, err := s.SaveDeviceFaceplate("missing", Map{"model": "crs326"}); err != ErrNotFound {
		t.Fatalf("SaveDeviceFaceplate(missing) err = %v, want ErrNotFound", err)
	}

	saved, err := s.SaveDeviceFaceplate(devID, Map{
		"model":  "mikrotik/crs326",
		"parts":  Map{"psu": "dual"},
		"layout": Map{"model": "CRS326", "height_u": 2, "groups": []any{}},
	})
	if err != nil {
		t.Fatalf("SaveDeviceFaceplate: %v", err)
	}
	if saved["source"] != "override" || saved["gear"] != "mikrotik/crs326" || asInt64(saved["height_u"]) != 2 {
		t.Fatalf("unexpected saved faceplate: %#v", saved)
	}
	_ = s.Close()

	// Reopen and verify persistence.
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = s2.Close() }()

	ports, err := s2.DevicePorts(devID)
	if err != nil {
		t.Fatalf("DevicePorts: %v", err)
	}
	fp, ok := ports["faceplate"].(map[string]any)
	if !ok || fp["gear"] != "mikrotik/crs326" {
		t.Fatalf("persisted faceplate = %#v, want gear mikrotik/crs326", ports["faceplate"])
	}

	// Clear override.
	cleared, err := s2.SaveDeviceFaceplate(devID, nil)
	if err != nil {
		t.Fatalf("SaveDeviceFaceplate(nil): %v", err)
	}
	if cleared != nil {
		t.Fatalf("cleared = %#v, want nil", cleared)
	}
	ports, err = s2.DevicePorts(devID)
	if err != nil {
		t.Fatalf("DevicePorts after clear: %v", err)
	}
	if ports["faceplate"] != nil {
		t.Fatalf("faceplate after clear = %#v, want nil", ports["faceplate"])
	}
}

func TestBMCLinkingAndPersistence(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	hostID, err := s.AddDevice(Map{"name": "pve-01", "kind": "server", "vendor": "Dell Inc."})
	if err != nil {
		t.Fatalf("AddDevice host: %v", err)
	}
	ctlID, err := s.AddDevice(Map{"name": "idrac-pve-01", "kind": "client", "vendor": "Dell", "mgmt_ip": "10.0.0.11"})
	if err != nil {
		t.Fatalf("AddDevice ctl: %v", err)
	}
	ctl2ID, err := s.AddDevice(Map{"name": "idrac-pve-01-new", "kind": "client", "vendor": "Dell", "mgmt_ip": "10.0.0.12"})
	if err != nil {
		t.Fatalf("AddDevice ctl2: %v", err)
	}
	rackID, err := s.AddRack("Lab", 42, 19)
	if err != nil {
		t.Fatalf("AddRack: %v", err)
	}
	itemID, err := s.AddRackItem(Map{"rack_id": rackID, "kind": "server", "label": "cold-spare", "preset": "r740", "position": 10, "height": 2, "side": "front"})
	if err != nil {
		t.Fatalf("AddRackItem: %v", err)
	}

	// Initially empty.
	list, err := s.BMCs()
	if err != nil || len(list) != 0 {
		t.Fatalf("initial BMCs = %v, err = %v; want empty", list, err)
	}

	// Validation and missing record errors.
	if err := s.SetBMC(hostID, hostID, 0); err == nil {
		t.Fatalf("expected error for self-linking BMC")
	}
	if err := s.SetBMC(ctlID, "", 0); err == nil {
		t.Fatalf("expected error when no host specified")
	}
	if err := s.SetBMC(ctlID, hostID, itemID); err == nil {
		t.Fatalf("expected error when both hosts specified")
	}
	if err := s.SetBMC("missing", hostID, 0); err != ErrNotFound {
		t.Fatalf("SetBMC(missing ctl) err = %v, want ErrNotFound", err)
	}
	if err := s.SetBMC(ctlID, "missing", 0); err != ErrNotFound {
		t.Fatalf("SetBMC(missing host) err = %v, want ErrNotFound", err)
	}
	if err := s.SetBMC(ctlID, "", 9999); err != ErrNotFound {
		t.Fatalf("SetBMC(missing item) err = %v, want ErrNotFound", err)
	}

	// Link controller to host device.
	if err := s.SetBMC(ctlID, hostID, 0); err != nil {
		t.Fatalf("SetBMC(device): %v", err)
	}

	// Replace host's controller with ctl2; ctl1 should be cleared.
	if err := s.SetBMC(ctl2ID, hostID, 0); err != nil {
		t.Fatalf("SetBMC(replace): %v", err)
	}
	list, err = s.BMCs()
	if err != nil || len(list) != 1 || list[0]["device_id"] != ctl2ID {
		t.Fatalf("BMCs after replace = %#v, err = %v; want single %s", list, err, ctl2ID)
	}

	// Re-link ctl1 to a rack item.
	if err := s.SetBMC(ctlID, "", itemID); err != nil {
		t.Fatalf("SetBMC(item): %v", err)
	}
	_ = s.Close()

	// Reopen and verify persistence and hydrated bmc / bmc_of fields.
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = s2.Close() }()

	host, err := s2.Device(hostID)
	if err != nil {
		t.Fatalf("Device(host): %v", err)
	}
	bmc, ok := host["bmc"].(Map)
	if !ok || bmc["device_id"] != ctl2ID || bmc["mgmt_ip"] != "10.0.0.12" || bmc["status"] != "up" {
		t.Fatalf("host.bmc = %#v, want ctl2 ref", host["bmc"])
	}

	ctl, err := s2.Device(ctlID)
	if err != nil {
		t.Fatalf("Device(ctl): %v", err)
	}
	bmcOf, ok := ctl["bmc_of"].(Map)
	if !ok || asInt64(bmcOf["item_id"]) != itemID || bmcOf["name"] != "cold-spare" || bmcOf["item_kind"] != "server" || bmcOf["item_preset"] != "r740" {
		t.Fatalf("ctl.bmc_of = %#v, want rack item ref", ctl["bmc_of"])
	}

	// Delete ctl2 BMC link; both devices must still exist.
	if err := s2.ClearBMC(ctl2ID); err != nil {
		t.Fatalf("ClearBMC: %v", err)
	}
	if err := s2.ClearBMC(ctl2ID); err != ErrNotFound {
		t.Fatalf("ClearBMC(again) err = %v, want ErrNotFound", err)
	}
	if _, err := s2.Device(hostID); err != nil {
		t.Fatalf("host deleted after ClearBMC: %v", err)
	}
	if _, err := s2.Device(ctl2ID); err != nil {
		t.Fatalf("ctl2 deleted after ClearBMC: %v", err)
	}

	// Deleting a rack item clears the BMC link pointing to it.
	if err := s2.DeleteRackItem(itemID); err != nil {
		t.Fatalf("DeleteRackItem: %v", err)
	}
	list, err = s2.BMCs()
	if err != nil || len(list) != 0 {
		t.Fatalf("BMCs after DeleteRackItem = %#v, err = %v; want empty", list, err)
	}
}

func TestAssetsWarrantyPersistenceAndLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	devOK, err := s.AddDevice(Map{"name": "sw-ok", "kind": "switch"})
	if err != nil {
		t.Fatalf("AddDevice sw-ok: %v", err)
	}
	devEnding, err := s.AddDevice(Map{"name": "sw-ending", "kind": "switch"})
	if err != nil {
		t.Fatalf("AddDevice sw-ending: %v", err)
	}
	devEnded, err := s.AddDevice(Map{"name": "sw-ended", "kind": "switch"})
	if err != nil {
		t.Fatalf("AddDevice sw-ended: %v", err)
	}

	// Initially empty.
	rep, err := s.Assets()
	if err != nil {
		t.Fatalf("Assets: %v", err)
	}
	if items, ok := rep["items"].([]Map); !ok || len(items) != 0 {
		t.Fatalf("initial items = %#v, want empty slice", rep["items"])
	}

	// Validation & missing device errors.
	if _, err := s.UpsertAsset(Map{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpsertAsset({}) err = %v, want ErrInvalid", err)
	}
	if _, err := s.UpsertAsset(Map{"device_id": "missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpsertAsset(missing) err = %v, want ErrNotFound", err)
	}
	if _, err := s.UpsertAsset(Map{"device_id": devOK, "warranty_until": "2026/01/01"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpsertAsset(bad date) err = %v, want ErrInvalid", err)
	}
	if _, err := s.UpsertAsset(Map{"device_id": devOK, "status": "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpsertAsset(bad status) err = %v, want ErrInvalid", err)
	}
	if _, err := s.UpsertAsset(Map{"device_id": devOK, "warranty": "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpsertAsset(bad warranty) err = %v, want ErrInvalid", err)
	}

	today := utcToday()
	dateOK := today.AddDate(0, 0, 180).Format("2006-01-02")
	dateEnding := today.AddDate(0, 0, 30).Format("2006-01-02")
	dateEnded := today.AddDate(0, 0, -10).Format("2006-01-02")

	if _, err := s.UpsertAsset(Map{
		"device_id":      devOK,
		"vendor":         "MikroTik",
		"serial":         "SN-OK",
		"warranty_until": dateOK,
		"price_cents":    25000,
	}); err != nil {
		t.Fatalf("UpsertAsset ok: %v", err)
	}
	if _, err := s.UpsertAsset(Map{
		"device_id":      devEnding,
		"warranty_until": dateEnding,
	}); err != nil {
		t.Fatalf("UpsertAsset ending: %v", err)
	}
	if _, err := s.UpsertAsset(Map{
		"device_id":      devEnded,
		"warranty_until": dateEnded,
	}); err != nil {
		t.Fatalf("UpsertAsset ended: %v", err)
	}

	// Update existing asset preserves fields not cleared.
	updated, err := s.UpsertAsset(Map{
		"device_id":      devOK,
		"note":           "rack A",
		"warranty_until": dateOK,
	})
	if err != nil {
		t.Fatalf("UpsertAsset update: %v", err)
	}
	if updated["vendor"] != "MikroTik" || updated["serial"] != "SN-OK" || updated["note"] != "rack A" {
		t.Fatalf("updated asset lost fields: %#v", updated)
	}

	// Verify created_at stays unchanged on reopen and counts are computed.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = s2.Close() }()

	rep, err = s2.Assets()
	if err != nil {
		t.Fatalf("Assets after reopen: %v", err)
	}
	items := rep["items"].([]Map)
	if len(items) != 3 {
		t.Fatalf("got %d assets, want 3", len(items))
	}
	counts := rep["counts"].(Map)
	if counts["warranty_active"] != 1 || counts["warranty_ending"] != 1 || counts["warranty_ended"] != 1 {
		t.Fatalf("unexpected counts: %#v", counts)
	}

	byDev := map[string]Map{}
	for _, it := range items {
		byDev[it["device_id"].(string)] = it
	}
	if byDev[devOK]["warranty"] != "ok" || byDev[devOK]["warranty_days"] != 180 {
		t.Fatalf("devOK = %#v, want warranty=ok warranty_days=180", byDev[devOK])
	}
	if byDev[devEnding]["warranty"] != "ending" || byDev[devEnding]["warranty_days"] != 30 {
		t.Fatalf("devEnding = %#v, want warranty=ending warranty_days=30", byDev[devEnding])
	}
	if byDev[devEnded]["warranty"] != "ended" || byDev[devEnded]["warranty_days"] != -10 {
		t.Fatalf("devEnded = %#v, want warranty=ended warranty_days=-10", byDev[devEnded])
	}

	// Explicit warranty status works when warranty_until is empty.
	state, days := evalDateState(today.Format("2006-01-02"), time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC), 90)
	if state != "ending" || days == nil || *days != 0 {
		t.Fatalf("evalDateState(today) = (%q, %v), want (ending, 0)", state, days)
	}

	// DeleteAsset removes one record; deleting a device removes its asset.
	if err := s2.DeleteAsset(devEnding); err != nil {
		t.Fatalf("DeleteAsset: %v", err)
	}
	if err := s2.DeleteAsset(devEnding); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteAsset(again) err = %v, want ErrNotFound", err)
	}
	if err := s2.DeleteDevice(devEnded); err != nil {
		t.Fatalf("DeleteDevice: %v", err)
	}
	rep, err = s2.Assets()
	if err != nil {
		t.Fatalf("Assets after deletes: %v", err)
	}
	if len(rep["items"].([]Map)) != 1 {
		t.Fatalf("items after deletes = %#v, want 1", rep["items"])
	}
}

func TestCustomGearPersistenceAndValidation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "racktopo.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Validation errors.
	if _, err := s.SaveCustomGear("BAD SLUG!", gear.OwnGear{Brand: "Acme", Model: "SW1", Kind: "switch", Mount: "rack19", U: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveCustomGear invalid slug err = %v, want ErrInvalid", err)
	}
	if _, err := s.SaveCustomGear("acme-sw1", gear.OwnGear{Brand: "", Model: "SW1", Kind: "switch", Mount: "rack19", U: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveCustomGear empty brand err = %v, want ErrInvalid", err)
	}
	if _, err := s.SaveCustomGear("acme-sw1", gear.OwnGear{Brand: "Acme", Model: "SW1", Kind: "switch", Mount: "rack19", U: 0}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveCustomGear zero U err = %v, want ErrInvalid", err)
	}

	own := gear.OwnGear{
		Brand:    "Acme",
		Model:    "SW-24",
		Category: "network",
		Kind:     "switch",
		U:        1,
		Mount:    "rack19",
		Front: &gear.OwnFace{
			Checked: true,
			Groups: []gear.OwnGroup{
				{Type: "rj45", Speed: "1G", Count: 8, Rows: 2, Order: "even-top", PoE: "poe+"},
				{Type: "sfp+", Speed: "10G", Count: 2, Gap: 1},
			},
		},
	}
	saved, err := s.SaveCustomGear("acme-sw-24", own)
	if err != nil {
		t.Fatalf("SaveCustomGear: %v", err)
	}
	if saved.ID != "my/acme-sw-24" || !saved.Own {
		t.Fatalf("saved = %+v, want id=my/acme-sw-24 own=true", saved)
	}
	if saved.Faces.Front == nil || len(saved.Faces.Front.Lines) != 1 || len(saved.Faces.Front.Lines[0]) != 2 {
		t.Fatalf("unexpected front layout: %+v", saved.Faces.Front)
	}
	if len(saved.Faces.Front.Lines[0][0].Ports) != 8 || len(saved.Faces.Front.Lines[0][1].Ports) != 2 {
		t.Fatalf("unexpected port counts: %+v", saved.Faces.Front.Lines[0])
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = s2.Close() }()

	list, err := s2.ListCustomGear()
	if err != nil {
		t.Fatalf("ListCustomGear: %v", err)
	}
	if len(list) != 1 || list[0].ID != "my/acme-sw-24" {
		t.Fatalf("ListCustomGear = %+v, want 1 item my/acme-sw-24", list)
	}

	gc, err := s2.GetCustomGear("acme-sw-24")
	if err != nil {
		t.Fatalf("GetCustomGear: %v", err)
	}
	if gc.Front == nil || len(gc.Front.Groups) != 2 || gc.Front.Groups[0].PoE != "poe+" {
		t.Fatalf("GetCustomGear front groups = %+v, want 2 groups with poe+", gc.Front)
	}

	if err := s2.DeleteCustomGear("acme-sw-24"); err != nil {
		t.Fatalf("DeleteCustomGear: %v", err)
	}
	if err := s2.DeleteCustomGear("acme-sw-24"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteCustomGear(again) err = %v, want ErrNotFound", err)
	}
	if _, err := s2.GetCustomGear("acme-sw-24"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetCustomGear(deleted) err = %v, want ErrNotFound", err)
	}
}
