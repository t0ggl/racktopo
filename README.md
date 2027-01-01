# RackTopo

Container-first network topology and physical rack elevation visualizer, inspired by [Rackward](https://github.com/Bestbow35/rackward).

See [DESIGN.md](DESIGN.md) for the v1 architecture, data model, and planned read-only discovery scope.

## Scope

RackTopo focuses strictly on the **network topology** and **rack view** experience:

- Physical and logical network topology down to the switch port (including LAG/bond bundles and link evidence)
- Interactive rack elevations (19" and 10") with front/rear faces, live switch/router port state, and patch panel cabling
- Built-in demo mode so both views work immediately with zero configuration
- Clean, reproducible container-first builds (`linux/amd64` and `linux/arm64`)

## Quick Start

Run the container with persistent SQLite storage (recommended):

```sh
docker run --rm -p 8080:8080 -v racktopo-data:/data ghcr.io/t0ggl/racktopo:latest
```

Or run in ephemeral in-memory demo mode:

```sh
docker run --rm -p 8080:8080 -e DEMO_MODE=true ghcr.io/t0ggl/racktopo:latest
```

Then open `http://localhost:8080`.

### Configuration

| Env var | Flag | Default | Description |
|---|---|---|---|
| `LISTEN_ADDR` | `-addr` | `:8080` | HTTP listen address |
| `DB_PATH` | `-db` | `data/racktopo.db` (`/data/racktopo.db` in container) | Path to SQLite database file |
| `DEMO_MODE` | `-demo` | `false` | Seed an ephemeral in-memory SQLite store with demo data |

## Development

All build, lint, and test commands live in `Makefile`:

```sh
make test
make build
```

Run the compiled binary locally:

```sh
./bin/racktopo
```

## License & Attribution

RackTopo is licensed under the **GNU Affero General Public License v3.0** ([LICENSE](LICENSE)).

RackTopo is inspired by [Rackward](https://github.com/Bestbow35/rackward) and incorporates adapted Map and Racks UI code from Rackward under AGPL-3.0.
