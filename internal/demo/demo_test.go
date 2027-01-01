package demo

import "testing"

func TestBuildIntegrity(t *testing.T) {
	ds := Build()
	nodes, ok := ds.Topology["nodes"].([]Map)
	if !ok || len(nodes) == 0 {
		t.Fatal("expected non-empty topology nodes")
	}
	links, ok := ds.Topology["links"].([]Map)
	if !ok || len(links) == 0 {
		t.Fatal("expected non-empty topology links")
	}
	racks, ok := ds.Racks["racks"].([]Map)
	if !ok || len(racks) < 2 {
		t.Fatalf("expected at least 2 racks, got %d", len(racks))
	}
	for id, dev := range ds.Devices {
		for _, field := range []string{"wireless", "interfaces", "addresses", "links", "guests", "events", "services", "health"} {
			if _, ok := dev[field].([]Map); !ok {
				t.Fatalf("device %s missing []Map field %q", id, field)
			}
		}
	}
	if swLinks := ds.Devices["sw-core"]["links"].([]Map); len(swLinks) == 0 {
		t.Fatal("expected sw-core to have device links populated")
	}
}
