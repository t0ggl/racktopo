package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/t0ggl/racktopo/internal/store"
)

type rackItemRef struct {
	ID       int64
	RackName string
	Position int64
	Height   int64
	DeviceID string
	Name     string
}

type cableRow struct {
	From      string
	FromPort  string
	To        string
	ToPort    string
	Color     string
	Label     string
	Media     string
	SpeedMbps int64
}

type portRow struct {
	Device    string
	Rack      string
	Unit      string
	Port      string
	Connected string
	Color     string
	Label     string
	SpeedMbps int64
	Source    string
}

type exportSnapshot struct {
	devices   []store.Map
	deviceBy  map[string]store.Map
	itemBy    map[int64]rackItemRef
	itemByDev map[string]rackItemRef
	cables    []cableRow
	ports     []portRow
}

func buildExportSnapshot(s *store.Store, filterDevice string) (*exportSnapshot, error) {
	devices, err := s.Devices()
	if err != nil {
		return nil, err
	}
	deviceBy := make(map[string]store.Map, len(devices))
	for _, d := range devices {
		if id, _ := d["id"].(string); id != "" {
			deviceBy[id] = d
		}
	}
	if filterDevice != "" {
		if _, ok := deviceBy[filterDevice]; !ok {
			return nil, store.ErrNotFound
		}
	}

	topo, err := s.Topology()
	if err != nil {
		return nil, err
	}
	racksDTO, err := s.Racks()
	if err != nil {
		return nil, err
	}

	itemBy := map[int64]rackItemRef{}
	itemByDev := map[string]rackItemRef{}
	if racks, ok := racksDTO["racks"].([]store.Map); ok {
		for _, r := range racks {
			rname := strField(r, "name")
			items, _ := r["items"].([]store.Map)
			for _, it := range items {
				id := intField(it, "id")
				devID := strField(it, "device_id")
				name := strField(it, "label")
				if name == "" && devID != "" {
					name = strField(deviceBy[devID], "name")
				}
				if name == "" {
					name = strField(it, "model")
				}
				if name == "" {
					name = fmt.Sprintf("item-%d", id)
				}
				ref := rackItemRef{
					ID:       id,
					RackName: rname,
					Position: intField(it, "position"),
					Height:   intField(it, "height"),
					DeviceID: devID,
					Name:     name,
				}
				itemBy[id] = ref
				if devID != "" {
					itemByDev[devID] = ref
				}
			}
		}
	}

	var cables []cableRow
	var ports []portRow

	if rawCables, ok := racksDTO["cables"].([]store.Map); ok {
		for _, c := range rawCables {
			aID := intField(c, "a_item")
			aRef := itemBy[aID]
			aPort := strField(c, "a_port")
			var bRef rackItemRef
			var bPort, toName string
			hasB := false
			if bv, exists := c["b_item"]; exists && bv != nil {
				bID := asInt64Any(bv)
				if bID != 0 {
					bRef = itemBy[bID]
					bPort = strField(c, "b_port")
					toName = bRef.Name
					hasB = true
				}
			}
			if !hasB {
				toName = strField(c, "exit")
				if toName == "" {
					toName = "external"
				}
			}

			if filterDevice != "" && aRef.DeviceID != filterDevice && (!hasB || bRef.DeviceID != filterDevice) {
				continue
			}

			cr := cableRow{
				From:      aRef.Name,
				FromPort:  aPort,
				To:        toName,
				ToPort:    bPort,
				Color:     strField(c, "color"),
				Label:     strField(c, "label"),
				Media:     strField(c, "media"),
				SpeedMbps: intField(c, "speed_mbps"),
			}
			cables = append(cables, cr)

			if filterDevice == "" || aRef.DeviceID == filterDevice {
				conn := toName
				if bPort != "" {
					conn = toName + ":" + bPort
				}
				ports = append(ports, portRow{
					Device:    aRef.Name,
					Rack:      aRef.RackName,
					Unit:      unitSpan(aRef.Position, aRef.Height),
					Port:      aPort,
					Connected: conn,
					Color:     cr.Color,
					Label:     cr.Label,
					SpeedMbps: cr.SpeedMbps,
					Source:    "cable",
				})
			}
			if hasB && (filterDevice == "" || bRef.DeviceID == filterDevice) {
				conn := aRef.Name
				if aPort != "" {
					conn = aRef.Name + ":" + aPort
				}
				ports = append(ports, portRow{
					Device:    bRef.Name,
					Rack:      bRef.RackName,
					Unit:      unitSpan(bRef.Position, bRef.Height),
					Port:      bPort,
					Connected: conn,
					Color:     cr.Color,
					Label:     cr.Label,
					SpeedMbps: cr.SpeedMbps,
					Source:    "cable",
				})
			}
		}
	}

	// Include discovered/manual topology links in the port map.
	if links, ok := topo["links"].([]store.Map); ok {
		for _, l := range links {
			a, _ := l["a"].(map[string]any)
			b, _ := l["b"].(map[string]any)
			aid := strField(a, "device_id")
			bid := strField(b, "device_id")
			if filterDevice != "" && aid != filterDevice && bid != filterDevice {
				continue
			}
			aIf := strField(a, "interface")
			bIf := strField(b, "interface")
			aName := devDisplayName(deviceBy, aid)
			bName := devDisplayName(deviceBy, bid)
			speed := intField(l, "speed_mbps")
			src := strField(l, "source")

			if filterDevice == "" || aid == filterDevice {
				ref := itemByDev[aid]
				ports = append(ports, portRow{
					Device:    aName,
					Rack:      ref.RackName,
					Unit:      unitSpan(ref.Position, ref.Height),
					Port:      aIf,
					Connected: joinPort(bName, bIf),
					SpeedMbps: speed,
					Source:    src,
				})
			}
			if filterDevice == "" || bid == filterDevice {
				ref := itemByDev[bid]
				ports = append(ports, portRow{
					Device:    bName,
					Rack:      ref.RackName,
					Unit:      unitSpan(ref.Position, ref.Height),
					Port:      bIf,
					Connected: joinPort(aName, aIf),
					SpeedMbps: speed,
					Source:    src,
				})
			}
		}
	}

	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Device != ports[j].Device {
			return ports[i].Device < ports[j].Device
		}
		if ports[i].Port != ports[j].Port {
			return ports[i].Port < ports[j].Port
		}
		return ports[i].Source < ports[j].Source
	})

	return &exportSnapshot{
		devices:   devices,
		deviceBy:  deviceBy,
		itemBy:    itemBy,
		itemByDev: itemByDev,
		cables:    cables,
		ports:     ports,
	}, nil
}

func handlePortMapExport(w http.ResponseWriter, r *http.Request, s *store.Store) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "cables" && format != "pdf" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported format; expected csv, cables, or pdf"})
		return
	}
	deviceID := strings.TrimSpace(r.URL.Query().Get("device"))

	snap, err := buildExportSnapshot(s, deviceID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	suffix := ""
	if deviceID != "" {
		suffix = "-" + safeFilename(deviceID)
	}

	switch format {
	case "csv":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write([]string{"Device", "Rack", "Unit", "Port", "Connected To", "Color", "Label", "Speed (Mbps)", "Source"})
		for _, p := range snap.ports {
			_ = cw.Write([]string{p.Device, p.Rack, p.Unit, p.Port, p.Connected, p.Color, p.Label, speedStr(p.SpeedMbps), p.Source})
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="portmap%s.csv"`, suffix))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())

	case "cables":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write([]string{"From", "From Port", "To", "To Port", "Color", "Label", "Media", "Speed (Mbps)"})
		for _, c := range snap.cables {
			_ = cw.Write([]string{c.From, c.FromPort, c.To, c.ToPort, c.Color, c.Label, c.Media, speedStr(c.SpeedMbps)})
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="cables%s.csv"`, suffix))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())

	case "pdf":
		title := "RackTopo Port Map"
		if deviceID != "" {
			title = fmt.Sprintf("RackTopo Port Map - %s", devDisplayName(snap.deviceBy, deviceID))
		}
		lines := []string{
			title,
			strings.Repeat("=", len(title)),
			fmt.Sprintf("Totals: %d cable(s), %d port entry/entries", len(snap.cables), len(snap.ports)),
			"",
			"CABLES",
			strings.Repeat("-", 72),
		}
		if len(snap.cables) == 0 {
			lines = append(lines, "(none)")
		} else {
			for _, c := range snap.cables {
				line := fmt.Sprintf("%s -> %s", joinPort(c.From, c.FromPort), joinPort(c.To, c.ToPort))
				var meta []string
				if c.Color != "" {
					meta = append(meta, c.Color)
				}
				if c.Media != "" {
					meta = append(meta, c.Media)
				}
				if c.SpeedMbps > 0 {
					meta = append(meta, fmt.Sprintf("%d Mbps", c.SpeedMbps))
				}
				if c.Label != "" {
					meta = append(meta, c.Label)
				}
				if len(meta) > 0 {
					line += "  [" + strings.Join(meta, ", ") + "]"
				}
				lines = append(lines, line)
			}
		}
		lines = append(lines, "", "PORT BY PORT", strings.Repeat("-", 72))
		if len(snap.ports) == 0 {
			lines = append(lines, "(none)")
		} else {
			for _, p := range snap.ports {
				loc := p.Rack
				if p.Unit != "" {
					if loc != "" {
						loc += " " + p.Unit
					} else {
						loc = p.Unit
					}
				}
				line := fmt.Sprintf("%-20s -> %-24s (%s)", joinPort(p.Device, p.Port), p.Connected, p.Source)
				if loc != "" {
					line += "  @" + loc
				}
				lines = append(lines, line)
			}
		}

		pdf := renderTextPDF(lines)
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="portmap%s.pdf"`, suffix))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pdf)
	}
}

func handleDevicesExport(w http.ResponseWriter, s *store.Store, format string) {
	if format != "csv" && format != "md" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported format; expected csv or md"})
		return
	}

	snap, err := buildExportSnapshot(s, "")
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Build a quick lookup of switch/uplink connections per device.
	connByDev := map[string][]string{}
	for _, p := range snap.ports {
		if p.Connected != "" {
			connByDev[p.Device] = append(connByDev[p.Device], p.Connected)
		}
	}

	headers := []string{"Name", "Kind", "Vendor", "Model", "Serial", "Addresses", "Rack", "Unit", "Status", "Switch Port"}
	rows := make([][]string, 0, len(snap.devices))
	for _, d := range snap.devices {
		id := strField(d, "id")
		name := strField(d, "name")
		if name == "" {
			name = id
		}
		model := strField(d, "model")
		if model == "" {
			model = strField(d, "model_name")
		}
		addrs := deviceAddresses(d)
		ref := snap.itemByDev[id]
		switchPort := ""
		if conns := connByDev[name]; len(conns) > 0 {
			switchPort = conns[0]
		}
		rows = append(rows, []string{
			name,
			strField(d, "kind"),
			strField(d, "vendor"),
			model,
			strField(d, "serial"),
			strings.Join(addrs, "; "),
			ref.RackName,
			unitSpan(ref.Position, ref.Height),
			strField(d, "status"),
			switchPort,
		})
	}

	switch format {
	case "csv":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write(headers)
		for _, row := range rows {
			_ = cw.Write(row)
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="devices.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())

	case "md":
		var b strings.Builder
		b.WriteString("| " + strings.Join(headers, " | ") + " |\n")
		seps := make([]string, len(headers))
		for i := range seps {
			seps[i] = "---"
		}
		b.WriteString("| " + strings.Join(seps, " | ") + " |\n")
		for _, row := range rows {
			esc := make([]string, len(row))
			for i, cell := range row {
				esc[i] = strings.ReplaceAll(cell, "|", `\|`)
			}
			b.WriteString("| " + strings.Join(esc, " | ") + " |\n")
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="devices.md"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(b.String()))
	}
}

// renderTextPDF builds a minimal valid PDF 1.4 document with Courier monospace text.
func renderTextPDF(lines []string) []byte {
	const linesPerPage = 54
	var pages [][]string
	for i := 0; i < len(lines); i += linesPerPage {
		end := i + linesPerPage
		if end > len(lines) {
			end = len(lines)
		}
		pages = append(pages, lines[i:end])
	}
	if len(pages) == 0 {
		pages = [][]string{{""}}
	}

	// Object numbering:
	// 1: Catalog
	// 2: Pages
	// 3: Font (Courier)
	// For each page p: (4 + 2*p) = Page, (5 + 2*p) = Content stream
	var buf bytes.Buffer
	offsets := []int{0}
	addObj := func(content string) int {
		id := len(offsets)
		offsets = append(offsets, buf.Len())
		_, _ = fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, content)
		return id
	}

	buf.WriteString("%PDF-1.4\n")
	// Placeholder slots 1..3 will be written after we build kids list.
	kidIDs := make([]string, len(pages))
	for i := range pages {
		kidIDs[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}
	addObj("<< /Type /Catalog /Pages 2 0 R >>")
	addObj(fmt.Sprintf("<< /Type /Pages /Kids [ %s ] /Count %d >>", strings.Join(kidIDs, " "), len(pages)))
	addObj("<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>")

	for i, pageLines := range pages {
		var stream strings.Builder
		stream.WriteString("BT\n/F1 9 Tf\n12 TL\n36 756 Td\n")
		for j, line := range pageLines {
			if len(line) > 102 {
				line = line[:102]
			}
			if j > 0 {
				stream.WriteString("T*\n")
			}
			stream.WriteString("(" + pdfEscape(line) + ") Tj\n")
		}
		stream.WriteString("ET\n")
		content := stream.String()

		contentID := 5 + 2*i
		addObj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", contentID))
		addObj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))
	}

	xrefPos := buf.Len()
	_, _ = fmt.Fprintf(&buf, "xref\n0 %d\n", len(offsets))
	buf.WriteString("0000000000 65535 f \n")
	for _, off := range offsets[1:] {
		_, _ = fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	_, _ = fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefPos)
	return buf.Bytes()
}

func pdfEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteByte(byte(r))
		default:
			if r >= 32 && r <= 126 {
				b.WriteByte(byte(r))
			} else {
				b.WriteByte('?')
			}
		}
	}
	return b.String()
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func intField(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	return asInt64Any(m[key])
}

func asInt64Any(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func unitSpan(pos, height int64) string {
	if pos <= 0 {
		return ""
	}
	if height <= 1 {
		return fmt.Sprintf("U%d", pos)
	}
	return fmt.Sprintf("U%d-U%d", pos, pos+height-1)
}

func joinPort(name, port string) string {
	if port == "" {
		return name
	}
	return name + ":" + port
}

func devDisplayName(deviceBy map[string]store.Map, id string) string {
	if d, ok := deviceBy[id]; ok {
		if n := strField(d, "name"); n != "" {
			return n
		}
	}
	return id
}

func deviceAddresses(d store.Map) []string {
	var out []string
	seen := map[string]bool{}
	add := func(ip string) {
		if ip != "" && !seen[ip] {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	add(strField(d, "mgmt_ip"))
	if raw, ok := d["addresses"].([]any); ok {
		for _, a := range raw {
			if m, ok := a.(map[string]any); ok {
				add(strField(m, "ip"))
			}
		}
	}
	return out
}

func speedStr(mbps int64) string {
	if mbps <= 0 {
		return ""
	}
	return strconv.FormatInt(mbps, 10)
}

func safeFilename(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "device"
	}
	return out
}
