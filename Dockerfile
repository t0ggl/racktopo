# syntax=docker/dockerfile:1.29.0@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# Stage 1: Build Frontend (platform-independent, runs natively on BUILDPLATFORM)
FROM --platform=$BUILDPLATFORM node:26.15.1-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS web-builder
RUN apt-get update && apt-get install -y --no-install-recommends make \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src

COPY Makefile ./
COPY web/package.json web/package-lock.json ./web/
RUN make install-frontend

COPY web/index.html web/tsconfig.json web/vite.config.ts ./web/
COPY web/src ./web/src
RUN make build-frontend

# Stage 2: Cross-compile Go Binary (native on BUILDPLATFORM, zero QEMU)
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS go-builder
RUN apk add --no-cache make
WORKDIR /src

COPY Makefile go.mod ./
# Include go.sum when dependencies are added:
# COPY go.sum ./
RUN make install-backend

COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist

ARG TARGETOS
ARG TARGETARCH
RUN make build-backend BIN_DIR=/out

# Late version injection keeps the compiled binary layer cached across releases
ARG VERSION=dev
RUN printf '%s\n' "$VERSION" > /out/version

# Stage 3: Minimal static runtime (nonroot, CA certs + tzdata included)
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=go-builder /out/racktopo /usr/local/bin/racktopo
COPY --from=go-builder /out/version /version

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/racktopo"]
