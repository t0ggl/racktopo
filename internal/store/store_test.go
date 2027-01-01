package store

import (
	"path/filepath"
	"testing"

	"github.com/t0ggl/racktopo/internal/demo"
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
