# AGENTS.md

- **Project**: RackTopo — container-first network topology and rack view app, inspired by [Rackward](https://github.com/Bestbow35/rackward).
- **Wording rule**: Any reference to Rackward must say *inspired by*.
- **Canonical commands**: Always use `Makefile` targets (`make install`, `make lint`, `make test`, `make build`). Do not duplicate raw build or test commands in `Dockerfile`, CI workflows, or scripts.
- **Container-first**: Keep the multi-stage `Dockerfile` running natively on `--platform=$BUILDPLATFORM` with pinned base image tags + SHA256 digests and late `/version` injection.
