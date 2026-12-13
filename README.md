# TeleDrive

Cross-platform local Telegram Drive & S3-compatible storage gateway built with Go (Gin), React (TypeScript + Vite), `age` streaming encryption, and SQLite / PostgreSQL.

## Quick Start

### Option 1: Download Prebuilt Binary (No Go/Node Required)
Download the binary for your OS from the **Releases** page:
- **macOS (Apple Silicon)**: `teledrive-darwin-arm64.dmg` (drag `TeleDrive.app` to Applications) or `drive-darwin-arm64` (CLI)
- **macOS (Intel)**: `teledrive-darwin-amd64.dmg` or `drive-darwin-amd64` (CLI)
- **Windows 11**: `teledrive-windows-amd64-setup.exe` (double-click installer) or `drive-windows-amd64.exe` (CLI)
- **Ubuntu / Debian (installer)**: `teledrive-linux-amd64.deb` (double-click or `sudo apt install ./teledrive-linux-amd64.deb`, installs `/usr/bin/drive` + desktop app entry)
- **Ubuntu / Linux (standalone)**: `drive-linux-amd64`

```bash
# macOS (clears Gatekeeper quarantine on downloaded unsigned binary)
xattr -d com.apple.quarantine ./drive-darwin-arm64 2>/dev/null || true
chmod +x ./drive-darwin-arm64
./drive-darwin-arm64 serve --port 8765 --s3-port 9000

# Linux
chmod +x ./drive-linux-amd64
./drive-linux-amd64 serve --port 8765 --s3-port 9000
```

```powershell
# Windows (PowerShell)
.\drive-windows-amd64.exe serve --port 8765 --s3-port 9000
```

### Option 2: Run from Source
```bash
cd web && npm ci && npm run build && cd ..
go run ./cmd/drive serve --port 8765 --s3-port 9000
```

## Database Configuration (SQLite or PostgreSQL)

Copy `.env.example` to `.env`:
```bash
cp .env.example .env
```

- **SQLite (default)**:
  ```env
  DB_TYPE=sqlite
  ```
- **PostgreSQL**:
  ```env
  DB_TYPE=pgsql
  DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/teledrive?sslmode=disable
  ```

## CLI Commands

```bash
drive serve [--port 8765] [--s3-port 9000] [--data-dir <dir>] [--no-browser]
drive add-folder <path> [--drive <drive-id>]
drive s3 create-key [--label <name>]
drive s3 list-keys
drive s3 revoke-key <access-key-id>
```

---

## How to Release

Releases are automated by [.github/workflows/release.yml](.github/workflows/release.yml).

### 1. Commit and Push Changes to `main`
```bash
git status
git add -A
git commit -m "chore: prepare release v1.0.0"
git push origin main
```

### 2. Create and Push a Version Tag (`v*`)
```bash
git tag v1.0.0
git push origin v1.0.0
```

### 3. Wait for GitHub Actions to Publish
GitHub Actions automatically:
1. Builds the React frontend (`web/dist`)
2. Runs `go test -race ./...` (SQLite)
3. Cross-compiles `CGO_ENABLED=0` binaries for:
   - `drive-darwin-arm64`
   - `drive-darwin-amd64`
   - `drive-windows-amd64.exe`
   - `drive-linux-amd64`
4. Generates `SHA256SUMS.txt`
5. Publishes the GitHub Release with auto-generated release notes and all 5 artifacts under **Releases**

### Releasing a New Version Later
Bump the version tag following SemVer (`v1.0.1` for fixes, `v1.1.0` for features):
```bash
git tag v1.0.1
git push origin v1.0.1
```

### Re-creating a Tag (If Needed)
```bash
git tag -d v1.0.0
git push origin :refs/tags/v1.0.0
git tag v1.0.0
git push origin v1.0.0
```
