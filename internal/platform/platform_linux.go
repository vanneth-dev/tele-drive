//go:build linux

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func AppDataDir(appName string) (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(base, appName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func OpenBrowser(url string) error {
	return exec.Command("xdg-open", url).Start()
}

func KeyringInstructions() string {
	return "Ensure a Secret Service daemon (gnome-keyring-daemon or KWallet) is installed, running, and unlocked in your D-Bus session (e.g., `eval $(gnome-keyring-daemon --start --components=secrets)`)."
}

func StopServiceInstructions(pid int) string {
	return fmt.Sprintf("Press Ctrl+C in this terminal, or run `kill %d` (or `pkill -f \"drive serve\"`) in another terminal.", pid)
}

func IsSymlinkOrJunction(p string) (bool, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return false, err
	}
	return info.Mode()&os.ModeSymlink != 0, nil
}
