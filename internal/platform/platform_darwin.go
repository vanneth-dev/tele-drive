//go:build darwin

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func AppDataDir(appName string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Library", "Application Support", appName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func OpenBrowser(url string) error {
	return exec.Command("open", url).Start()
}

func KeyringInstructions() string {
	return "Unlock your macOS login keychain in Keychain Access (or run `security unlock-keychain ~/Library/Keychains/login.keychain-db`) and grant access to TeleDrive."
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
