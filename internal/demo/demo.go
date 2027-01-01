// Package demo provides a deterministic homelab dataset matching RackTopo's
// Topology, Racks, and Ports DTOs (adapted under AGPL-3.0).
package demo

import "time"

// Map is a shorthand for JSON objects served directly by the demo API.
type Map = map[string]any

// Dataset holds the prebuilt demo data served to the Map & Racks UI.
type Dataset struct {
	Topology   Map
	Racks      Map
	Devices    map[string]Map
	Ports      map[string]Map
}

// Build returns a fresh demo dataset shaped to RackTopo's frontend DTOs.
func Build() Dataset {
	now := time.Now().UTC().Format(time.RFC3339)

	nodes := []Map{
		{
			"id": "fw-01", "name": "udm-pro", "kind": "router", "vendor": "Ubiquiti",
			"model": "UDM-Pro", "model_name": "UniFi Dream Machine Pro", "mgmt_ip": "192.168.1.1",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 11, "position": Map{"x": 420, "y": 40},
		},
		{
			"id": "sw-core", "name": "crs326-core", "kind": "switch", "vendor": "MikroTik",
			"model": "CRS326-24G-2S+RM", "model_name": "CRS326-24G-2S+RM", "mgmt_ip": "192.168.1.2",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 26, "position": Map{"x": 420, "y": 210},
		},
		{
			"id": "sw-desk", "name": "desk-sw-8", "kind": "switch", "vendor": "MikroTik",
			"model": "CRS305-1G-4S+IN", "model_name": "CRS305-1G-4S+IN", "mgmt_ip": "192.168.1.4",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 5, "position": Map{"x": 980, "y": 390},
		},
		{
			"id": "pve-01", "name": "pve-01", "kind": "server", "vendor": "Dell",
			"model": "PowerEdge R640", "model_name": "PowerEdge R640", "mgmt_ip": "192.168.1.11",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 4, "guests": Map{"total": 14, "running": 12}, "position": Map{"x": 140, "y": 390},
		},
		{
			"id": "pve-02", "name": "pve-02", "kind": "server", "vendor": "Dell",
			"model": "PowerEdge R730xd", "model_name": "PowerEdge R730xd", "mgmt_ip": "192.168.1.12",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 4, "guests": Map{"total": 8, "running": 7}, "position": Map{"x": 420, "y": 390},
		},
		{
			"id": "nas-01", "name": "truenas-01", "kind": "nas", "vendor": "Synology",
			"model": "RS1221RP+", "model_name": "RackStation RS1221RP+", "mgmt_ip": "192.168.1.20",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 4, "guests": Map{"total": 4, "running": 4}, "position": Map{"x": 700, "y": 390},
		},
		{
			"id": "ap-office", "name": "ap-office", "kind": "ap", "vendor": "Ubiquiti",
			"model": "U6-Pro", "model_name": "UniFi U6 Pro", "mgmt_ip": "192.168.1.41",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 1, "position": Map{"x": 140, "y": 570},
		},
		{
			"id": "ap-living", "name": "ap-living", "kind": "ap", "vendor": "Ubiquiti",
			"model": "U6-Mesh", "model_name": "UniFi U6 Mesh", "mgmt_ip": "192.168.1.42",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 1, "position": Map{"x": 420, "y": 570},
		},
		{
			"id": "ups-01", "name": "apc-ups-01", "kind": "other", "vendor": "APC",
			"model": "SMT1500RM2U", "model_name": "Smart-UPS 1500RM", "mgmt_ip": "192.168.1.30",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 1, "position": Map{"x": 700, "y": 570},
		},
		{
			"id": "mac-mini", "name": "mac-mini", "kind": "client", "vendor": "Apple",
			"model": "Mac mini M4", "mgmt_ip": "192.168.10.15",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 1, "position": Map{"x": 980, "y": 570},
		},
		{
			"id": "cam-front", "name": "cam-front", "kind": "client", "vendor": "Reolink",
			"model": "CX410 PoE", "mgmt_ip": "192.168.30.10",
			"status": "up", "present": true, "source": "demo", "sources": []string{"demo"},
			"ports": 1, "position": Map{"x": 1160, "y": 570},
		},
	}

	links := []Map{
		{
			"id": "lnk-fw-core", "source": "lldp", "confidence": 1.0, "status": "up", "speed_mbps": 10000,
			"a": Map{"device_id": "fw-01", "interface": "sfp-sfpplus1", "label": "SFP+ 11", "speed_mbps": 10000},
			"b": Map{"device_id": "sw-core", "interface": "sfp-sfpplus1", "label": "SFP+ 1", "speed_mbps": 10000},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-pve1", "source": "lldp", "confidence": 1.0, "status": "up", "speed_mbps": 10000,
			"a": Map{"device_id": "sw-core", "interface": "sfp-sfpplus2", "label": "SFP+ 2", "speed_mbps": 10000},
			"b": Map{"device_id": "pve-01", "interface": "ens1f0", "label": "ens1f0", "speed_mbps": 10000},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-pve2", "source": "lldp", "confidence": 1.0, "status": "up", "speed_mbps": 2500,
			"a": Map{"device_id": "sw-core", "interface": "ether1", "label": "ether1", "speed_mbps": 2500},
			"b": Map{"device_id": "pve-02", "interface": "eno1", "label": "eno1", "speed_mbps": 2500},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-nas-1", "source": "lacp", "confidence": 0.95, "status": "up", "speed_mbps": 1000,
			"a": Map{"device_id": "sw-core", "interface": "ether5", "label": "ether5", "bond": "bond0", "speed_mbps": 1000},
			"b": Map{"device_id": "nas-01", "interface": "eth0", "label": "LAN 1", "bond": "bond0", "speed_mbps": 1000},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-nas-2", "source": "lacp", "confidence": 0.95, "status": "up", "speed_mbps": 1000,
			"a": Map{"device_id": "sw-core", "interface": "ether6", "label": "ether6", "bond": "bond0", "speed_mbps": 1000},
			"b": Map{"device_id": "nas-01", "interface": "eth1", "label": "LAN 2", "bond": "bond0", "speed_mbps": 1000},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-desk", "source": "fdb", "confidence": 0.9, "status": "up", "speed_mbps": 2500,
			"a": Map{"device_id": "sw-core", "interface": "ether2", "label": "ether2", "speed_mbps": 2500},
			"b": Map{"device_id": "sw-desk", "interface": "sfp-sfpplus1", "label": "SFP+ 1", "speed_mbps": 2500},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-ap1", "source": "lldp", "confidence": 1.0, "status": "up", "speed_mbps": 1000,
			"a": Map{"device_id": "sw-core", "interface": "ether9", "label": "ether9", "speed_mbps": 1000},
			"b": Map{"device_id": "ap-office", "interface": "eth0", "label": "eth0", "speed_mbps": 1000},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-ap2", "source": "lldp", "confidence": 1.0, "status": "up", "speed_mbps": 1000,
			"a": Map{"device_id": "sw-core", "interface": "ether10", "label": "ether10", "speed_mbps": 1000},
			"b": Map{"device_id": "ap-living", "interface": "eth0", "label": "eth0", "speed_mbps": 1000},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-core-ups", "source": "manual", "confidence": 1.0, "status": "up", "speed_mbps": 100,
			"a": Map{"device_id": "sw-core", "interface": "ether12", "label": "ether12", "speed_mbps": 100},
			"b": Map{"device_id": "ups-01", "interface": "nic", "label": "NMC", "speed_mbps": 100},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-desk-mini", "source": "fdb", "confidence": 0.9, "status": "up", "speed_mbps": 2500,
			"a": Map{"device_id": "sw-desk", "interface": "ether1", "label": "ether1", "speed_mbps": 2500},
			"b": Map{"device_id": "mac-mini", "interface": "en0", "label": "en0", "speed_mbps": 2500},
			"first_seen": now, "last_seen": now,
		},
		{
			"id": "lnk-desk-cam", "source": "fdb", "confidence": 0.85, "status": "up", "speed_mbps": 100,
			"a": Map{"device_id": "sw-desk", "interface": "sfp-sfpplus2", "label": "SFP+ 2", "speed_mbps": 100},
			"b": Map{"device_id": "cam-front", "interface": "eth0", "label": "eth0", "speed_mbps": 100},
			"first_seen": now, "last_seen": now,
		},
	}

	racks := []Map{
		{
			"id": 1, "name": "Main Rack", "units": 24, "width": 19,
			"items": []Map{
				{"id": 101, "rack_id": 1, "kind": "patch", "label": "Patch Panel A", "model": "24-Port Cat6A Keystone", "preset": "patch-keystone-24", "ports": 24, "position": 24, "height": 1, "side": "front"},
				{"id": 102, "rack_id": 1, "kind": "cable", "label": "Brush Duct", "preset": "brush-1u", "position": 23, "height": 1, "side": "front"},
				{"id": 103, "rack_id": 1, "kind": "router", "device_id": "fw-01", "label": "udm-pro", "model": "UniFi Dream Machine Pro", "preset": "unifi-udm-pro", "ports": 11, "position": 22, "height": 1, "side": "front"},
				{"id": 104, "rack_id": 1, "kind": "blank", "label": "Blank", "preset": "blank-1u", "position": 21, "height": 1, "side": "front"},
				{"id": 105, "rack_id": 1, "kind": "switch", "device_id": "sw-core", "label": "crs326-core", "model": "CRS326-24G-2S+RM", "preset": "mikrotik-crs326", "ports": 26, "position": 20, "height": 1, "side": "front"},
				{"id": 106, "rack_id": 1, "kind": "cable", "label": "D-Ring Manager", "preset": "dring-1u", "position": 19, "height": 1, "side": "front"},
				{"id": 107, "rack_id": 1, "kind": "server", "device_id": "pve-01", "label": "pve-01", "model": "PowerEdge R640", "preset": "dell-r640", "position": 17, "height": 1, "side": "front"},
				{"id": 108, "rack_id": 1, "kind": "server", "device_id": "pve-02", "label": "pve-02", "model": "PowerEdge R730xd", "preset": "dell-r730xd", "position": 14, "height": 2, "side": "front"},
				{"id": 109, "rack_id": 1, "kind": "storage", "device_id": "nas-01", "label": "truenas-01", "model": "RackStation RS1221RP+", "preset": "dell-r720-lff", "position": 11, "height": 2, "side": "front"},
				{"id": 110, "rack_id": 1, "kind": "shelf", "label": "Fiber ONT Shelf", "preset": "shelf-1u", "position": 9, "height": 1, "side": "front"},
				{"id": 111, "rack_id": 1, "kind": "ups", "device_id": "ups-01", "label": "apc-ups-01", "model": "Smart-UPS 1500RM", "preset": "apc-smt1500rm2u", "position": 1, "height": 2, "side": "front"},
			},
		},
		{
			"id": 2, "name": "Desk Mini Rack", "units": 8, "width": 10,
			"items": []Map{
				{"id": 201, "rack_id": 2, "kind": "patch", "label": "Mini Patch", "preset": "mini-patch-12", "ports": 12, "position": 8, "height": 1, "side": "front"},
				{"id": 202, "rack_id": 2, "kind": "switch", "device_id": "sw-desk", "label": "desk-sw-8", "model": "CRS305-1G-4S+IN", "preset": "mini-crs305", "ports": 5, "position": 7, "height": 1, "side": "front"},
				{"id": 203, "rack_id": 2, "kind": "computer", "device_id": "mac-mini", "label": "mac-mini", "model": "Mac mini M4", "preset": "mini-minipc", "position": 5, "height": 1, "side": "front"},
				{"id": 204, "rack_id": 2, "kind": "shelf", "label": "USB Hub Shelf", "preset": "mini-shelf", "position": 3, "height": 1, "side": "front"},
				{"id": 205, "rack_id": 2, "kind": "ups", "label": "Mini UPS", "preset": "mini-ups", "position": 1, "height": 1, "side": "front"},
			},
		},
	}

	cables := []Map{
		{"id": 1, "a_item": 103, "a_port": "s1", "b_item": 105, "b_port": "s1", "color": "orange", "label": "10G DAC uplink", "media": "dac", "speed_mbps": 10000},
		{"id": 2, "a_item": 105, "a_port": "p1", "b_item": 101, "b_port": "1", "color": "blue", "label": "Office AP drop", "media": "copper", "speed_mbps": 1000},
		{"id": 3, "a_item": 101, "a_port": "r1", "exit": "Office Ceiling AP", "color": "grey", "label": "Wall run 01", "media": "copper", "speed_mbps": 1000},
		{"id": 4, "a_item": 105, "a_port": "p2", "b_item": 101, "b_port": "2", "color": "aqua", "label": "Desk rack 2.5G", "media": "copper", "speed_mbps": 2500},
		{"id": 5, "a_item": 105, "a_port": "p5", "b_item": 109, "b_port": "nic", "color": "green", "label": "LACP member 1", "media": "copper", "speed_mbps": 1000},
		{"id": 6, "a_item": 105, "a_port": "p12", "b_item": 111, "b_port": "nic", "color": "purple", "label": "UPS NMC", "media": "copper", "speed_mbps": 100},
	}

	nodeNames := make(map[string]string, len(nodes))
	for _, n := range nodes {
		nodeNames[n["id"].(string)] = n["name"].(string)
	}
	deviceLinks := make(map[string][]Map, len(nodes))
	for _, l := range links {
		a := l["a"].(Map)
		b := l["b"].(Map)
		aid := a["device_id"].(string)
		bid := b["device_id"].(string)
		for _, pair := range []struct {
			id           string
			local, remote Map
			remoteID     string
		}{
			{aid, a, b, bid},
			{bid, b, a, aid},
		} {
			dl := Map{
				"id": pair.id + ":" + l["id"].(string), "source": l["source"], "confidence": l["confidence"],
				"status": l["status"], "speed_mbps": l["speed_mbps"], "a": a, "b": b,
				"first_seen": l["first_seen"], "last_seen": l["last_seen"],
				"local": pair.local, "remote": pair.remote, "remote_name": nodeNames[pair.remoteID],
			}
			deviceLinks[pair.id] = append(deviceLinks[pair.id], dl)
		}
	}

	devices := make(map[string]Map, len(nodes))
	ports := make(map[string]Map, len(nodes))
	for _, n := range nodes {
		id := n["id"].(string)
		dl := deviceLinks[id]
		if dl == nil {
			dl = []Map{}
		}
		devices[id] = Map{
			"id": id, "name": n["name"], "kind": n["kind"], "vendor": n["vendor"],
			"model": n["model"], "model_name": n["model_name"], "mgmt_ip": n["mgmt_ip"],
			"status": n["status"], "present": true, "source": "demo", "sources": []string{"demo"},
			"manual_fields": []string{}, "first_seen": now, "last_seen": now,
			"wireless": []Map{}, "interfaces": []Map{}, "addresses": []Map{},
			"links": dl, "guests": []Map{}, "events": []Map{}, "services": []Map{}, "health": []Map{},
		}
		ports[id] = Map{
			"device_id": id, "name": n["name"], "kind": n["kind"],
			"faceplate": nil, "ports": []Map{}, "unattached": []Map{},
		}
	}

	return Dataset{
		Topology: Map{
			"nodes":       nodes,
			"links":       links,
			"wireless":    []Map{},
			"wifi_more":   0,
			"last_cycle":  now,
			"wifi_groups": []Map{},
		},
		Racks: Map{
			"racks":     racks,
			"cables":    cables,
			"undo":      nil,
			"kinds":     []string{"server", "storage", "switch", "router", "patch", "ups", "battery", "pdu", "kvm", "console", "shelf", "cable", "blank", "fan", "computer", "other"},
			"colors":    []string{"blue", "yellow", "green", "red", "orange", "purple", "pink", "aqua", "white", "grey", "black"},
			"max_units": 60,
		},
		Devices: devices,
		Ports:   ports,
	}
}
