# RackTopo Design (v1)

RackTopo is a container-first **physical and logical network topology** visualizer that stays automatically in sync with reality wherever discovery sources are available. The topology and rack elevation concepts are **inspired by [Rackward](https://github.com/Bestbow35/rackward)**.

## Core Concept: Physical + Logical, Kept in Sync

Rather than maintaining static diagrams that drift as soon as a cable moves or a VLAN changes, RackTopo models the network in two complementary views fed by the same live graph:

1. **Physical View (L1 & Hardware)**
   - Standard 19" and 10" mini-rack elevations (1U–60U) with bottom-up (`U1`) left-rail and top-down right-rail numbering.
   - Front/rear chassis faces, hardware port layouts, drive bays, patch panels, PDUs, and UPS units.
   - Physical links and cabling: copper, fiber, DAC, patch-panel pass-throughs, and cables leaving the rack.
   - Rack placement is user-owned; discovery enriches mounted hardware with live link state, speeds, and discovered cables without moving your gear.

2. **Logical View (L2 / L3 & Segmentation)**
   - Topology graph of routers, switches, access points, servers, NAS units, Kubernetes nodes, and attached clients down to individual ports.
   - LAG/bond aggregation (single visual edge with per-member inspection) and link evidence (`lldp`, `lacp`, `fdb`, `wifi`, `k8s`, `manual`).
   - **VLANs & Subnets (part of Logical)**: Modeled as first-class metadata and a filterable overlay inside the Logical view rather than a separate siloed view. Filtering by VLAN highlights access vs. trunk ports, tagged/untagged paths, router gateway interfaces, and Multus attachments belonging to that segment end-to-end.
   - **Virtual & Container Networks**: Host guest rollups (VMs/LXCs/containers) plus Kubernetes/Multus `NetworkAttachmentDefinition` mappings showing which pods/services attach to which VLANs or physical bridges.

## Goals (v1)
1. **Stay in sync automatically**: Read-only collectors continuously poll network, hypervisor, and cluster APIs to keep links, port states, speeds, VLANs, and attachments current.
2. **Bridge physical and logical**: Clicking a switch port or host in either view jumps directly to its counterpart in the other view.
3. **Zero-config demo mode**: Ships with a realistic homelab dataset so both views work immediately in a browser or container with no credentials.
4. **Container-first delivery**: Single static Go binary with embedded React/Vite assets, native cross-compilation (`--platform=$BUILDPLATFORM`, zero QEMU), pinned base image digests, late `/version` injection, and all commands consolidated in `Makefile`.

## Architecture

```
┌──────────────────────────────────────────────────────────┐
│                 Single Container (nonroot)               │
│                                                          │
│  cmd/racktopo/main.go   HTTP server (Go stdlib net/http) │
│  ├── GET /healthz       Liveness probe                   │
│  ├── GET /version       Injected late at /version        │
│  ├── GET /api/topology  Nodes, links, LAG bundles, meta  │
│  ├── GET /api/racks     Racks, mounted items, cables     │
│  ├── GET /api/devices/{id}  Device + port/interface view │
│  └── GET /              Embedded SPA (web/dist)          │
│                                                          │
│  internal/model         Plain Go structs (no HTTP/DB)    │
│  internal/demo          Built-in realistic lab dataset   │
│  internal/collector     (planned) Read-only collector    │
│                         interface + snapshot contract    │
└──────────────────────────────────────────────────────────┘
```

### Runtime Modes
- **Demo mode (current vertical slice)**: Loads a deterministic homelab dataset with a router, core 2.5G/10G switch, 24-port PoE access switch, office mini switch, 2 Wi-Fi APs, 2 Proxmox hosts (with guest rollups), a NAS (2×2.5G LACP bond), a UPS, and representative wired/wireless clients — mounted across a **19" 24U Main Rack** and a **10" 8U Desk Mini Rack**.
- **Live discovery mode (next milestone)**: Configured via YAML or env-referenced secrets; runs read-only collectors on an interval and updates the active graph automatically.

## Data Model (`internal/model`)

Kept intentionally flat and JSON-serializable so backend and frontend DTOs stay crisp and zero-dependency.

### Topology
- `Device`: `id`, `kind` (`router` | `switch` | `ap` | `server` | `nas` | `ups` | `client`), `name`, `vendor`, `model`, `mgmt_ip`, `os`, `status` (`up` | `down` | `unknown`), `guests` (`running`/`total` summary), `position` (`x`, `y`), `ports` (`Port[]`).
- `Port`: `id`, `name`, `index`, `kind` (`rj45` | `sfp` | `sfp28` | `nic` | `console` | `keystone`), `row` (`top` | `bottom` | `single`), `poe`, `status` (`up` | `down` | `disabled`), `speed_mbps`, `vlan` (planned: untagged + tagged VLAN IDs), `peer_label`.
- `Link`: `id`, `a_device`, `a_port`, `b_device`, `b_port`, `speed_mbps`, `media` (`copper` | `fiber` | `dac` | `wifi`), `evidence` (`lldp` | `lacp` | `fdb` | `wifi` | `manual`), `status` (`up` | `down`), `members` (for LAG aggregation).

### Racks
- `Rack`: `id`, `name`, `units` (1–60), `width_in` (`19` | `10`), `location`, `items` (`RackItem[]`).
- `RackItem`: `id`, `rack_id`, `kind` (`router` | `switch` | `server` | `nas` | `patch` | `ups` | `pdu` | `shelf` | `cable` | `blank`), `device_id` (optional link to a `Device`), `label`, `model`, `position` (lowest unit, `U1` = bottom), `height_u`, `face` (`front` | `rear` | `both`), `ports`, `bay_count`, `bay_size`, `note`.
- `RackCable`: `id`, `a_item`, `a_port`, `b_item` (optional; empty = leaves rack), `b_port`, `exit`, `media` (`copper` | `fiber` | `dac`), `speed_mbps`, `color`, `label`, `discovered`, `status`.

## Read-Only Discovery Scope (Planned)

Every collector will implement a pure `Fetch(ctx) → Raw` and `Parse(Raw) → Snapshot` contract (no mutations, TLS verify enabled by default).

| Class | Initial Targets | Read-Only Protocol |
| --- | --- | --- |
| Routers | OPNsense, RouterOS v7, OpenWrt | REST API (GET only) / ubus read-only ACL |
| Switches | MikroTik RouterOS/SwOS, HP/Aruba, UniFi, generic | REST / digest GET / SNMP (`IF-MIB`, `LLDP-MIB`, `Q-BRIDGE-MIB`, `IEEE8023-LAG-MIB`) |
| Access Points | UniFi Network, Omada | Controller read-only API (APs + wireless client associations) |
| Hosts / Hypervisors | Proxmox VE, TrueNAS, Linux/Docker (optional) | REST API token / read-only socket proxy |
| Kubernetes / Multus | Kubernetes nodes, pods, Services, Multus `NetworkAttachmentDefinition`s | Kubernetes API (read-only ServiceAccount / kubeconfig `get`, `list`, `watch`) |

### Correlation Rules
1. Self-reported records (a device's own API) always win field conflicts over observed records (e.g. a controller's client list).
2. Guests (VMs/LXCs/containers) fold into their host's `guests` summary by default, keeping the topology canvas readable while exposing details in the inspector.
3. Wireless clients attach to their associated AP with a `wifi` link and can be toggled off in the topology view.
4. Multiple links sharing a bond/LAG are grouped into a single topology edge while preserving per-port member details in the inspector and rack view.
5. Rack placement is user-owned; discovery never overwrites rack geometry, only enriches linked items with live port status and discovered cables.

## Verification & Packaging

- All commands live in `Makefile`: `make install`, `make lint`, `make test`, `make build`.
- `Dockerfile` stays 3-stage with `--platform=$BUILDPLATFORM`, pinned base image digests, and late `/version` injection.
- `.github/workflows/build.yml` runs parallel verification and multi-arch image builds with shared registry cache (`:buildcache`).
