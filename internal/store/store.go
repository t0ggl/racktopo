// Package store provides SQLite-backed persistence for RackTopo state.
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/t0ggl/racktopo/internal/demo"
	"github.com/t0ggl/racktopo/internal/gear"
)

// Map is a shorthand for JSON objects persisted and returned by the API.
type Map = map[string]any

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalid is returned when a request contains invalid input.
var ErrInvalid = errors.New("invalid input")

// LayoutPosition represents a node position update sent by PUT /api/layout.
type LayoutPosition struct {
	DeviceID string   `json:"device_id"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
	Anchor   *string  `json:"anchor,omitempty"`
}

// LayoutCard represents a node card sizing/look update sent by PUT /api/layout.
type LayoutCard struct {
	DeviceID string   `json:"device_id"`
	W        *float64 `json:"w,omitempty"`
	H        *float64 `json:"h,omitempty"`
	Look     []string `json:"look,omitempty"`
}

// LayoutUpdate is the payload for PUT /api/layout.
type LayoutUpdate struct {
	Positions []LayoutPosition `json:"positions"`
	Clear     []string         `json:"clear"`
	Cards     []LayoutCard     `json:"cards"`
}

// Default rack metadata matching the frontend DTOs.
var (
	defaultKinds  = []string{"server", "storage", "switch", "router", "patch", "ups", "battery", "pdu", "kvm", "console", "shelf", "cable", "blank", "fan", "computer", "other"}
	defaultColors = []string{"blue", "yellow", "green", "red", "orange", "purple", "pink", "aqua", "white", "grey", "black"}
	defaultMaxU   = 60
)

// Store wraps a SQLite database with safe serialized access.
type Store struct {
	mu sync.Mutex
	db *sql.DB
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS devices (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS links (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS ports (
	device_id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS wifi_groups (
	ap_id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS racks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	units INTEGER NOT NULL,
	width INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS rack_items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	rack_id INTEGER NOT NULL REFERENCES racks(id) ON DELETE CASCADE,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rack_cables (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	a_item INTEGER NOT NULL,
	b_item INTEGER,
	link_id TEXT,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rack_undo (
	id INTEGER PRIMARY KEY,
	what TEXT NOT NULL,
	at TEXT NOT NULL,
	snapshot TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bmcs (
	device_id TEXT PRIMARY KEY,
	host_device_id TEXT,
	host_item_id INTEGER
);

CREATE TABLE IF NOT EXISTS assets (
	device_id TEXT PRIMARY KEY,
	warranty_status TEXT NOT NULL DEFAULT 'none',
	warranty_until TEXT NOT NULL DEFAULT '',
	eol TEXT NOT NULL DEFAULT '',
	data TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS custom_gear (
	slug TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
`

// Open opens (or creates) a SQLite database file at path.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create data directory: %w", err)
			}
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, err)
	}
	// Single connection serializes writes and keeps :memory: state shared.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure sqlite pragmas: %w", err)
	}
	if path != ":memory:" {
		_, _ = db.Exec(`PRAGMA journal_mode = WAL;`)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize sqlite schema: %w", err)
	}

	return &Store{db: db}, nil
}

// OpenDemo opens an in-memory SQLite store seeded with the provided demo dataset.
func OpenDemo(ds demo.Dataset) (*Store, error) {
	s, err := Open(":memory:")
	if err != nil {
		return nil, err
	}
	if err := s.Seed(ds); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite database.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

// Seed populates an empty store with a demo.Dataset.
func (s *Store) Seed(ds demo.Dataset) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Merge topology node fields (position, ports, guests, etc.) into device rows.
	nodeByID := map[string]Map{}
	if nodes, ok := ds.Topology["nodes"].([]Map); ok {
		for _, n := range nodes {
			if id, ok := n["id"].(string); ok {
				nodeByID[id] = n
			}
		}
	}

	for id, dev := range ds.Devices {
		merged := cloneMap(dev)
		if n, ok := nodeByID[id]; ok {
			for k, v := range n {
				if _, exists := merged[k]; !exists || k == "position" || k == "ports" || k == "guests" || k == "card" || k == "anchor" {
					merged[k] = v
				}
			}
		}
		if err := upsertJSON(tx, `INSERT OR REPLACE INTO devices (id, data) VALUES (?, ?)`, id, merged); err != nil {
			return err
		}
	}

	if links, ok := ds.Topology["links"].([]Map); ok {
		for _, l := range links {
			id, _ := l["id"].(string)
			if id == "" {
				continue
			}
			if err := upsertJSON(tx, `INSERT OR REPLACE INTO links (id, data) VALUES (?, ?)`, id, l); err != nil {
				return err
			}
		}
	}

	for id, p := range ds.Ports {
		if err := upsertJSON(tx, `INSERT OR REPLACE INTO ports (device_id, data) VALUES (?, ?)`, id, p); err != nil {
			return err
		}
	}

	if racks, ok := ds.Racks["racks"].([]Map); ok {
		for _, r := range racks {
			rid := asInt64(r["id"])
			name, _ := r["name"].(string)
			units := int(asInt64(r["units"]))
			width := int(asInt64(r["width"]))
			if _, err := tx.Exec(`INSERT OR REPLACE INTO racks (id, name, units, width) VALUES (?, ?, ?, ?)`, rid, name, units, width); err != nil {
				return err
			}
			if items, ok := r["items"].([]Map); ok {
				for _, it := range items {
					iid := asInt64(it["id"])
					b, err := json.Marshal(it)
					if err != nil {
						return err
					}
					if _, err := tx.Exec(`INSERT OR REPLACE INTO rack_items (id, rack_id, data) VALUES (?, ?, ?)`, iid, rid, string(b)); err != nil {
						return err
					}
				}
			}
		}
	}

	if cables, ok := ds.Racks["cables"].([]Map); ok {
		for _, c := range cables {
			cid := asInt64(c["id"])
			aItem := asInt64(c["a_item"])
			var bItem any
			if v, ok := c["b_item"]; ok && v != nil {
				bItem = asInt64(v)
			}
			var linkID any
			if v, ok := c["link_id"].(string); ok && v != "" {
				linkID = v
			}
			b, err := json.Marshal(c)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR REPLACE INTO rack_cables (id, a_item, b_item, link_id, data) VALUES (?, ?, ?, ?, ?)`, cid, aItem, bItem, linkID, string(b)); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// --- Topology & Layout ---

// Topology returns the Topology DTO matching web/src/api.ts.
func (s *Store) Topology() (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nodes, err := queryMaps(s.db, `SELECT data FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	links, err := queryMaps(s.db, `SELECT data FROM links ORDER BY id`)
	if err != nil {
		return nil, err
	}
	groups, err := queryMaps(s.db, `SELECT data FROM wifi_groups ORDER BY ap_id`)
	if err != nil {
		return nil, err
	}

	// Ensure nodes carry required Topology defaults.
	for _, n := range nodes {
		if _, ok := n["position"]; !ok {
			n["position"] = nil
		}
		if _, ok := n["ports"]; !ok {
			n["ports"] = 0
		}
		if _, ok := n["present"]; !ok {
			n["present"] = true
		}
		if _, ok := n["sources"]; !ok {
			n["sources"] = []string{"manual"}
		}
	}
	if err := attachBMCFields(s.db, nodes); err != nil {
		return nil, err
	}

	return Map{
		"nodes":       nodes,
		"links":       links,
		"wireless":    []Map{},
		"wifi_more":   0,
		"last_cycle":  time.Now().UTC().Format(time.RFC3339),
		"wifi_groups": groups,
	}, nil
}

// SaveLayout persists node positions, cleared positions, and card customization.
func (s *Store) SaveLayout(req LayoutUpdate) (int, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	saved := 0
	skipped := []string{}

	for _, p := range req.Positions {
		m, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, p.DeviceID)
		if errors.Is(err, ErrNotFound) {
			skipped = append(skipped, p.DeviceID)
			continue
		}
		if err != nil {
			return 0, nil, err
		}
		m["position"] = Map{"x": p.X, "y": p.Y}
		if p.Anchor != nil {
			if *p.Anchor == "" {
				delete(m, "anchor")
			} else {
				m["anchor"] = *p.Anchor
			}
		}
		if err := upsertJSON(tx, `UPDATE devices SET data = ?2 WHERE id = ?1`, p.DeviceID, m); err != nil {
			return 0, nil, err
		}
		saved++
	}

	for _, id := range req.Clear {
		m, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, id)
		if errors.Is(err, ErrNotFound) {
			skipped = append(skipped, id)
			continue
		}
		if err != nil {
			return 0, nil, err
		}
		m["position"] = nil
		delete(m, "anchor")
		if err := upsertJSON(tx, `UPDATE devices SET data = ?2 WHERE id = ?1`, id, m); err != nil {
			return 0, nil, err
		}
		saved++
	}

	for _, c := range req.Cards {
		m, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, c.DeviceID)
		if errors.Is(err, ErrNotFound) {
			skipped = append(skipped, c.DeviceID)
			continue
		}
		if err != nil {
			return 0, nil, err
		}
		card := Map{}
		if c.W != nil {
			card["w"] = *c.W
		}
		if c.H != nil {
			card["h"] = *c.H
		}
		if len(c.Look) > 0 {
			card["look"] = c.Look
		}
		if len(card) == 0 {
			delete(m, "card")
		} else {
			m["card"] = card
		}
		if err := upsertJSON(tx, `UPDATE devices SET data = ?2 WHERE id = ?1`, c.DeviceID, m); err != nil {
			return 0, nil, err
		}
		saved++
	}

	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return saved, skipped, nil
}

// SaveWiFiGroup upserts a Wi-Fi grid group for an AP, preserving its "out" list.
func (s *Store) SaveWiFiGroup(ap string, cfg Map) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	out := []string{}
	if existing, err := getMapTx(tx, `SELECT data FROM wifi_groups WHERE ap_id = ?`, ap); err == nil {
		out = asStringSlice(existing["out"])
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}

	group := cloneMap(cfg)
	group["ap_id"] = ap
	group["out"] = out
	if err := upsertJSON(tx, `INSERT OR REPLACE INTO wifi_groups (ap_id, data) VALUES (?, ?)`, ap, group); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteWiFiGroup removes a Wi-Fi group for an AP.
func (s *Store) DeleteWiFiGroup(ap string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`DELETE FROM wifi_groups WHERE ap_id = ?`, ap)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetWiFiGroupOut adds or removes a device ID from an AP's Wi-Fi group "out" list.
func (s *Store) SetWiFiGroupOut(ap, deviceID string, out bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	group, err := getMapTx(tx, `SELECT data FROM wifi_groups WHERE ap_id = ?`, ap)
	if errors.Is(err, ErrNotFound) {
		group = Map{
			"ap_id": ap, "by": "columns", "count": 4,
			"gap_x": 0, "gap_y": 0, "dx": 0, "dy": 0, "out": []string{},
		}
	} else if err != nil {
		return err
	}

	list := asStringSlice(group["out"])
	filtered := make([]string, 0, len(list)+1)
	for _, id := range list {
		if id != deviceID {
			filtered = append(filtered, id)
		}
	}
	if out {
		filtered = append(filtered, deviceID)
	}
	sort.Strings(filtered)
	group["out"] = filtered

	if err := upsertJSON(tx, `INSERT OR REPLACE INTO wifi_groups (ap_id, data) VALUES (?, ?)`, ap, group); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Devices & Links ---

// Devices returns all stored devices.
func (s *Store) Devices() ([]Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	devs, err := queryMaps(s.db, `SELECT data FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	if err := attachBMCFields(s.db, devs); err != nil {
		return nil, err
	}
	return devs, nil
}

// Device returns a single device by ID.
func (s *Store) Device(id string) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, err := getMap(s.db, `SELECT data FROM devices WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if err := attachBMCFields(s.db, []Map{dev}); err != nil {
		return nil, err
	}
	return dev, nil
}

// DevicePorts returns the Ports DTO for a device.
func (s *Store) DevicePorts(id string) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, err := getMap(s.db, `SELECT data FROM ports WHERE device_id = ?`, id)
	if errors.Is(err, ErrNotFound) {
		if _, derr := getMap(s.db, `SELECT data FROM devices WHERE id = ?`, id); derr != nil {
			return nil, derr
		}
		return Map{"device_id": id, "layout": nil, "ports": []Map{}, "interfaces": []Map{}}, nil
	}
	return p, err
}

// AddDevice creates a manual device and returns its generated ID.
func (s *Store) AddDevice(input Map) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := newID("dev-")
	now := time.Now().UTC().Format(time.RFC3339)

	dev := cloneMap(input)
	dev["id"] = id
	dev["status"] = "up"
	dev["present"] = true
	dev["source"] = "manual"
	dev["sources"] = []string{"manual"}
	dev["manual_fields"] = []string{"name", "kind", "vendor", "model", "mgmt_ip", "ports"}
	dev["first_seen"] = now
	dev["last_seen"] = now
	if _, ok := dev["position"]; !ok {
		dev["position"] = nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	if err := upsertJSON(tx, `INSERT INTO devices (id, data) VALUES (?, ?)`, id, dev); err != nil {
		return "", err
	}
	portDTO := Map{"device_id": id, "layout": nil, "ports": []Map{}, "interfaces": []Map{}}
	if err := upsertJSON(tx, `INSERT INTO ports (device_id, data) VALUES (?, ?)`, id, portDTO); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

// EditDevice updates manual fields on an existing device.
func (s *Store) EditDevice(id string, manual Map) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	dev, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	for k, v := range manual {
		if k == "id" {
			continue
		}
		dev[k] = v
	}
	dev["last_seen"] = time.Now().UTC().Format(time.RFC3339)
	if err := upsertJSON(tx, `UPDATE devices SET data = ?2 WHERE id = ?1`, id, dev); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveDeviceFaceplate persists (or clears when nil) a faceplate override for a device
// in the ports table and returns the resulting Faceplate DTO (or nil when cleared).
func (s *Store) SaveDeviceFaceplate(id string, input Map) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, id); err != nil {
		return nil, err
	}

	portDTO, err := getMapTx(tx, `SELECT data FROM ports WHERE device_id = ?`, id)
	if errors.Is(err, ErrNotFound) {
		portDTO = Map{"device_id": id, "layout": nil, "ports": []Map{}, "interfaces": []Map{}}
	} else if err != nil {
		return nil, err
	}

	var saved Map
	if input != nil {
		override := Map{
			"device_id":  id,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		}
		if model, ok := input["model"].(string); ok && model != "" {
			override["model"] = model
		}
		if parts, ok := input["parts"].(map[string]any); ok && len(parts) > 0 {
			override["parts"] = parts
		}
		var layoutVal any
		heightU := 1
		if layout, ok := input["layout"].(map[string]any); ok && layout != nil {
			override["layout"] = layout
			layoutVal = layout
			if h := asInt64(layout["height_u"]); h > 0 {
				heightU = int(h)
			}
		}
		saved = Map{
			"source":      "override",
			"approximate": false,
			"match":       nil,
			"height_u":    heightU,
			"groups":      []Map{},
			"extra":       []string{},
			"layout":      layoutVal,
			"override":    override,
		}
		if model, ok := override["model"].(string); ok && model != "" {
			saved["gear"] = model
		}
		portDTO["faceplate"] = saved
	} else {
		portDTO["faceplate"] = nil
	}

	if err := upsertJSON(tx, `INSERT OR REPLACE INTO ports (device_id, data) VALUES (?, ?)`, id, portDTO); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return saved, nil
}

// DeleteDevice removes a device, its ports entry, and any links referencing it.
func (s *Store) DeleteDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`DELETE FROM devices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM ports WHERE device_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bmcs WHERE device_id = ? OR host_device_id = ?`, id, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM assets WHERE device_id = ?`, id); err != nil {
		return err
	}

	links, err := queryMapsTx(tx, `SELECT data FROM links`)
	if err != nil {
		return err
	}
	for _, l := range links {
		a, _ := l["a"].(map[string]any)
		b, _ := l["b"].(map[string]any)
		aid, _ := a["device_id"].(string)
		bid, _ := b["device_id"].(string)
		if aid == id || bid == id {
			lid, _ := l["id"].(string)
			if _, err := tx.Exec(`DELETE FROM links WHERE id = ?`, lid); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// AddLink creates a manual link between two device ends.
func (s *Store) AddLink(a, b Map) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := newID("lnk-")
	now := time.Now().UTC().Format(time.RFC3339)
	aIf, _ := a["interface"].(string)
	bIf, _ := b["interface"].(string)
	link := Map{
		"id":         id,
		"source":     "manual",
		"confidence": 1.0,
		"status":     "up",
		"a":          Map{"device_id": a["device_id"], "interface": aIf, "label": aIf},
		"b":          Map{"device_id": b["device_id"], "interface": bIf, "label": bIf},
		"first_seen": now,
		"last_seen":  now,
	}
	if err := upsertJSON(s.db, `INSERT INTO links (id, data) VALUES (?, ?)`, id, link); err != nil {
		return "", err
	}
	return id, nil
}

// DeleteLink removes a link by ID.
func (s *Store) DeleteLink(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`DELETE FROM links WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Racks, Items, Cables, Undo ---

// Racks returns the full Racks DTO matching web/src/api.ts.
func (s *Store) Racks() (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.racksLocked()
}

func (s *Store) racksLocked() (Map, error) {
	racks, cables, err := loadRackData(s.db)
	if err != nil {
		return nil, err
	}
	var undo any
	var uid int64
	var what, at string
	err = s.db.QueryRow(`SELECT id, what, at FROM rack_undo ORDER BY id DESC LIMIT 1`).Scan(&uid, &what, &at)
	if err == nil {
		undo = Map{"id": uid, "what": what, "at": at}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	return Map{
		"racks":     racks,
		"cables":    cables,
		"undo":      undo,
		"kinds":     defaultKinds,
		"colors":    defaultColors,
		"max_units": defaultMaxU,
	}, nil
}

// AddRack creates a new rack and returns its ID.
func (s *Store) AddRack(name string, units, width int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := saveUndoTx(tx, fmt.Sprintf("Added rack %s", name)); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO racks (name, units, width) VALUES (?, ?, ?)`, name, units, width)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// EditRack updates an existing rack's metadata.
func (s *Store) EditRack(id int64, name string, units, width int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM racks WHERE id = ?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if err := saveUndoTx(tx, fmt.Sprintf("Edited rack %s", name)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE racks SET name = ?, units = ?, width = ? WHERE id = ?`, name, units, width, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteRack removes a rack, its items (CASCADE), and cables attached to those items.
func (s *Store) DeleteRack(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var name string
	if err := tx.QueryRow(`SELECT name FROM racks WHERE id = ?`, id).Scan(&name); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if err := saveUndoTx(tx, fmt.Sprintf("Removed rack %s", name)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rack_cables WHERE a_item IN (SELECT id FROM rack_items WHERE rack_id = ?) OR b_item IN (SELECT id FROM rack_items WHERE rack_id = ?)`, id, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bmcs WHERE host_item_id IN (SELECT id FROM rack_items WHERE rack_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM racks WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddRackItem mounts a new item in a rack.
func (s *Store) AddRackItem(item Map) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rackID := asInt64(item["rack_id"])
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM racks WHERE id = ?`, rackID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	} else if err != nil {
		return 0, err
	}
	if err := saveUndoTx(tx, "Mounted rack item"); err != nil {
		return 0, err
	}

	m := cloneMap(item)
	b, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO rack_items (rack_id, data) VALUES (?, ?)`, rackID, string(b))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	m["id"] = id
	b, err = json.Marshal(m)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE rack_items SET data = ? WHERE id = ?`, string(b), id); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// EditRackItem replaces an existing rack item's fields.
func (s *Store) EditRackItem(id int64, item Map) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var oldRackID int64
	if err := tx.QueryRow(`SELECT rack_id FROM rack_items WHERE id = ?`, id).Scan(&oldRackID); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if err := saveUndoTx(tx, "Updated rack item"); err != nil {
		return err
	}

	m := cloneMap(item)
	m["id"] = id
	rackID := asInt64(m["rack_id"])
	if rackID == 0 {
		rackID = oldRackID
		m["rack_id"] = rackID
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE rack_items SET rack_id = ?, data = ? WHERE id = ?`, rackID, string(b), id); err != nil {
		return err
	}
	return tx.Commit()
}

// SwapRackItems swaps the rack_id, position, side, shelf_id, and slot between two items.
func (s *Store) SwapRackItems(id, otherID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	a, err := getMapTx(tx, `SELECT data FROM rack_items WHERE id = ?`, id)
	if err != nil {
		return err
	}
	b, err := getMapTx(tx, `SELECT data FROM rack_items WHERE id = ?`, otherID)
	if err != nil {
		return err
	}
	if err := saveUndoTx(tx, "Swapped rack items"); err != nil {
		return err
	}

	for _, key := range []string{"rack_id", "position", "side", "shelf_id", "slot"} {
		av, aok := a[key]
		bv, bok := b[key]
		if bok {
			a[key] = bv
		} else {
			delete(a, key)
		}
		if aok {
			b[key] = av
		} else {
			delete(b, key)
		}
	}

	ab, err := json.Marshal(a)
	if err != nil {
		return err
	}
	bb, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE rack_items SET rack_id = ?, data = ? WHERE id = ?`, asInt64(a["rack_id"]), string(ab), id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE rack_items SET rack_id = ?, data = ? WHERE id = ?`, asInt64(b["rack_id"]), string(bb), otherID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteRackItem removes an item and any cables attached to it.
func (s *Store) DeleteRackItem(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM rack_items WHERE id = ?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if err := saveUndoTx(tx, "Unmounted rack item"); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rack_cables WHERE a_item = ? OR b_item = ?`, id, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bmcs WHERE host_item_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rack_items WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddRackCable creates a patch cable in a rack.
func (s *Store) AddRackCable(cable Map) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := saveUndoTx(tx, "Added cable"); err != nil {
		return 0, err
	}
	id, err := insertCableTx(tx, cable)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// EditRackCable updates fields on an existing patch cable.
func (s *Store) EditRackCable(id int64, patch Map) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	c, err := getMapTx(tx, `SELECT data FROM rack_cables WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if err := saveUndoTx(tx, "Edited cable"); err != nil {
		return err
	}

	leaves, _ := patch["leaves"].(bool)
	for _, key := range []string{"color", "label", "media", "speed_mbps", "exit", "a_port", "b_port", "b_item"} {
		if v, ok := patch[key]; ok {
			c[key] = v
		}
	}
	if leaves {
		delete(c, "b_item")
		delete(c, "b_port")
	}
	c["id"] = id

	var bItem any
	if v, ok := c["b_item"]; ok && v != nil {
		bItem = asInt64(v)
	}
	var linkID any
	if v, ok := c["link_id"].(string); ok && v != "" {
		linkID = v
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE rack_cables SET b_item = ?, link_id = ?, data = ? WHERE id = ?`, bItem, linkID, string(b), id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteRackCable removes a patch cable by ID.
func (s *Store) DeleteRackCable(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM rack_cables WHERE id = ?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if err := saveUndoTx(tx, "Removed cable"); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rack_cables WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddRackRoute inserts multiple cables representing a routed link.
func (s *Store) AddRackRoute(cables []Map) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := saveUndoTx(tx, "Routed cable"); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(cables))
	for _, c := range cables {
		id, err := insertCableTx(tx, c)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

// DeleteRackRoute removes all cables associated with a discovered link ID.
func (s *Store) DeleteRackRoute(linkID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := saveUndoTx(tx, "Removed cable route"); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM rack_cables WHERE link_id = ?`, linkID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

type rackSnapshot struct {
	Racks  []Map `json:"racks"`
	Cables []Map `json:"cables"`
}

// UndoRack restores the rack state saved before the specified undo ID.
func (s *Store) UndoRack(id int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var what, raw string
	err = tx.QueryRow(`SELECT what, snapshot FROM rack_undo WHERE id = ?`, id).Scan(&what, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}

	var snap rackSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return "", err
	}

	if _, err := tx.Exec(`DELETE FROM rack_cables`); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM rack_items`); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM racks`); err != nil {
		return "", err
	}

	for _, r := range snap.Racks {
		rid := asInt64(r["id"])
		name, _ := r["name"].(string)
		units := int(asInt64(r["units"]))
		width := int(asInt64(r["width"]))
		if _, err := tx.Exec(`INSERT INTO racks (id, name, units, width) VALUES (?, ?, ?, ?)`, rid, name, units, width); err != nil {
			return "", err
		}
		if items, ok := r["items"].([]any); ok {
			for _, rawItem := range items {
				it, ok := rawItem.(map[string]any)
				if !ok {
					continue
				}
				iid := asInt64(it["id"])
				b, err := json.Marshal(it)
				if err != nil {
					return "", err
				}
				if _, err := tx.Exec(`INSERT INTO rack_items (id, rack_id, data) VALUES (?, ?, ?)`, iid, rid, string(b)); err != nil {
					return "", err
				}
			}
		}
	}

	for _, c := range snap.Cables {
		cid := asInt64(c["id"])
		aItem := asInt64(c["a_item"])
		var bItem any
		if v, ok := c["b_item"]; ok && v != nil {
			bItem = asInt64(v)
		}
		var linkID any
		if v, ok := c["link_id"].(string); ok && v != "" {
			linkID = v
		}
		b, err := json.Marshal(c)
		if err != nil {
			return "", err
		}
		if _, err := tx.Exec(`INSERT INTO rack_cables (id, a_item, b_item, link_id, data) VALUES (?, ?, ?, ?, ?)`, cid, aItem, bItem, linkID, string(b)); err != nil {
			return "", err
		}
	}

	if _, err := tx.Exec(`DELETE FROM rack_undo WHERE id = ?`, id); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return what, nil
}

// --- BMCs ---

type bmcRow struct {
	deviceID     string
	hostDeviceID sql.NullString
	hostItemID   sql.NullInt64
}

func loadBMCRows(q querier) ([]bmcRow, error) {
	rows, err := q.Query(`SELECT device_id, host_device_id, host_item_id FROM bmcs ORDER BY device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []bmcRow
	for rows.Next() {
		var r bmcRow
		if err := rows.Scan(&r.deviceID, &r.hostDeviceID, &r.hostItemID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// BMCs returns all persisted BMC controller-to-host mappings.
func (s *Store) BMCs() ([]Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := loadBMCRows(s.db)
	if err != nil {
		return nil, err
	}
	out := make([]Map, 0, len(rows))
	for _, r := range rows {
		m := Map{"device_id": r.deviceID}
		if r.hostDeviceID.Valid && r.hostDeviceID.String != "" {
			m["host_device_id"] = r.hostDeviceID.String
		}
		if r.hostItemID.Valid && r.hostItemID.Int64 > 0 {
			m["host_item_id"] = r.hostItemID.Int64
		}
		out = append(out, m)
	}
	return out, nil
}

// SetBMC links a controller device to either a host device ID or a host rack item ID.
func (s *Store) SetBMC(deviceID, hostDeviceID string, hostItemID int64) error {
	if deviceID == "" {
		return fmt.Errorf("%w: device id is required", ErrInvalid)
	}
	hasDev := hostDeviceID != ""
	hasItem := hostItemID > 0
	if hasDev == hasItem {
		return fmt.Errorf("%w: provide exactly one of host_device_id or host_item_id", ErrInvalid)
	}
	if hasDev && hostDeviceID == deviceID {
		return fmt.Errorf("%w: device cannot be its own BMC", ErrInvalid)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, deviceID); err != nil {
		return err
	}

	if hasDev {
		if _, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, hostDeviceID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM bmcs WHERE host_device_id = ? AND device_id != ?`, hostDeviceID, deviceID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO bmcs (device_id, host_device_id, host_item_id) VALUES (?, ?, NULL)`, deviceID, hostDeviceID); err != nil {
			return err
		}
	} else {
		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM rack_items WHERE id = ?`, hostItemID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM bmcs WHERE host_item_id = ? AND device_id != ?`, hostItemID, deviceID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO bmcs (device_id, host_device_id, host_item_id) VALUES (?, NULL, ?)`, deviceID, hostItemID); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// ClearBMC removes the BMC mapping for a controller device without deleting either device.
func (s *Store) ClearBMC(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`DELETE FROM bmcs WHERE device_id = ?`, deviceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func attachBMCFields(q querier, devices []Map) error {
	if len(devices) == 0 {
		return nil
	}
	rows, err := loadBMCRows(q)
	if err != nil || len(rows) == 0 {
		return err
	}

	byID := make(map[string]Map, len(devices))
	for _, d := range devices {
		if id, ok := d["id"].(string); ok && id != "" {
			delete(d, "bmc")
			delete(d, "bmc_of")
			byID[id] = d
		}
	}

	fetchDev := func(id string) (Map, bool) {
		if d, ok := byID[id]; ok {
			return d, true
		}
		d, err := getMap(q, `SELECT data FROM devices WHERE id = ?`, id)
		if err != nil {
			return nil, false
		}
		return d, true
	}

	for _, r := range rows {
		// Controller side: set bmc_of.
		if ctl, ok := byID[r.deviceID]; ok {
			if r.hostDeviceID.Valid && r.hostDeviceID.String != "" {
				hid := r.hostDeviceID.String
				if host, hok := fetchDev(hid); hok {
					name, _ := host["name"].(string)
					if name == "" {
						name = hid
					}
					bmcOf := Map{
						"device_id": hid,
						"name":      name,
					}
					if v, ok := host["vendor"].(string); ok && v != "" {
						bmcOf["vendor"] = v
					}
					ctl["bmc_of"] = bmcOf
				}
			} else if r.hostItemID.Valid && r.hostItemID.Int64 > 0 {
				iid := r.hostItemID.Int64
				if it, iok := getMap(q, `SELECT data FROM rack_items WHERE id = ?`, iid); iok == nil {
					name, _ := it["label"].(string)
					if name == "" {
						name, _ = it["model"].(string)
					}
					bmcOf := Map{
						"item_id": iid,
						"name":    name,
					}
					if k, ok := it["kind"].(string); ok && k != "" {
						bmcOf["item_kind"] = k
					}
					if p, ok := it["preset"].(string); ok && p != "" {
						bmcOf["item_preset"] = p
					}
					ctl["bmc_of"] = bmcOf
				}
			}
		}

		// Host side: set bmc.
		if r.hostDeviceID.Valid && r.hostDeviceID.String != "" {
			if host, ok := byID[r.hostDeviceID.String]; ok {
				if ctl, cok := fetchDev(r.deviceID); cok {
					name, _ := ctl["name"].(string)
					if name == "" {
						name = r.deviceID
					}
					status := "unknown"
					if present, ok := ctl["present"].(bool); ok && !present {
						status = "gone"
					} else if st, ok := ctl["status"].(string); ok && (st == "up" || st == "down" || st == "unknown") {
						status = st
					}
					ref := Map{
						"device_id": r.deviceID,
						"name":      name,
						"status":    status,
					}
					if v, ok := ctl["vendor"].(string); ok && v != "" {
						ref["vendor"] = v
					}
					if ip, ok := ctl["mgmt_ip"].(string); ok && ip != "" {
						ref["mgmt_ip"] = ip
					}
					host["bmc"] = ref
				}
			}
		}
	}

	return nil
}

// --- Assets & Warranties ---

const (
	defaultWarrantyWindowDays = 90
	defaultAssetCurrency      = "USD"
)

func evalDateState(dateStr string, today time.Time, windowDays int) (string, *int) {
	if dateStr == "" {
		return "none", nil
	}
	t, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return "none", nil
	}
	days := int(t.Sub(today).Hours() / 24)
	if days < 0 {
		return "ended", &days
	}
	if days <= windowDays {
		return "ending", &days
	}
	return "ok", &days
}

func utcToday() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func validateAssetDate(field, val string) error {
	if val == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", val); err != nil {
		return fmt.Errorf("%w: %s must be YYYY-MM-DD", ErrInvalid, field)
	}
	return nil
}

func buildAssetDTO(id int64, deviceID, warrantyStatus, warrantyUntil, eol, rawData, createdAt, updatedAt string, today time.Time, dev Map) Map {
	var data Map
	_ = json.Unmarshal([]byte(rawData), &data)
	if data == nil {
		data = Map{}
	}

	name, _ := data["name"].(string)
	if name == "" && dev != nil {
		name, _ = dev["name"].(string)
	}
	status, _ := data["status"].(string)
	if status == "" {
		status = "in_use"
	}
	vendor, _ := data["vendor"].(string)
	model, _ := data["model"].(string)
	serial, _ := data["serial"].(string)
	seller, _ := data["seller"].(string)
	purchased, _ := data["purchased"].(string)
	location, _ := data["location"].(string)
	bin, _ := data["bin"].(string)
	note, _ := data["note"].(string)
	quantity := int(asInt64(data["quantity"]))
	if quantity <= 0 {
		quantity = 1
	}

	wState := warrantyStatus
	var wDays *int
	if warrantyUntil != "" {
		wState, wDays = evalDateState(warrantyUntil, today, defaultWarrantyWindowDays)
	} else if wState == "" {
		wState = "none"
	}
	eolState, eolDays := evalDateState(eol, today, defaultWarrantyWindowDays)

	item := Map{
		"id":             id,
		"device_id":      deviceID,
		"name":           name,
		"status":         status,
		"vendor":         vendor,
		"model":          model,
		"serial":         serial,
		"quantity":       quantity,
		"purchased":      purchased,
		"seller":         seller,
		"warranty_until": warrantyUntil,
		"eol":            eol,
		"location":       location,
		"bin":            bin,
		"note":           note,
		"created_at":     createdAt,
		"updated_at":     updatedAt,
		"warranty":       wState,
		"eol_state":      eolState,
	}
	if wDays != nil {
		item["warranty_days"] = *wDays
	}
	if eolDays != nil {
		item["eol_days"] = *eolDays
	}
	if price, ok := data["price_cents"]; ok && price != nil {
		item["price_cents"] = asInt64(price)
	}
	if dev != nil {
		if dn, ok := dev["name"].(string); ok && dn != "" {
			item["device_name"] = dn
		}
		if dk, ok := dev["kind"].(string); ok && dk != "" {
			item["device_kind"] = dk
		}
		if present, ok := dev["present"].(bool); ok && !present {
			item["device_gone"] = true
		}
	}
	return item
}

// Assets returns the AssetsReport DTO matching web/src/api.ts.
func (s *Store) Assets() (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	devs, err := queryMaps(s.db, `SELECT data FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	devByID := make(map[string]Map, len(devs))
	for _, d := range devs {
		if id, ok := d["id"].(string); ok && id != "" {
			devByID[id] = d
		}
	}

	rows, err := s.db.Query(`SELECT rowid, device_id, warranty_status, warranty_until, eol, data, created_at, updated_at FROM assets ORDER BY device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	today := utcToday()
	items := []Map{}
	warranties := []int64{}
	endOfLife := []int64{}
	counts := Map{
		"warranty_active": 0,
		"warranty_ending": 0,
		"warranty_ended":  0,
		"warranty_none":   0,
		"eol_soon":        0,
		"eol_past":        0,
	}
	zeroMoney := func() Map {
		return Map{"cents": int64(0), "count": 0, "units": 0, "unpriced": 0}
	}

	for rows.Next() {
		var (
			id             int64
			deviceID       string
			warrantyStatus string
			warrantyUntil  string
			eol            string
			rawData        string
			createdAt      string
			updatedAt      string
		)
		if err := rows.Scan(&id, &deviceID, &warrantyStatus, &warrantyUntil, &eol, &rawData, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		item := buildAssetDTO(id, deviceID, warrantyStatus, warrantyUntil, eol, rawData, createdAt, updatedAt, today, devByID[deviceID])
		items = append(items, item)

		switch item["warranty"] {
		case "ok":
			counts["warranty_active"] = counts["warranty_active"].(int) + 1
		case "ending":
			counts["warranty_ending"] = counts["warranty_ending"].(int) + 1
			warranties = append(warranties, id)
		case "ended":
			counts["warranty_ended"] = counts["warranty_ended"].(int) + 1
			warranties = append(warranties, id)
		default:
			counts["warranty_none"] = counts["warranty_none"].(int) + 1
		}
		switch item["eol_state"] {
		case "ending":
			counts["eol_soon"] = counts["eol_soon"].(int) + 1
			endOfLife = append(endOfLife, id)
		case "ended":
			counts["eol_past"] = counts["eol_past"].(int) + 1
			endOfLife = append(endOfLife, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return Map{
		"items":                items,
		"totals":               Map{"in_use": zeroMoney(), "spare": zeroMoney(), "owned": zeroMoney(), "retired": zeroMoney(), "all": zeroMoney()},
		"warranties":           warranties,
		"end_of_life":          endOfLife,
		"locations":            []Map{},
		"bins":                 []Map{},
		"untracked":            []Map{},
		"devices":              []Map{},
		"warranty_window_days": defaultWarrantyWindowDays,
		"counts":               counts,
		"currency":             defaultAssetCurrency,
		"today":                today.Format("2006-01-02"),
	}, nil
}

// UpsertAsset creates or updates the asset and warranty record for a device.
func (s *Store) UpsertAsset(input Map) (Map, error) {
	deviceID, _ := input["device_id"].(string)
	if deviceID == "" {
		return nil, fmt.Errorf("%w: device_id is required", ErrInvalid)
	}

	status, _ := input["status"].(string)
	switch status {
	case "", "in_use", "spare", "retired":
		if status == "" {
			status = "in_use"
		}
	default:
		return nil, fmt.Errorf("%w: invalid status %q", ErrInvalid, status)
	}

	warrantyUntil, _ := input["warranty_until"].(string)
	if err := validateAssetDate("warranty_until", warrantyUntil); err != nil {
		return nil, err
	}
	eol, _ := input["eol"].(string)
	if err := validateAssetDate("eol", eol); err != nil {
		return nil, err
	}

	warrantyStatus, _ := input["warranty"].(string)
	switch warrantyStatus {
	case "", "none", "ok", "ending", "ended":
		if warrantyStatus == "" {
			warrantyStatus = "none"
		}
	default:
		return nil, fmt.Errorf("%w: invalid warranty status %q", ErrInvalid, warrantyStatus)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	dev, err := getMapTx(tx, `SELECT data FROM devices WHERE id = ?`, deviceID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	createdAt := now
	var existingRaw string
	err = tx.QueryRow(`SELECT data, created_at FROM assets WHERE device_id = ?`, deviceID).Scan(&existingRaw, &createdAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	data := Map{}
	if existingRaw != "" {
		_ = json.Unmarshal([]byte(existingRaw), &data)
	}
	for _, field := range []string{"name", "vendor", "model", "serial", "quantity", "purchased", "price_cents", "seller", "location", "bin", "note"} {
		if v, ok := input[field]; ok {
			if v == nil {
				delete(data, field)
			} else {
				data[field] = v
			}
		}
	}
	data["status"] = status

	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	rawData := string(b)

	if _, err := tx.Exec(`
		INSERT INTO assets (device_id, warranty_status, warranty_until, eol, data, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			warranty_status = excluded.warranty_status,
			warranty_until = excluded.warranty_until,
			eol = excluded.eol,
			data = excluded.data,
			updated_at = excluded.updated_at
	`, deviceID, warrantyStatus, warrantyUntil, eol, rawData, createdAt, now); err != nil {
		return nil, err
	}

	var id int64
	if err := tx.QueryRow(`SELECT rowid FROM assets WHERE device_id = ?`, deviceID).Scan(&id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return buildAssetDTO(id, deviceID, warrantyStatus, warrantyUntil, eol, rawData, createdAt, now, utcToday(), dev), nil
}

// DeleteAsset removes the asset record for a device.
func (s *Store) DeleteAsset(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`DELETE FROM assets WHERE device_id = ?`, deviceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- UI Settings ---

// Settings returns the persisted UI settings with defaults.
func (s *Store) Settings() (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	defaults := Map{
		"default_page": "map",
		"start_page":   "map",
		"nav":          []string{"map", "racks"},
	}
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = 'ui'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	if err != nil {
		return nil, err
	}
	var out Map
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return defaults, nil
	}
	for k, v := range defaults {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	return out, nil
}

// SaveSettings merges patch into the persisted UI settings.
func (s *Store) SaveSettings(patch Map) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := Map{
		"default_page": "map",
		"start_page":   "map",
		"nav":          []string{"map", "racks"},
	}
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key = 'ui'`).Scan(&raw); err == nil {
		_ = json.Unmarshal([]byte(raw), &current)
	}
	for k, v := range patch {
		current[k] = v
	}
	if dp, ok := current["default_page"]; ok {
		current["start_page"] = dp
	}
	b, err := json.Marshal(current)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT OR REPLACE INTO settings (key, value) VALUES ('ui', ?)`, string(b))
	return err
}

// --- Custom Gear ---

// ListCustomGear returns all user-defined gear models persisted in SQLite.
func (s *Store) ListCustomGear() ([]gear.Gear, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT slug, data FROM custom_gear ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []gear.Gear{}
	for rows.Next() {
		var slug, raw string
		if err := rows.Scan(&slug, &raw); err != nil {
			return nil, err
		}
		var own gear.OwnGear
		if err := json.Unmarshal([]byte(raw), &own); err != nil {
			return nil, err
		}
		g, err := gear.Build("my/"+slug, own, true)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetCustomGear returns a custom gear model with both Gear and OwnGear fields for copying/editing.
func (s *Store) GetCustomGear(slug string) (gear.GearCopy, error) {
	if err := gear.ValidateSlug(slug); err != nil {
		return gear.GearCopy{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var raw string
	err := s.db.QueryRow(`SELECT data FROM custom_gear WHERE slug = ?`, slug).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return gear.GearCopy{}, ErrNotFound
	}
	if err != nil {
		return gear.GearCopy{}, err
	}
	var own gear.OwnGear
	if err := json.Unmarshal([]byte(raw), &own); err != nil {
		return gear.GearCopy{}, err
	}
	gc, err := gear.BuildCopy("my/"+slug, own, true)
	if err != nil {
		return gear.GearCopy{}, err
	}
	return gc, nil
}

// SaveCustomGear validates and persists a custom gear model under slug.
func (s *Store) SaveCustomGear(slug string, own gear.OwnGear) (gear.Gear, error) {
	if err := gear.ValidateSlug(slug); err != nil {
		return gear.Gear{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	norm := gear.NormalizeOwn(own)
	g, err := gear.Build("my/"+slug, norm, true)
	if err != nil {
		return gear.Gear{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	b, err := json.Marshal(norm)
	if err != nil {
		return gear.Gear{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.Exec(
		`INSERT OR REPLACE INTO custom_gear (slug, data, updated_at) VALUES (?, ?, ?)`,
		slug, string(b), now,
	); err != nil {
		return gear.Gear{}, err
	}
	return g, nil
}

// DeleteCustomGear removes a custom gear model by slug.
func (s *Store) DeleteCustomGear(slug string) error {
	if err := gear.ValidateSlug(slug); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`DELETE FROM custom_gear WHERE slug = ?`, slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- helpers ---

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

func saveUndoTx(tx *sql.Tx, what string) error {
	racks, cables, err := loadRackData(tx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(rackSnapshot{Racks: racks, Cables: cables})
	if err != nil {
		return err
	}
	var nextID int64 = 1
	_ = tx.QueryRow(`SELECT COALESCE(MAX(id), 0) + 1 FROM rack_undo`).Scan(&nextID)
	if _, err := tx.Exec(`DELETE FROM rack_undo`); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO rack_undo (id, what, at, snapshot) VALUES (?, ?, ?, ?)`,
		nextID, what, time.Now().UTC().Format(time.RFC3339), string(b))
	return err
}

func loadRackData(q querier) ([]Map, []Map, error) {
	rows, err := q.Query(`SELECT id, name, units, width FROM racks ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	racks := []Map{}
	byID := map[int64]Map{}
	for rows.Next() {
		var id int64
		var name string
		var units, width int
		if err := rows.Scan(&id, &name, &units, &width); err != nil {
			return nil, nil, err
		}
		r := Map{"id": id, "name": name, "units": units, "width": width, "items": []Map{}}
		racks = append(racks, r)
		byID[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	itemRows, err := q.Query(`SELECT rack_id, data FROM rack_items ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var rackID int64
		var raw string
		if err := itemRows.Scan(&rackID, &raw); err != nil {
			return nil, nil, err
		}
		var item Map
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, nil, err
		}
		if r, ok := byID[rackID]; ok {
			r["items"] = append(r["items"].([]Map), item)
		}
	}
	if err := itemRows.Err(); err != nil {
		return nil, nil, err
	}

	cables, err := queryMaps(q, `SELECT data FROM rack_cables ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	return racks, cables, nil
}

func insertCableTx(tx *sql.Tx, cable Map) (int64, error) {
	m := cloneMap(cable)
	aItem := asInt64(m["a_item"])
	var bItem any
	if v, ok := m["b_item"]; ok && v != nil {
		bItem = asInt64(v)
	}
	var linkID any
	if v, ok := m["link_id"].(string); ok && v != "" {
		linkID = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO rack_cables (a_item, b_item, link_id, data) VALUES (?, ?, ?, ?)`, aItem, bItem, linkID, string(b))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	m["id"] = id
	b, err = json.Marshal(m)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE rack_cables SET data = ? WHERE id = ?`, string(b), id); err != nil {
		return 0, err
	}
	return id, nil
}

func upsertJSON(q querier, query, id string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = q.Exec(query, id, string(b))
	return err
}

func getMap(q querier, query string, args ...any) (Map, error) {
	var raw string
	err := q.QueryRow(query, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var m Map
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	return m, nil
}

func getMapTx(tx *sql.Tx, query string, args ...any) (Map, error) {
	return getMap(tx, query, args...)
}

func queryMaps(q querier, query string, args ...any) ([]Map, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Map{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m Map
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func queryMapsTx(tx *sql.Tx, query string, args ...any) ([]Map, error) {
	return queryMaps(tx, query, args...)
}

func cloneMap(src Map) Map {
	out := make(Map, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return 0
	}
}

func asStringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		out := make([]string, len(s))
		copy(out, s)
		return out
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return []string{}
	}
}

func newID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}
