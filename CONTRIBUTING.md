# Contributing to TeleDrive

Contributions, bug reports, and feature ideas are welcome!

## Project Layout

- `cmd/drive/` — CLI entrypoint (`serve`, `open`, `service`, `update`, `uninstall`, `config`, `add-folder`, `s3`)
- `internal/app/` — Application wiring, HTTP router, and integration tests
- `internal/modules/` — Core domain modules (`auth`, `drive`, `files`, `backup`, `s3`, `transfers`, `agents`, `envcfg`)
- `internal/telegram/` — `gotd` MTProto client and `FakeClient` used in CI/tests
- `internal/crypto/` — Streaming `age` encryption and OS Keyring integration
- `web/` — React + TypeScript + Vite Web UI (embedded into the Go binary via `go:embed`)
- `docs/` — GitHub Pages landing page

## Local Development

Requirements: **Go 1.25+** and **Node.js 20+**.

```bash
# 1. Build the frontend bundle
cd web && npm ci && npm run build && cd ..

# 2. Run TeleDrive locally
go run ./cmd/drive serve

# 3. Run all Go tests (uses FakeClient — no Telegram credentials needed)
make test

# 4. Run full race-detector test suite
make test-race
```

## Pull Requests

1. Fork the repository and create a branch from `main`.
2. Keep changes focused and add/update tests when fixing bugs or adding features.
3. Run `make test` and `cd web && npm run build` before opening a PR.
4. Never commit real Telegram credentials, `.env` files, or session data.
