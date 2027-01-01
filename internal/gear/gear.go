// Package gear handles custom hardware definitions, socket layout building,
// validation, and optional NetBox device-type catalog lookups.
package gear

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalid is returned when a gear definition or slug is invalid.
var ErrInvalid = errors.New("invalid gear")

// ErrNotFound is returned when a requested gear model or catalog entry does not exist.
var ErrNotFound = errors.New("gear not found")

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,59}$`)

var validMounts = map[string]bool{
	"rack19": true,
	"rack10": true,
	"desk":   true,
	"wall":   true,
	"board":  true,
}

// OwnGroup describes a block of equal sockets in a custom gear definition.
type OwnGroup struct {
	Type    string   `json:"type,omitempty"`
	Slot    string   `json:"slot,omitempty"`
	Speed   string   `json:"speed,omitempty"`
	Count   int      `json:"count,omitempty"`
	Rows    int      `json:"rows,omitempty"`
	Order   string   `json:"order,omitempty"`
	Start   int      `json:"start,omitempty"`
	Key     int      `json:"key,omitempty"`
	Label   string   `json:"label,omitempty"`
	Labels  []string `json:"labels,omitempty"`
	Titles  []string `json:"titles,omitempty"`
	Role    string   `json:"role,omitempty"`
	PoE     string   `json:"poe,omitempty"`
	Shared  bool     `json:"shared,omitempty"`
	Below   bool     `json:"below,omitempty"`
	Break   bool     `json:"break,omitempty"`
	Gap     float64  `json:"gap,omitempty"`
	Cluster int      `json:"cluster,omitempty"`
}

// OwnFace describes one side of a custom device as submitted by the user.
type OwnFace struct {
	Checked bool       `json:"checked"`
	Groups  []OwnGroup `json:"groups"`
}

// BaySet describes drive bay configurations on a device.
type BaySet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Sets []struct {
		Side  string `json:"side"`
		Size  string `json:"size"`
		Count int    `json:"count"`
		Rows  int    `json:"rows,omitempty"`
	} `json:"sets"`
}

// GearSlot describes an expansion slot on a device.
type GearSlot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Part string `json:"part,omitempty"`
}

// OwnGear is the user-authored gear payload sent to /api/gear/preview and /api/gear/my/{slug}.
type OwnGear struct {
	Brand    string     `json:"brand"`
	Model    string     `json:"model"`
	Name     string     `json:"name,omitempty"`
	Category string     `json:"category"`
	Kind     string     `json:"kind"`
	U        float64    `json:"u"`
	MM       []float64  `json:"mm,omitempty"`
	Mount    string     `json:"mount"`
	Watts    float64    `json:"watts,omitempty"`
	VA       float64    `json:"va,omitempty"`
	PoE      float64    `json:"poe,omitempty"`
	Bays     []BaySet   `json:"bays,omitempty"`
	Slots    []GearSlot `json:"slots,omitempty"`
	Front    *OwnFace   `json:"front,omitempty"`
	Rear     *OwnFace   `json:"rear,omitempty"`
	Side     *OwnFace   `json:"side,omitempty"`
}

// Socket is a placed port on a GearSide.
type Socket struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Title  string `json:"title,omitempty"`
	Type   string `json:"type"`
	Speed  string `json:"speed,omitempty"`
	PoE    string `json:"poe,omitempty"`
	Role   string `json:"role,omitempty"`
	Shared bool   `json:"shared,omitempty"`
	Row    int    `json:"row"`
	Col    int    `json:"col"`
}

// SocketBlock is a laid-out group of sockets on one line of a GearSide.
type SocketBlock struct {
	Rows    int      `json:"rows"`
	Cols    int      `json:"cols"`
	Gap     float64  `json:"gap,omitempty"`
	Cluster int      `json:"cluster,omitempty"`
	Slot    string   `json:"slot,omitempty"`
	Ports   []Socket `json:"ports"`
}

// GearSide is a rendered device side consisting of lines of SocketBlocks.
type GearSide struct {
	Checked bool            `json:"checked"`
	Lines   [][]SocketBlock `json:"lines"`
}

// GearFaces groups the rendered sides of a Gear model.
type GearFaces struct {
	Front *GearSide `json:"front,omitempty"`
	Rear  *GearSide `json:"rear,omitempty"`
	Side  *GearSide `json:"side,omitempty"`
}

// Gear is the server-built hardware model matching web/src/gear.ts.
type Gear struct {
	ID       string     `json:"id"`
	Brand    string     `json:"brand"`
	Model    string     `json:"model"`
	Name     string     `json:"name,omitempty"`
	Category string     `json:"category"`
	Kind     string     `json:"kind"`
	NetBox   string     `json:"netbox,omitempty"`
	U        float64    `json:"u"`
	MM       []float64  `json:"mm,omitempty"`
	Mount    string     `json:"mount"`
	Watts    float64    `json:"watts,omitempty"`
	VA       float64    `json:"va,omitempty"`
	PoE      float64    `json:"poe,omitempty"`
	Bays     []BaySet   `json:"bays,omitempty"`
	Slots    []GearSlot `json:"slots,omitempty"`
	Source   string     `json:"source,omitempty"`
	Faces    GearFaces  `json:"faces"`
	Own      bool       `json:"own,omitempty"`
}

// GearPart is an optional modular card fitting into a GearSlot.
type GearPart struct {
	ID     string       `json:"id"`
	Brand  string       `json:"brand,omitempty"`
	Name   string       `json:"name"`
	Fits   string       `json:"fits"`
	Watts  float64      `json:"watts,omitempty"`
	Block  *SocketBlock `json:"block,omitempty"`
	Source string       `json:"source,omitempty"`
}

// GearCopy combines Gear and OwnGear fields for GET /api/gear/copy.
type GearCopy struct {
	Gear
	Front *OwnFace `json:"front,omitempty"`
	Rear  *OwnFace `json:"rear,omitempty"`
	Side  *OwnFace `json:"side,omitempty"`
}

// CatalogEntry represents a search result from the NetBox device-type catalog.
type CatalogEntry struct {
	Slug         string  `json:"slug"`
	Manufacturer string  `json:"manufacturer"`
	Model        string  `json:"model"`
	PartNumber   string  `json:"part_number,omitempty"`
	UHeight      float64 `json:"u_height"`
	Ports        int     `json:"ports"`
}

// ValidateSlug checks that a custom gear or NetBox slug is safe and well-formed.
func ValidateSlug(slug string) error {
	if !slugRe.MatchString(slug) {
		return fmt.Errorf("%w: invalid slug %q (use lowercase letters, digits, and hyphens, max 60 chars)", ErrInvalid, slug)
	}
	return nil
}

// NormalizeOwn cleans up an OwnGear definition before saving or building.
func NormalizeOwn(own OwnGear) OwnGear {
	own.Brand = strings.TrimSpace(own.Brand)
	own.Model = strings.TrimSpace(own.Model)
	own.Name = strings.TrimSpace(own.Name)
	if own.Mount == "" {
		own.Mount = "rack19"
	}
	if own.Kind == "" {
		own.Kind = "other"
	}
	if own.Category == "" {
		own.Category = categoryForKind(own.Kind)
	}
	if !strings.HasPrefix(own.Mount, "rack") {
		own.U = 0
	}
	hasMM := false
	for _, v := range own.MM {
		if v > 0 {
			hasMM = true
			break
		}
	}
	if !hasMM {
		own.MM = nil
	}
	patch := own.Kind == "patch"
	own.Front = normalizeFace(own.Front, patch)
	if patch {
		own.Rear = nil
	} else {
		own.Rear = normalizeFace(own.Rear, false)
	}
	own.Side = normalizeFace(own.Side, patch)
	return own
}

func normalizeFace(f *OwnFace, patch bool) *OwnFace {
	if f == nil || len(f.Groups) == 0 {
		return nil
	}
	groups := make([]OwnGroup, len(f.Groups))
	for i, g := range f.Groups {
		if g.Slot == "" {
			if patch && g.Role == "" && (g.Type == "rj45" || g.Type == "lc") {
				g.Role = "patch"
			} else if !patch && g.Role == "patch" {
				g.Role = ""
			}
			if g.Count == 0 {
				g.Count = 1
			}
		}
		groups[i] = g
	}
	return &OwnFace{Checked: f.Checked, Groups: groups}
}

// Build validates own and computes the rendered Gear with placed sockets.
// When requireIdentity is false (used for live previews), Brand/Model may be empty.
func Build(id string, own OwnGear, requireIdentity bool) (Gear, error) {
	own = NormalizeOwn(own)
	if !validMounts[own.Mount] {
		return Gear{}, fmt.Errorf("%w: invalid mount %q", ErrInvalid, own.Mount)
	}
	if requireIdentity {
		if own.Brand == "" {
			return Gear{}, fmt.Errorf("%w: brand is required", ErrInvalid)
		}
		if len(own.Brand) > 60 {
			return Gear{}, fmt.Errorf("%w: brand must be at most 60 characters", ErrInvalid)
		}
		if own.Model == "" {
			return Gear{}, fmt.Errorf("%w: model is required", ErrInvalid)
		}
		if len(own.Model) > 60 {
			return Gear{}, fmt.Errorf("%w: model must be at most 60 characters", ErrInvalid)
		}
	}
	if strings.HasPrefix(own.Mount, "rack") {
		if own.U == 0 && !requireIdentity {
			own.U = 1
		}
		if own.U < 0.5 || own.U > 50 {
			return Gear{}, fmt.Errorf("%w: rack units must be between 0.5 and 50", ErrInvalid)
		}
	}

	var counters keyCounters
	faces := GearFaces{}
	var err error
	if faces.Front, err = buildSide(own.Front, &counters); err != nil {
		return Gear{}, fmt.Errorf("front: %w", err)
	}
	if faces.Rear, err = buildSide(own.Rear, &counters); err != nil {
		return Gear{}, fmt.Errorf("rear: %w", err)
	}
	if faces.Side, err = buildSide(own.Side, &counters); err != nil {
		return Gear{}, fmt.Errorf("side: %w", err)
	}

	g := Gear{
		ID:       id,
		Brand:    own.Brand,
		Model:    own.Model,
		Name:     own.Name,
		Category: own.Category,
		Kind:     own.Kind,
		U:        own.U,
		MM:       own.MM,
		Mount:    own.Mount,
		Watts:    own.Watts,
		VA:       own.VA,
		PoE:      own.PoE,
		Bays:     own.Bays,
		Slots:    own.Slots,
		Faces:    faces,
		Own:      strings.HasPrefix(id, "my/"),
	}
	return g, nil
}

// BuildCopy builds a GearCopy preserving the original OwnGear faces for editing/copying.
func BuildCopy(id string, own OwnGear, requireIdentity bool) (GearCopy, error) {
	norm := NormalizeOwn(own)
	g, err := Build(id, norm, requireIdentity)
	if err != nil {
		return GearCopy{}, err
	}
	return GearCopy{
		Gear:  g,
		Front: norm.Front,
		Rear:  norm.Rear,
		Side:  norm.Side,
	}, nil
}

type keyCounters struct {
	prefix map[string]int
	label  int
}

func (c *keyCounters) nextKey(prefix string) string {
	if c.prefix == nil {
		c.prefix = map[string]int{}
	}
	c.prefix[prefix]++
	return fmt.Sprintf("%s%d", prefix, c.prefix[prefix])
}

func keyPrefix(g OwnGroup) string {
	if g.Role == "mgmt" {
		return "bmc"
	}
	switch g.Type {
	case "sfp", "sfp+", "sfp28", "qsfp+", "qsfp28":
		return "s"
	case "c13", "c19", "nema-5-15r", "nema-5-20r", "schuko", "bs1363":
		return "o"
	case "c14", "c20", "c8", "dc", "cord":
		return "in"
	case "console-rj45", "console-usb", "console-db9", "console-rj12":
		return "c"
	case "usb-a", "usb-b", "usb-c", "usb-micro":
		return "u"
	default:
		return "p"
	}
}

func buildSide(f *OwnFace, counters *keyCounters) (*GearSide, error) {
	if f == nil || len(f.Groups) == 0 {
		return nil, nil
	}
	var lines [][]SocketBlock
	var cur []SocketBlock
	for i, g := range f.Groups {
		if i > 0 && g.Break && len(cur) > 0 {
			lines = append(lines, cur)
			cur = nil
		}
		block, err := buildBlock(g, counters)
		if err != nil {
			return nil, fmt.Errorf("group %d: %w", i+1, err)
		}
		cur = append(cur, block)
	}
	if len(cur) > 0 {
		lines = append(lines, cur)
	}
	return &GearSide{Checked: f.Checked, Lines: lines}, nil
}

func buildBlock(g OwnGroup, counters *keyCounters) (SocketBlock, error) {
	if g.Slot != "" {
		return SocketBlock{
			Slot:  g.Slot,
			Gap:   g.Gap,
			Rows:  1,
			Cols:  1,
			Ports: []Socket{},
		}, nil
	}
	if strings.TrimSpace(g.Type) == "" {
		return SocketBlock{}, fmt.Errorf("%w: socket type is required", ErrInvalid)
	}
	count := g.Count
	if count == 0 {
		count = 1
	}
	if count < 1 || count > 256 {
		return SocketBlock{}, fmt.Errorf("%w: port count must be between 1 and 256", ErrInvalid)
	}
	rows := g.Rows
	if rows == 0 {
		rows = 1
	}
	if rows < 1 || rows > 8 {
		return SocketBlock{}, fmt.Errorf("%w: rows must be between 1 and 8", ErrInvalid)
	}
	if g.Start < 0 || g.Start > 9999 {
		return SocketBlock{}, fmt.Errorf("%w: start number must be between 1 and 9999", ErrInvalid)
	}

	cols := (count + rows - 1) / rows
	prefix := keyPrefix(g)
	if prefix == "p" && g.Key > 0 {
		counters.prefix["p"] = g.Key - 1
	}
	labelNum := g.Start
	if labelNum == 0 {
		labelNum = counters.label + 1
	}

	ports := make([]Socket, 0, count)
	for i := 0; i < count; i++ {
		var row, col int
		switch {
		case rows > 1 && g.Order == "even-top":
			col = i / rows
			row = rows - 1 - (i % rows)
		case rows > 1 && g.Order == "sequential":
			row = i / cols
			col = i % cols
		case rows > 1:
			// Default "odd-top": column-major top-to-bottom.
			col = i / rows
			row = i % rows
		case g.Order == "descending":
			row = 0
			col = count - 1 - i
		default:
			row = 0
			col = i
		}

		label := strconv.Itoa(labelNum + i)
		if i < len(g.Labels) && g.Labels[i] != "" {
			label = g.Labels[i]
		} else if count == 1 && g.Label != "" {
			label = g.Label
		}
		var title string
		if i < len(g.Titles) {
			title = g.Titles[i]
		}

		var key string
		if prefix == "bmc" && count == 1 && counters.prefix["bmc"] == 0 {
			counters.prefix["bmc"] = 1
			key = "bmc"
		} else {
			key = counters.nextKey(prefix)
		}

		ports = append(ports, Socket{
			Key:    key,
			Label:  label,
			Title:  title,
			Type:   g.Type,
			Speed:  g.Speed,
			PoE:    g.PoE,
			Role:   g.Role,
			Shared: g.Shared,
			Row:    row,
			Col:    col,
		})
	}
	if prefix == "p" || prefix == "s" {
		counters.label = labelNum + count - 1
	}

	return SocketBlock{
		Rows:    rows,
		Cols:    cols,
		Gap:     g.Gap,
		Cluster: g.Cluster,
		Ports:   ports,
	}, nil
}

func categoryForKind(kind string) string {
	switch kind {
	case "switch", "router":
		return "network"
	case "server":
		return "servers"
	case "storage":
		return "storage"
	case "computer":
		return "computers"
	case "ups", "pdu", "battery":
		return "power"
	case "patch":
		return "cabling"
	case "kvm", "console":
		return "console"
	default:
		return "other"
	}
}
