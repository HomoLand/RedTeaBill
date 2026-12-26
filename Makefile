.PHONY: all build web backend test vet clean

BINARY := redteabill

all: build

web:
	cd web && pnpm install --frozen-lockfile && pnpm exec tsc --noEmit && pnpm run build

backend:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/redteabill

build: web backend

vet:
	go vet ./...

test:
	go test -v -count=1 ./...

clean:
	rm -f $(BINARY) $(BINARY).exe
	rm -rf web/dist/*
	touch web/dist/.gitkeep
