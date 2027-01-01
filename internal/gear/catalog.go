package gear

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CatalogClient queries a NetBox-compatible REST API for device types.
// When BaseURL is empty, Search returns an empty slice and Lookup returns ErrNotFound
// without making any network requests.
type CatalogClient struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

func (c *CatalogClient) client() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (c *CatalogClient) baseURL() string {
	if c == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
}

type nbListResponse[T any] struct {
	Results []T `json:"results"`
}

type nbDeviceType struct {
	ID           int64 `json:"id"`
	Manufacturer struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"manufacturer"`
	Model                  string  `json:"model"`
	Slug                   string  `json:"slug"`
	PartNumber             string  `json:"part_number"`
	UHeight                float64 `json:"u_height"`
	IsFullDepth            *bool   `json:"is_full_depth"`
	InterfaceTemplateCount int     `json:"interface_template_count"`
}

type nbInterfaceTemplate struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	MgmtOnly bool   `json:"mgmt_only"`
	PoEMode  string `json:"poe_mode"`
	PoEType  string `json:"poe_type"`
	Type     struct {
		Value string `json:"value"`
		Label string `json:"label"`
	} `json:"type"`
}

func (c *CatalogClient) doGet(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Token "+c.Token)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("catalog upstream returned status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

// Search queries NetBox device types matching query and optional vendor filter.
func (c *CatalogClient) Search(ctx context.Context, query, vendor string) ([]CatalogEntry, error) {
	base := c.baseURL()
	q := strings.TrimSpace(query)
	if base == "" || q == "" {
		return []CatalogEntry{}, nil
	}

	params := url.Values{}
	params.Set("q", q)
	params.Set("limit", "25")
	if v := strings.TrimSpace(vendor); v != "" {
		params.Set("manufacturer", v)
	}

	var res nbListResponse[nbDeviceType]
	if err := c.doGet(ctx, base+"/api/dcim/device-types/?"+params.Encode(), &res); err != nil {
		return nil, err
	}

	entries := make([]CatalogEntry, 0, len(res.Results))
	for _, dt := range res.Results {
		entries = append(entries, CatalogEntry{
			Slug:         dt.Slug,
			Manufacturer: dt.Manufacturer.Name,
			Model:        dt.Model,
			PartNumber:   dt.PartNumber,
			UHeight:      dt.UHeight,
			Ports:        dt.InterfaceTemplateCount,
		})
	}
	return entries, nil
}

// Lookup fetches a NetBox device type by slug and converts it to a GearCopy.
func (c *CatalogClient) Lookup(ctx context.Context, slug string) (GearCopy, error) {
	if err := ValidateSlug(slug); err != nil {
		return GearCopy{}, err
	}
	base := c.baseURL()
	if base == "" {
		return GearCopy{}, ErrNotFound
	}

	params := url.Values{}
	params.Set("slug", slug)
	params.Set("limit", "1")
	var res nbListResponse[nbDeviceType]
	if err := c.doGet(ctx, base+"/api/dcim/device-types/?"+params.Encode(), &res); err != nil {
		return GearCopy{}, err
	}
	if len(res.Results) == 0 {
		return GearCopy{}, ErrNotFound
	}
	dt := res.Results[0]

	var frontGroups, rearGroups []OwnGroup
	if dt.ID > 0 {
		ifacesURL := base + "/api/dcim/interface-templates/?devicetype_id=" + strconv.FormatInt(dt.ID, 10) + "&limit=200"
		var ifaces nbListResponse[nbInterfaceTemplate]
		if err := c.doGet(ctx, ifacesURL, &ifaces); err == nil && len(ifaces.Results) > 0 {
			frontGroups, rearGroups = groupNBInterfaces(ifaces.Results)
		}
	}

	kind := inferKind(dt.Model, frontGroups)
	mount := "rack19"
	u := dt.UHeight
	if u <= 0 {
		mount = "desk"
		u = 0
	}
	own := OwnGear{
		Brand:    dt.Manufacturer.Name,
		Model:    dt.Model,
		Category: categoryForKind(kind),
		Kind:     kind,
		U:        u,
		Mount:    mount,
	}
	if len(frontGroups) > 0 {
		own.Front = &OwnFace{Checked: false, Groups: frontGroups}
	}
	if len(rearGroups) > 0 {
		own.Rear = &OwnFace{Checked: false, Groups: rearGroups}
	}

	gc, err := BuildCopy("nb/"+dt.Slug, own, false)
	if err != nil {
		return GearCopy{}, err
	}
	gc.NetBox = dt.Slug
	gc.Source = "netbox"
	gc.Own = false
	return gc, nil
}

func groupNBInterfaces(ifaces []nbInterfaceTemplate) (front, rear []OwnGroup) {
	appendGroup := func(dst []OwnGroup, sockType, speed, role string, mgmt bool) []OwnGroup {
		if len(dst) > 0 {
			last := &dst[len(dst)-1]
			if !mgmt && last.Type == sockType && last.Speed == speed && last.Role == role {
				last.Count++
				return dst
			}
		}
		g := OwnGroup{
			Type:  sockType,
			Speed: speed,
			Count: 1,
			Role:  role,
		}
		return append(dst, g)
	}

	for _, iface := range ifaces {
		sockType, speed := mapNBInterfaceType(iface.Type.Value)
		if iface.MgmtOnly {
			rear = appendGroup(rear, sockType, speed, "mgmt", true)
		} else {
			front = appendGroup(front, sockType, speed, "", false)
		}
	}
	return front, rear
}

func mapNBInterfaceType(nbType string) (sockType, speed string) {
	switch nbType {
	case "100base-tx":
		return "rj45", "100M"
	case "1000base-t":
		return "rj45", "1G"
	case "2.5gbase-t":
		return "rj45", "2.5G"
	case "5gbase-t":
		return "rj45", "5G"
	case "10gbase-t":
		return "rj45", "10G"
	case "1000base-x-sfp":
		return "sfp", "1G"
	case "10gbase-x-sfpp":
		return "sfp+", "10G"
	case "25gbase-x-sfp28":
		return "sfp28", "25G"
	case "40gbase-x-qsfpp":
		return "qsfp+", "40G"
	case "100gbase-x-qsfp28":
		return "qsfp28", "100G"
	default:
		if strings.Contains(nbType, "qsfp28") {
			return "qsfp28", "100G"
		}
		if strings.Contains(nbType, "qsfp") {
			return "qsfp+", "40G"
		}
		if strings.Contains(nbType, "sfp28") {
			return "sfp28", "25G"
		}
		if strings.Contains(nbType, "sfpp") || strings.Contains(nbType, "sfp+") {
			return "sfp+", "10G"
		}
		if strings.Contains(nbType, "sfp") {
			return "sfp", "1G"
		}
		return "rj45", "1G"
	}
}

func inferKind(model string, front []OwnGroup) string {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "ups"):
		return "ups"
	case strings.Contains(m, "pdu"):
		return "pdu"
	case strings.Contains(m, "poweredge"), strings.Contains(m, "proliant"), strings.Contains(m, "thinksystem"):
		return "server"
	case strings.Contains(m, "synology"), strings.Contains(m, "diskstation"), strings.Contains(m, "rackstation"), strings.Contains(m, "nas"):
		return "storage"
	case strings.Contains(m, "router"), strings.Contains(m, "udm"), strings.Contains(m, "ccr"):
		return "router"
	case len(front) > 0:
		return "switch"
	default:
		return "other"
	}
}
