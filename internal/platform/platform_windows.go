//go:build windows

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func AppDataDir(appName string) (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, appName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func OpenBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

func KeyringInstructions() string {
	return "Ensure Windows Credential Manager is enabled and your user profile is unlocked (Control Panel -> Credential Manager -> Windows Credentials)."
}

func StopServiceInstructions(pid int) string {
	return fmt.Sprintf("Press Ctrl+C in this terminal, or run `taskkill /PID %d /F` in PowerShell/Command Prompt.", pid)
}

func IsSymlinkOrJunction(p string) (bool, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return true, nil
	}
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		const fileAttributeReparsePoint = 0x0400
		if data.FileAttributes&fileAttributeReparsePoint != 0 {
			return true, nil
		}
	}
	return false, nil
}
