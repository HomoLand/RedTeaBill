.PHONY: all build web backend test vet clean

BINARY := redteabill
VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || true)
BUILD_DATE ?= $(shell date -u +%Y-%m-%d 2>/dev/null || true)
LDFLAGS := -s -w -X 'github.com/HomoLand/RedTeaBill/internal/buildinfo.Version=$(VERSION)' -X 'github.com/HomoLand/RedTeaBill/internal/buildinfo.Commit=$(COMMIT)' -X 'github.com/HomoLand/RedTeaBill/internal/buildinfo.BuildDate=$(BUILD_DATE)'

all: build

web:
	cd web && pnpm install --frozen-lockfile && pnpm exec tsc --noEmit && pnpm run build

backend:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/redteabill

build: web backend

vet:
	go vet ./...

test:
	go test -v -count=1 ./...

clean:
	rm -f $(BINARY) $(BINARY).exe
	rm -rf web/dist/*
	touch web/dist/.gitkeep
