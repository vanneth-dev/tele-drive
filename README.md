# TeleDrive

Private local cloud drive backed by your Telegram channel — with streaming `age` encryption, real-time two-way folder sync (`PC ⇔ Cloud ⇔ PC`), an S3-compatible gateway, and read-only Access Groups for local AI CLIs (`agy`, `codex`, `claude`, `gemini`).

**[Website & Docs](https://vanneth-dev.github.io/tele-drive/)** · **[Downloads & Releases](https://github.com/vanneth-dev/tele-drive/releases)** · **[Install Script](install.sh)** · **[License (MIT)](LICENSE)**

---

## Quick Install

### macOS & Linux (One Command)

Installs TeleDrive, clears macOS Gatekeeper automatically, links the `drive` CLI, starts the background service, and enables auto-start on PC/Mac boot:

```bash
curl -fsSL https://raw.githubusercontent.com/vanneth-dev/tele-drive/main/install.sh | bash
```

- **macOS GUI installer:** Download `TeleDrive-macOS-Apple-Silicon.dmg` or `TeleDrive-macOS-Intel.dmg` from [Releases](https://github.com/vanneth-dev/tele-drive/releases), open it, and double-click **`Install TeleDrive.command`**.
- **Windows 11:** Download and run `TeleDrive-Windows-Setup.exe` from [Releases](https://github.com/vanneth-dev/tele-drive/releases).
- **All installers & CLI binaries:** See the [Docs & Downloads page](https://vanneth-dev.github.io/tele-drive/#downloads).

---

## Key Features

- **Streaming `age` Encryption:** Files and metadata encrypt locally before upload. Keys stay in your OS Keyring with a passphrase recovery envelope in your private channel.
- **Real-Time Two-Way Sync (`PC ⇔ Cloud ⇔ PC`):** Instant sync via local file watching + Telegram MTProto push updates. Supports smart delete propagation, in-place renames/moves without re-uploading, conflict copies, and full version history.
- **Modern Web File Manager:** Browse, preview (images, video, audio, inline PDF, text), drag-and-drop upload, easy **Move** folder picker + drag-and-drop move, and live progress indicators for bulk operations.
- **Local AI Agent Access Groups:** Grant read-only access to specific Drive folders or Telegram groups and chat with your local `agy`, `codex`, `claude`, or `gemini` CLI.
- **S3-Compatible Gateway:** Connect apps, AWS CLI, or `rclone` to `http://127.0.0.1:9000` with SigV4 credentials.
- **Zero-Config SQLite or PostgreSQL:** Runs on SQLite out of the box, or switch to PostgreSQL via `drive config edit` or Web UI **Settings**.

---

## Background Sync & Daily Commands

Run `drive service start` once — TeleDrive stays in the background and auto-starts automatically on every reboot (Linux `systemd`, macOS `LaunchAgent`, Windows sign-in startup):

```bash
# 1. Link a local folder (use the same --remote path on every PC)
drive add-folder --remote backups/shared /path/to/my/folder

# 2. Start in the background & enable auto-start on PC startup
drive service start

# 3. Open the Web UI anytime
drive open

# Check running & autostart status
drive service status
```

---

## Update, Configure & Uninstall

Your personal settings (`.env`), SQLite database, and backup metadata are **always preserved** across updates and uninstalls:

- **Linux:** `~/.local/share/TeleDrive`
- **macOS:** `~/Library/Application Support/TeleDrive`
- **Windows:** `%AppData%\TeleDrive`

| Action | Command |
| --- | --- |
| **Check version** | `drive --version` |
| **Zero-touch auto-update** | `drive update` |
| **Edit `.env` settings** | `drive config edit` |
| **Uninstall (keeps data)** | `drive uninstall` (or `sudo apt remove teledrive` / `Uninstall TeleDrive.command` / Windows Apps) |
| **Uninstall + delete local data** | `drive uninstall --purge-data` |

---

## CLI Reference

```bash
drive [serve] [--port 8765] [--s3-port 9000] [--data-dir <dir>] [--no-browser] [--no-setup]
drive open [--no-browser] [--data-dir <dir>]
drive service <start|stop|status|install|uninstall> [--data-dir <dir>]
drive stop [--data-dir <dir>]
drive --version
drive update [--check]
drive uninstall [--yes] [--purge-data]
drive setup [--data-dir <dir>]
drive config [edit|show|path|set KEY=VALUE] [--data-dir <dir>]
drive add-folder [--remote <cloud-prefix>] [--mode bidirectional|backup] [--drive <drive-id>] <path>
drive s3 <create-key|list-keys|revoke-key>
```

---

## Development & Releases

```bash
# Build frontend & run locally
cd web && npm ci && npm run build && cd ..
go run ./cmd/drive serve

# Run tests
make test
```

To cut a release, update [VERSION](VERSION), commit to `main`, and push a matching tag (`git tag "v$(cat VERSION)" && git push origin "v$(cat VERSION)"`). [.github/workflows/release.yml](.github/workflows/release.yml) builds and publishes all platform installers and `SHA256SUMS.txt` automatically.

---

## Contributing & License

- See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup, architecture, and PR guidelines.
- See [SECURITY.md](SECURITY.md) for TeleDrive's security model and vulnerability reporting.
- Licensed under the [MIT License](LICENSE).
