# TeleDrive

Cross-platform local Telegram Drive with streaming `age` encryption, always-on background two-way folder sync (`PC ⇔ Cloud ⇔ PC`), an S3-compatible storage gateway, and read-only Access Groups for your Telegram groups & local AI agent CLIs (`agy`, `codex`, `claude`, `gemini`).

## Features

- **Encrypted Telegram Storage:** Files and metadata encrypt in a bounded stream using `age` before upload; keys stay in your OS Keyring with a passphrase recovery envelope in your private channel.
- **Always-On Background Two-Way Sync (`PC ⇔ Cloud ⇔ PC`):** Install the background service once (`drive service install`), approve a folder (`drive add-folder --remote backups/shared /path/to/my/folder`), and just drop files or folders in—TeleDrive watches and syncs automatically without keeping a terminal open.
- **Telegram Group Access for Local AI CLIs:** Connect your Telegram groups (read-only messages & photos) or Drive folders to your locally installed `agy`, `codex`, `claude`, or `gemini` CLI in the **AI Assistant** tab.
- **S3-Compatible Gateway:** Connect apps, AWS CLI, or `rclone` to `127.0.0.1:9000` with SigV4 credentials.
- **SQLite or PostgreSQL via `.env`:** Runs zero-config on SQLite by default, or switch to PostgreSQL and custom ports via `drive config edit` or the Web UI **Settings** page.

## Download & Install

Download the installer (`TeleDrive-*`) or standalone binary (`drive-*`) for your platform from the [Releases](https://github.com/vanneth-dev/tele-drive/releases) page:

- **macOS (Apple Silicon — M1/M2/M3/M4):** `TeleDrive-macOS-Apple-Silicon.dmg` (App installer) or `drive-macOS-Apple-Silicon` (CLI)
- **macOS (Intel):** `TeleDrive-macOS-Intel.dmg` (App installer) or `drive-macOS-Intel` (CLI)
- **Windows 11:** `TeleDrive-Windows-Setup.exe` (Setup wizard with optional background auto-start) or `drive-Windows-x64.exe` (CLI)
- **Ubuntu / Debian:** `TeleDrive-Ubuntu-Debian.deb` (`sudo apt install ./TeleDrive-Ubuntu-Debian.deb`) or `drive-Linux-x64` (CLI)

### macOS First-Run (Gatekeeper & `drive` CLI)

Because TeleDrive is not notarized with a paid Apple Developer ID, macOS may show *"TeleDrive is damaged and can't be opened"* after downloading the `.dmg`. After dragging `TeleDrive.app` to `/Applications` (or to install directly from `~/Downloads`), run:

```bash
# Clear quarantine, ad-hoc sign, and open TeleDrive.app
xattr -cr /Applications/TeleDrive.app
codesign --force --deep --sign - /Applications/TeleDrive.app
open /Applications/TeleDrive.app

# Optional: link the `drive` CLI command to TeleDrive.app so both stay in sync
sudo ln -sf /Applications/TeleDrive.app/Contents/MacOS/TeleDrive /usr/local/bin/drive
```

Or install directly from the `.dmg` in `~/Downloads` in one step:

```bash
hdiutil attach ~/Downloads/TeleDrive-macOS-Apple-Silicon.dmg -nobrowse -mountpoint /tmp/td-dmg && \
rm -rf /Applications/TeleDrive.app && \
cp -R /tmp/td-dmg/TeleDrive.app /Applications/ && \
hdiutil detach /tmp/td-dmg && \
xattr -cr /Applications/TeleDrive.app && \
codesign --force --deep --sign - /Applications/TeleDrive.app && \
sudo ln -sf /Applications/TeleDrive.app/Contents/MacOS/TeleDrive /usr/local/bin/drive && \
open /Applications/TeleDrive.app
```

## Run in Background (Auto-Sync on Drop)

To keep `backups/shared` syncing automatically whenever you drop a file or folder into your local folder (even after reboot, with no terminal window needed):

```bash
# 1. Approve your local folder (use the same --remote on PC(1) and PC(2); re-running updates --remote/--mode)
drive add-folder --remote backups/shared /path/to/my/folder

# 2. Install & start the background service (systemd on Linux, LaunchAgent on macOS, HKCU Run on Windows)
drive service install

# Open the running background TeleDrive Web UI (reuses its local login token)
drive open

# Check background status anytime
drive service status

# Disable background auto-start anytime
drive service uninstall
```

## How to Check Version, Update, Edit Settings, and Remove

Personal settings (`.env`), the SQLite database (`teledrive.sqlite`), and backup metadata live in your user data directory and are **preserved across updates and uninstalls by default**:

- **Linux:** `~/.local/share/TeleDrive`
- **macOS:** `~/Library/Application Support/TeleDrive`
- **Windows:** `%AppData%\TeleDrive`

| Platform & Method | Check Version | Update Version | Edit Settings (`.env`) | Remove / Uninstall (preserves data) |
| --- | --- | --- | --- | --- |
| **Linux (`.deb`)** | `drive --version` | `drive update` (or `sudo apt install ./TeleDrive-Ubuntu-Debian.deb`) | `drive config edit` | `sudo apt remove teledrive` |
| **Linux (Standalone)** | `./drive-Linux-x64 --version` | `./drive-Linux-x64 update` (or verify `sha256sum -c SHA256SUMS.txt` and replace binary) | `./drive-Linux-x64 config edit` | `./drive-Linux-x64 uninstall` |
| **macOS (`.dmg` App)** | `/Applications/TeleDrive.app/Contents/MacOS/TeleDrive --version` | Run `.../TeleDrive update` or open new `.dmg` and drag `TeleDrive.app` to Applications | `/Applications/TeleDrive.app/Contents/MacOS/TeleDrive config edit` | Run `Uninstall TeleDrive.command` in the `.dmg` (or `.../TeleDrive uninstall`) |
| **macOS (Standalone)** | `./drive-macOS-Apple-Silicon --version` | `./drive-macOS-Apple-Silicon update` (or verify `shasum -a 256 -c SHA256SUMS.txt` and replace binary) | `./drive-macOS-Apple-Silicon config edit` | `./drive-macOS-Apple-Silicon uninstall` |
| **Windows (Setup `.exe`)** | `drive.exe --version` | Run `drive.exe update` or run the new `TeleDrive-Windows-Setup.exe` | `drive.exe config edit` | **Settings → Apps → TeleDrive → Uninstall** (or `drive.exe uninstall`) |
| **Windows (Standalone)** | `.\drive-Windows-x64.exe --version` | `.\drive-Windows-x64.exe update` (or verify SHA-256 and replace `.exe`) | `.\drive-Windows-x64.exe config edit` | `.\drive-Windows-x64.exe service uninstall` then `Remove-Item .\drive-Windows-x64.exe` |

### Updating Version (Step-by-Step)
1. Check your installed version: `drive --version` (or `drive update --check`).
2. Run `drive update` — TeleDrive automatically downloads the matching installer/binary for your platform, verifies `SHA256SUMS.txt`, stops any running background instance gracefully, installs the upgrade (via `apt`, `.dmg`, silent Windows Setup, or binary swap), and restarts your background service while preserving `.env`, `teledrive.sqlite`, and backups.

### Removing / Uninstalling (Step-by-Step)
1. Use the uninstall command from the table above (`sudo apt remove teledrive`, `Uninstall TeleDrive.command`, **Settings → Apps → TeleDrive → Uninstall**, or `drive uninstall`).
2. Uninstalling gracefully stops TeleDrive, pauses active backups safely (already-uploaded versions remain in Telegram), and removes the app, desktop shortcuts, and background auto-start entry.
3. Your personal `.env`, SQLite database, and backup metadata are **kept by default**. To delete personal data too, pass `--purge-data` to `drive uninstall` or delete the user data directory listed above.

## Local AI Agent Access Groups (Telegram Groups & Drive Folders)

1. Open **AI Assistant** in the TeleDrive sidebar.
2. Click **+ New Access Group**, choose **Telegram Group / Channel** (or **TeleDrive Folder**), and pick the group you want your local CLI to read (read-only messages & photos).
3. Select any locally installed CLI (`agy`, `codex`, `claude`, `gemini`) and ask your question.

## CLI Reference

```bash
drive [serve] [--port 8765] [--s3-port 9000] [--data-dir <dir>] [--no-browser] [--no-setup]
drive open [--no-browser] [--data-dir <dir>]
drive service <install|uninstall|status|start|stop> [--data-dir <dir>]
drive stop [--data-dir <dir>]
drive --version
drive update [--check] [--yes]
drive uninstall [--yes] [--purge-data]
drive setup [--data-dir <dir>]
drive config [edit|show|path|set KEY=VALUE] [--data-dir <dir>]
drive add-folder [--remote <cloud-prefix>] [--mode bidirectional|backup] [--drive <drive-id>] <path>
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
