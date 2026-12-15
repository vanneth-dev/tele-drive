#!/usr/bin/env bash
set -euo pipefail

REPO="vanneth-dev/tele-drive"
BASE_URL="https://github.com/${REPO}/releases/latest/download"

info() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
err()  { printf '\033[1;31mError:\033[0m %s\n' "$*" >&2; exit 1; }

verify_sha256() {
  local file="$1"
  local name="$2"
  local sums="$3"
  local expected actual
  expected="$(awk -v target="$name" '$2 == target || $2 == "*" target { print tolower($1); exit }' "$sums")"
  if [ -z "$expected" ]; then
    err "Checksum for ${name} not found in SHA256SUMS.txt"
  fi
  if command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file" | awk '{ print tolower($1) }')"
  elif command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{ print tolower($1) }')"
  else
    err "Neither shasum nor sha256sum is installed"
  fi
  if [ "$actual" != "$expected" ]; then
    err "SHA-256 mismatch for ${name} (expected ${expected}, got ${actual})"
  fi
  ok "Verified SHA-256 checksum."
}

install_macos() {
  local arch label dmg_name tmp_dir dmg_path sums_path mnt_dir app_dst bin_src link_dst
  arch="$(uname -m)"
  case "$arch" in
    arm64|aarch64) label="Apple-Silicon" ;;
    x86_64)        label="Intel" ;;
    *)             err "Unsupported macOS architecture: ${arch}" ;;
  esac

  dmg_name="TeleDrive-macOS-${label}.dmg"
  tmp_dir="$(mktemp -d /tmp/teledrive-install.XXXXXX)"
  mnt_dir="${tmp_dir}/mnt"
  mkdir -p "$mnt_dir"

  cleanup() {
    hdiutil detach -quiet "$mnt_dir" 2>/dev/null || true
    rm -rf "$tmp_dir"
  }
  trap cleanup EXIT

  dmg_path="${tmp_dir}/${dmg_name}"
  sums_path="${tmp_dir}/SHA256SUMS.txt"

  info "Downloading ${dmg_name}..."
  curl -fL --progress-bar "${BASE_URL}/${dmg_name}" -o "$dmg_path"
  curl -fsSL "${BASE_URL}/SHA256SUMS.txt" -o "$sums_path"
  verify_sha256 "$dmg_path" "$dmg_name" "$sums_path"

  app_dst="/Applications/TeleDrive.app"
  bin_src="${app_dst}/Contents/MacOS/TeleDrive"

  if [ -x "$bin_src" ]; then
    info "Stopping existing TeleDrive gracefully..."
    "$bin_src" service stop --quiet 2>/dev/null || "$bin_src" stop --quiet 2>/dev/null || true
  fi

  info "Installing TeleDrive.app to /Applications..."
  hdiutil attach -nobrowse -quiet -mountpoint "$mnt_dir" "$dmg_path"
  rm -rf "$app_dst"
  ditto "${mnt_dir}/TeleDrive.app" "$app_dst"
  hdiutil detach -quiet "$mnt_dir"

  info "Clearing macOS quarantine & applying ad-hoc signature..."
  xattr -cr "$app_dst" 2>/dev/null || true
  codesign --force --deep --sign - "$app_dst" 2>/dev/null || true

  link_dst="/usr/local/bin/drive"
  info "Linking 'drive' CLI to ${link_dst}..."
  if [ -w "/usr/local/bin" ] 2>/dev/null; then
    ln -sf "$bin_src" "$link_dst"
  else
    sudo mkdir -p /usr/local/bin
    sudo ln -sf "$bin_src" "$link_dst"
  fi

  info "Starting TeleDrive & enabling auto-start on Mac startup..."
  "$bin_src" service start
  sleep 1

  ok "TeleDrive installed! Opening Web UI..."
  "$bin_src" open 2>/dev/null || true
  echo ""
  echo "Useful commands:"
  echo "  drive open           # Open TeleDrive Web UI"
  echo "  drive update         # Auto-update to latest release"
  echo "  drive service status # Check background sync & autostart"
}

install_linux() {
  local arch tmp_dir sums_path
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64) ;;
    *) err "Unsupported Linux architecture: ${arch} (x86_64/amd64 supported)" ;;
  esac

  tmp_dir="$(mktemp -d /tmp/teledrive-install.XXXXXX)"
  chmod 0755 "$tmp_dir"
  trap 'rm -rf "$tmp_dir"' EXIT

  sums_path="${tmp_dir}/SHA256SUMS.txt"
  curl -fsSL "${BASE_URL}/SHA256SUMS.txt" -o "$sums_path"

  if command -v apt >/dev/null 2>&1 && command -v dpkg >/dev/null 2>&1; then
    local deb_name="TeleDrive-Ubuntu-Debian.deb"
    local deb_path="${tmp_dir}/${deb_name}"
    info "Downloading ${deb_name}..."
    curl -fL --progress-bar "${BASE_URL}/${deb_name}" -o "$deb_path"
    chmod 0644 "$deb_path"
    verify_sha256 "$deb_path" "$deb_name" "$sums_path"

    info "Installing ${deb_name}..."
    sudo apt install -y "$deb_path"
  else
    local bin_name="drive-Linux-x64"
    local bin_path="${tmp_dir}/${bin_name}"
    info "Downloading ${bin_name}..."
    curl -fL --progress-bar "${BASE_URL}/${bin_name}" -o "$bin_path"
    verify_sha256 "$bin_path" "$bin_name" "$sums_path"
    chmod 0755 "$bin_path"

    info "Installing drive to /usr/local/bin/drive..."
    if [ -w "/usr/local/bin" ] 2>/dev/null; then
      mv "$bin_path" /usr/local/bin/drive
    else
      sudo mkdir -p /usr/local/bin
      sudo mv "$bin_path" /usr/local/bin/drive
    fi
  fi

  info "Starting TeleDrive & enabling auto-start on PC startup..."
  drive service start
  sleep 1

  ok "TeleDrive installed!"
  drive open --no-browser 2>/dev/null || true
  echo ""
  echo "Useful commands:"
  echo "  drive open           # Open TeleDrive Web UI"
  echo "  drive update         # Auto-update to latest release"
  echo "  drive service status # Check background sync & autostart"
}

OS="$(uname -s)"
case "$OS" in
  Darwin) install_macos ;;
  Linux)  install_linux ;;
  *)      err "Unsupported OS: ${OS}. On Windows, download TeleDrive-Windows-Setup.exe from https://github.com/${REPO}/releases/latest" ;;
esac
