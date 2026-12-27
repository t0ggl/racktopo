BIN_DIR ?= bin
export GOOS ?= $(TARGETOS)
export GOARCH ?= $(TARGETARCH)

.PHONY: install install-backend install-frontend \
	build build-backend build-frontend \
	test test-backend test-frontend \
	lint lint-backend

install: install-backend install-frontend

install-backend:
	go mod download

install-frontend:
	npm --prefix web ci

lint: lint-backend

lint-backend:
	go vet ./...

test:
	$(MAKE) install-backend lint-backend test-backend install-frontend test-frontend

test-backend:
	go test -v -race ./...

test-frontend:
	npm --prefix web test

build: install-frontend install-backend
	$(MAKE) build-frontend
	$(MAKE) build-backend

build-frontend:
	npm --prefix web run build

build-backend:
	CGO_ENABLED=0 go build -trimpath -o $(BIN_DIR)/racktopo ./cmd/racktopo
