# TeleDrive

Cross-platform local Telegram Drive with streaming `age` encryption, two-way folder sync (`PC ⇔ Cloud ⇔ PC`), an S3-compatible storage gateway, and read-only Access Groups for your local AI agent CLIs (`agy`, `codex`, `claude`, `gemini`).

## Features

- **Encrypted Telegram Storage:** Files and metadata encrypt in a bounded stream using `age` before upload; keys stay in your OS Keyring with a passphrase recovery envelope in your private channel.
- **Two-Way Folder Sync (`PC ⇔ Cloud ⇔ PC`) & Backups:** Link local folders across multiple PCs to the same cloud prefix with conflict-safe sync and immutable version history.
- **Local AI Agent Access Groups & Chatbot:** Grant locally installed AI CLIs (`agy`, `codex`, `claude`, `gemini`) read-only access to selected Drive folders or photos and ask questions in the **AI Assistant** tab.
- **S3-Compatible Gateway:** Connect apps, AWS CLI, or `rclone` to `127.0.0.1:9000` with SigV4 credentials.
- **SQLite or PostgreSQL via `.env`:** Runs zero-config on SQLite by default, or switch to PostgreSQL and custom ports via `drive config edit` or the Web UI **Settings** page.

## Download & Install

Download the installer (`TeleDrive-*`) or standalone binary (`drive-*`) for your platform from the [Releases](https://github.com/vanneth-dev/tele-drive/releases) page:

- **macOS (Apple Silicon — M1/M2/M3/M4):** `TeleDrive-macOS-Apple-Silicon.dmg` (App installer) or `drive-macOS-Apple-Silicon` (CLI)
- **macOS (Intel):** `TeleDrive-macOS-Intel.dmg` (App installer) or `drive-macOS-Intel` (CLI)
- **Windows 11:** `TeleDrive-Windows-Setup.exe` (Setup wizard) or `drive-Windows-x64.exe` (CLI)
- **Ubuntu / Debian:** `TeleDrive-Ubuntu-Debian.deb` (`sudo apt install ./TeleDrive-Ubuntu-Debian.deb`) or `drive-Linux-x64` (CLI)

## Version, Updates, Settings, and Uninstall

Personal settings (`.env`), the SQLite database (`teledrive.sqlite`), and backup metadata live in your user data directory and are **preserved across upgrades and uninstalls by default**:

- **Linux:** `~/.local/share/TeleDrive`
- **macOS:** `~/Library/Application Support/TeleDrive`
- **Windows:** `%AppData%\TeleDrive`

| Platform & Method | Check Version | Update | Edit Settings (`.env`) | Uninstall (preserves data) |
| --- | --- | --- | --- | --- |
| **Linux (`.deb`)** | `drive --version` | `drive update` (or `sudo apt install ./TeleDrive-Ubuntu-Debian.deb`) | `drive config edit` | `sudo apt remove teledrive` |
| **Linux (Standalone)** | `./drive-Linux-x64 --version` | `./drive-Linux-x64 update` (or verify `sha256sum -c SHA256SUMS.txt` and replace binary) | `./drive-Linux-x64 config edit` | `./drive-Linux-x64 uninstall` |
| **macOS (`.dmg` App)** | `/Applications/TeleDrive.app/Contents/MacOS/TeleDrive --version` | Run `.../TeleDrive update` or open new `.dmg` and drag `TeleDrive.app` to Applications | `/Applications/TeleDrive.app/Contents/MacOS/TeleDrive config edit` | Run `Uninstall TeleDrive.command` in the `.dmg` (or `.../TeleDrive uninstall`) |
| **macOS (Standalone)** | `./drive-macOS-Apple-Silicon --version` | `./drive-macOS-Apple-Silicon update` (or verify `shasum -a 256 -c SHA256SUMS.txt` and replace binary) | `./drive-macOS-Apple-Silicon config edit` | `./drive-macOS-Apple-Silicon uninstall` |
| **Windows (Setup `.exe`)** | `drive.exe --version` | Run `drive.exe update` or run the new `TeleDrive-Windows-Setup.exe` | `drive.exe config edit` | **Settings → Apps → TeleDrive → Uninstall** (or `drive.exe uninstall`) |
| **Windows (Standalone)** | `.\drive-Windows-x64.exe --version` | `.\drive-Windows-x64.exe update` (or verify SHA-256 and replace `.exe`) | `.\drive-Windows-x64.exe config edit` | `.\drive-Windows-x64.exe stop` then `Remove-Item .\drive-Windows-x64.exe` |

> **Applying `.env` changes:** `drive config edit` validates edits on a private temp copy before applying and preserves your last working `.env` if validation fails. Run `drive stop` and start TeleDrive again to apply saved changes.
>
> **Removing personal data too:** Pass `--purge-data` to `drive uninstall`, or delete the user data directory listed above manually.

## Two-Way Folder Sync (`PC(1) ⇔ Cloud ⇔ PC(2)`)

Connect both PCs to the same Telegram account and private channel, then approve a folder on each PC with the same `--remote` cloud prefix:

```bash
# On PC(1)
drive add-folder ~/Work --remote backups/work

# On PC(2)
drive add-folder D:\Work --remote backups/work
```

Switch any folder between **Two-Way Sync** (`bidirectional`) and **Backup Only** (`backup`) via `--mode` or the **Auto-Backup** tab in the Web UI.

## Local AI Agent Access Groups

1. Open **AI Assistant** in the TeleDrive sidebar.
2. Click **+ New Access Group**, choose allowed Drive folders (e.g. `photos`, `backups/screenshots`) and a file filter (`All`, `Images / Photos only`, or `Documents only`).
3. Pick any locally installed CLI (`agy`, `codex`, `claude`, `gemini`) and ask questions about the files or photos in that group.

## CLI Reference

```bash
drive [serve] [--port 8765] [--s3-port 9000] [--data-dir <dir>] [--no-browser] [--no-setup]
drive stop [--data-dir <dir>]
drive --version
drive update [--check] [--yes]
drive uninstall [--yes] [--purge-data]
drive setup [--data-dir <dir>]
drive config [edit|show|path|set KEY=VALUE] [--data-dir <dir>]
drive add-folder <path> [--remote <cloud-prefix>] [--mode bidirectional|backup] [--drive <drive-id>]
drive s3 create-key [--label <name>]
drive s3 list-keys
drive s3 revoke-key <access-key-id>
```

## Run from Source

```bash
cd web && npm ci && npm run build && cd ..
go run ./cmd/drive serve
```

## How to Release

The release version lives in one place: [VERSION](VERSION).

1. Update `VERSION` (e.g. `1.0.0`), commit, and push to `main`.
2. Tag and push the matching version:
   ```bash
   git tag "v$(cat VERSION)"
   git push origin "v$(cat VERSION)"
   ```
3. [.github/workflows/release.yml](.github/workflows/release.yml) verifies the tag matches `VERSION`, stamps `drive --version`, `.deb`, macOS `Info.plist`, and Windows Inno Setup metadata from `VERSION`, generates `SHA256SUMS.txt`, and publishes the GitHub Release.
