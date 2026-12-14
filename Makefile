VERSION := $(shell tr -d '[:space:]' < VERSION)
LDFLAGS := -s -w -X localdrive.VersionOverride=$(VERSION)

.PHONY: web web-fast build build-fast test test-race release-binaries clean

# Full frontend build (typecheck + Vite bundle)
web:
	cd web && npm run build

# Fast frontend build (Vite bundle only, skips tsc for quick local iteration)
web-fast:
	cd web && npx vite build

# Full local native binary build (frontend + Go)
build: web
	mkdir -p dist
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/drive ./cmd/drive

# Fast local Go-only rebuild (reuses existing web/dist)
build-fast:
	mkdir -p dist
	CGO_ENABLED=0 go build -o dist/drive ./cmd/drive

# Fast pure-Go tests (shares build cache with CGO_ENABLED=0 build)
test:
	DB_TYPE=sqlite CGO_ENABLED=0 go test ./...

# Full race-detector tests
test-race:
	DB_TYPE=sqlite go test -race ./...

# Parallel cross-compile of all 4 release binaries locally
release-binaries: web
	@mkdir -p dist
	@CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/drive-macOS-Apple-Silicon ./cmd/drive & \
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/drive-macOS-Intel ./cmd/drive & \
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/drive-Windows-x64.exe ./cmd/drive & \
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/drive-Linux-x64 ./cmd/drive & \
	wait

clean:
	rm -rf dist web/dist
