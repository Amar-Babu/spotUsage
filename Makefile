.PHONY: help install build dev test clean \
        build-backend build-cli build-frontend build-release \
        dev-backend start stop status setup-claude doctor

VERSION    := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT     := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -s -w \
              -X github.com/amarbabu/spotUsage/version.Version=$(VERSION) \
              -X github.com/amarbabu/spotUsage/version.Commit=$(COMMIT) \
              -X github.com/amarbabu/spotUsage/version.BuildDate=$(BUILD_DATE)

help:
	@echo "SpotUsage - Claude API Gateway"
	@echo ""
	@echo "Components (each in its own directory):"
	@echo "  backend/   - Go HTTP API + gateway proxy"
	@echo "  cli/       - spotusage CLI (Cobra + Viper)"
	@echo "  frontend/  - Electron + React desktop app"
	@echo ""
	@echo "Quick Start:"
	@echo "  make start         - Start backend services (build + launch)"
	@echo "  make stop          - Stop backend services"
	@echo "  make status        - Show service status and health"
	@echo ""
	@echo "Build & Development:"
	@echo "  make install        - Install all dependencies (Go + Node)"
	@echo "  make build          - Build backend + cli + frontend (local arch)"
	@echo "  make build-backend  - Build backend only (7.8MB + 3.3MB UPX)"
	@echo "  make build-cli      - Build spotusage CLI only"
	@echo "  make build-frontend - Build frontend only"
	@echo "  make build-release  - Build release binaries for all platforms (GoReleaser)"
	@echo ""
	@echo "Development:"
	@echo "  make dev           - Run full app (backend + frontend dev server)"
	@echo "  make dev-backend   - Run backend only (foreground, useful for testing)"
	@echo ""
	@echo "Testing & Cleanup:"
	@echo "  make test          - Run all Go tests (backend + cli)"
	@echo "  make clean         - Clean build artifacts"

install:
	@echo "Installing Go dependencies..."
	go mod download
	go mod tidy
	@echo "Installing Node dependencies..."
	cd frontend && npm install

build: build-backend build-cli build-frontend
	@echo "Build complete!"

# --- backend/ -----------------------------------------------------------

build-backend:
	@echo "Building backend for local architecture..."
	mkdir -p bin
	CGO_ENABLED=1 go build -ldflags="$(LDFLAGS)" -trimpath -o bin/spotUsage-backend ./backend
	@echo "✅ Backend built: ./bin/spotUsage-backend (7.8MB)"
	@if command -v upx >/dev/null 2>&1; then \
		echo "Compressing with UPX..."; \
		cp bin/spotUsage-backend bin/spotUsage-backend-upx; \
		upx --force-macos -9 -q bin/spotUsage-backend-upx; \
		echo "✅ Compressed build: ./bin/spotUsage-backend-upx (3.3MB, 57% smaller)"; \
	fi

dev-backend:
	@echo "Starting backend only (dev mode)..."
	go run ./backend -db ~/.spotUsage/spotUsage-dev.db

# --- cli/ -----------------------------------------------------------------

build-cli:
	@echo "Building spotusage CLI for local architecture..."
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -trimpath -o bin/spotusage ./cli
	@echo "✅ CLI built: ./bin/spotusage"

# --- frontend/ --------------------------------------------------------------

build-frontend:
	@echo "Building Electron frontend..."
	cd frontend && npm run build

dev:
	@echo "Starting development server..."
	@echo "Backend on :8000, Proxy on :8080"
	@echo "Electron app launching..."
	go run ./backend &
	BACKEND_PID=$$!; \
	sleep 2; \
	trap "kill $$BACKEND_PID" EXIT; \
	cd frontend && npm run react-dev

# --- releases --------------------------------------------------------------

build-release:
	@echo "Building release binaries with GoReleaser..."
	@command -v goreleaser >/dev/null 2>&1 || (echo "GoReleaser not installed. Install with: brew install goreleaser" && exit 1)
	goreleaser build --snapshot --clean
	@echo "✅ Release builds complete: ./dist/"

# --- service management (backend daemon) ------------------------------------
# Thin wrappers around `spotusage daemon` (cli/cmd/daemon.go) — that's the
# single source of truth for process lifecycle (PID file, health polling,
# graceful SIGTERM). Build the CLI on demand so `make start` works from a
# clean checkout without a separate `make build-cli` step.

start: bin/spotusage bin/spotUsage-backend
	@./bin/spotusage daemon start

stop: bin/spotusage
	@./bin/spotusage daemon stop

status: bin/spotusage
	@./bin/spotusage daemon status

bin/spotusage:
	@$(MAKE) build-cli

bin/spotUsage-backend:
	@$(MAKE) build-backend

test:
	@echo "Running tests..."
	go test -v ./...

clean:
	@echo "Cleaning build artifacts..."
	rm -rf bin/
	rm -rf dist/
	rm -rf frontend/dist/
	rm -rf frontend/out/
	@echo "Clean complete!"

# --- Claude Code integration ---------------------------------------------------

setup-claude: start
	@echo "Setting up Claude Code integration..."
	@bash ./scripts/setup-claude-code.sh

doctor: bin/spotusage
	@./bin/spotusage doctor

# --- documentation ---

docs-claude:
	@echo "Opening Claude Code integration guide..."
	@open docs/CLAUDE_CODE_INTEGRATION.md || cat docs/CLAUDE_CODE_INTEGRATION.md
