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
}
