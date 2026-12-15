package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	linuxServiceName  = "teledrive.service"
	macosLaunchLabel  = "dev.vanneth.teledrive"
	windowsRunRegPath = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	windowsRunRegName = "TeleDrive"
)

func runService(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: drive service <install|uninstall|status|start|stop> [--data-dir <dir>]")
	}
	sub := args[0]
	rest := args[1:]

	fs := flag.NewFlagSet("service "+sub, flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	quiet := fs.Bool("quiet", false, "Suppress informational output")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}

	switch sub {
	case "install":
		return installBackgroundService(dataDir, *dataDirFlag, *quiet)
	case "uninstall":
		return uninstallBackgroundService(dataDir, *quiet)
	case "status":
		return statusBackgroundService(dataDir)
	case "start":
		return startBackgroundService(dataDir, *dataDirFlag, *quiet)
	case "stop":
		return stopBackgroundService(dataDir, *quiet)
	default:
		return fmt.Errorf("unknown service subcommand: %s (expected install, uninstall, status, start, or stop)", sub)
	}
}

func resolveExecPath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, nil
	}
	return p, nil
}

func linuxServiceUnitPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user", linuxServiceName), nil
}

func macosPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", macosLaunchLabel+".plist"), nil
}

func buildServiceExecArgs(dataDirOverride string) []string {
	args := []string{"serve", "--no-browser", "--no-setup"}
	if strings.TrimSpace(dataDirOverride) != "" {
		args = append(args, "--data-dir", dataDirOverride)
	}
	return args
}

func isLinuxServiceActive() bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return exec.Command("systemctl", "--user", "is-active", "--quiet", linuxServiceName).Run() == nil
}

func isLinuxServiceEnabled() bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	out, err := exec.Command("systemctl", "--user", "is-enabled", linuxServiceName).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "enabled"
}

func isAutostartEnabled() bool {
	switch runtime.GOOS {
	case "linux":
		unitPath, err := linuxServiceUnitPath()
		if err != nil {
			return false
		}
		if _, err := os.Stat(unitPath); err != nil {
			return false
		}
		if _, err := exec.LookPath("systemctl"); err == nil {
			return isLinuxServiceEnabled()
		}
		return true
	case "darwin":
		plistPath, err := macosPlistPath()
		if err != nil {
			return false
		}
		_, err = os.Stat(plistPath)
		return err == nil
	case "windows":
		out, err := exec.Command("reg", "query", windowsRunRegPath, "/v", windowsRunRegName).Output()
		return err == nil && strings.Contains(string(out), windowsRunRegName)
	default:
		return false
	}
}

func installBackgroundService(dataDir, dataDirOverride string, quiet bool) error {
	execPath, err := resolveExecPath()
	if err != nil {
		return err
	}
	execArgs := buildServiceExecArgs(dataDirOverride)

	switch runtime.GOOS {
	case "linux":
		unitPath, err := linuxServiceUnitPath()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(unitPath), 0o700); err != nil {
			return err
		}
		cmdLine := fmt.Sprintf("%q %s", execPath, strings.Join(execArgs, " "))
		unit := fmt.Sprintf(`[Unit]
Description=TeleDrive Background Folder Sync & S3 Gateway
After=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, cmdLine)
		if err := os.WriteFile(unitPath, []byte(unit), 0o600); err != nil {
			return err
		}
		if _, err := exec.LookPath("systemctl"); err == nil {
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
			if !isLinuxServiceActive() {
				if _, alive := readRunningPID(dataDir); alive {
					_, _ = stopRunningInstance(dataDir, true)
				}
			}
			if err := exec.Command("systemctl", "--user", "enable", "--now", linuxServiceName).Run(); err == nil {
				if !quiet {
					fmt.Printf("Installed and started background service (%s).\n", unitPath)
					fmt.Println("TeleDrive will now auto-start on PC startup and sync any files or folders dropped into your approved folders.")
				}
				return nil
			}
		}
		if !quiet {
			fmt.Printf("Wrote user service unit to %s.\n", unitPath)
			fmt.Println("Enable it in a systemd user session with: systemctl --user enable --now teledrive.service")
		}
		return nil

	case "darwin":
		plistPath, err := macosPlistPath()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(plistPath), 0o700); err != nil {
			return err
		}
		home, _ := os.UserHomeDir()
		logPath := filepath.Join(home, "Library", "Logs", "TeleDrive.log")
		var argLines strings.Builder
		fmt.Fprintf(&argLines, "    <string>%s</string>\n", execPath)
		for _, a := range execArgs {
			fmt.Fprintf(&argLines, "    <string>%s</string>\n", a)
		}
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, macosLaunchLabel, argLines.String(), logPath, logPath)
		if err := os.WriteFile(plistPath, []byte(plist), 0o600); err != nil {
			return err
		}
		_ = exec.Command("launchctl", "unload", plistPath).Run()
		if _, alive := readRunningPID(dataDir); alive {
			_, _ = stopRunningInstance(dataDir, true)
		}
		if err := exec.Command("launchctl", "load", "-w", plistPath).Run(); err != nil {
			return fmt.Errorf("wrote %s but launchctl load failed: %w", plistPath, err)
		}
		if !quiet {
			fmt.Printf("Installed and started macOS LaunchAgent (%s).\n", plistPath)
			fmt.Println("TeleDrive will auto-start on login and sync any files or folders dropped into your approved folders.")
		}
		return nil

	case "windows":
		val := fmt.Sprintf(`"%s" %s`, execPath, strings.Join(execArgs, " "))
		if err := exec.Command("reg", "add", windowsRunRegPath, "/v", windowsRunRegName, "/t", "REG_SZ", "/d", val, "/f").Run(); err != nil {
			return fmt.Errorf("failed to register Windows autostart entry: %w", err)
		}
		if _, alive := readRunningPID(dataDir); !alive {
			_ = startDetachedBackgroundService(dataDir, dataDirOverride, true)
		}
		if !quiet {
			fmt.Println("Enabled Windows background auto-start (HKCU Run) and started TeleDrive in the background.")
			fmt.Println("Any files or folders dropped into your approved folders will now auto-sync.")
		}
		return nil

	default:
		return fmt.Errorf("background service install is not supported on %s", runtime.GOOS)
	}
}

func uninstallBackgroundService(dataDir string, quiet bool) error {
	switch runtime.GOOS {
	case "linux":
		if _, err := exec.LookPath("systemctl"); err == nil {
			_ = exec.Command("systemctl", "--user", "disable", "--now", linuxServiceName).Run()
		}
		if unitPath, err := linuxServiceUnitPath(); err == nil {
			_ = os.Remove(unitPath)
		}
		if _, err := exec.LookPath("systemctl"); err == nil {
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		}
	case "darwin":
		if plistPath, err := macosPlistPath(); err == nil {
			_ = exec.Command("launchctl", "unload", "-w", plistPath).Run()
			_ = os.Remove(plistPath)
		}
	case "windows":
		_ = exec.Command("reg", "delete", windowsRunRegPath, "/v", windowsRunRegName, "/f").Run()
	}
	_, _ = stopRunningInstance(dataDir, quiet)
	if !quiet {
		fmt.Println("Removed TeleDrive background auto-start service.")
	}
	return nil
}

func startBackgroundService(dataDir, dataDirOverride string, quiet bool) error {
	if pid, alive := readRunningPID(dataDir); alive && isAutostartEnabled() {
		if !quiet {
			fmt.Printf("TeleDrive is already running in the background (PID %d) with autostart enabled.\n", pid)
		}
		return nil
	}
	if err := installBackgroundService(dataDir, dataDirOverride, quiet); err == nil {
		// On headless Linux without a systemd user session, installBackgroundService writes the unit
		// file but cannot start it via systemctl; fall back to launching a detached background process.
		if runtime.GOOS == "linux" && !isLinuxServiceActive() {
			if _, alive := readRunningPID(dataDir); !alive {
				return startDetachedBackgroundService(dataDir, dataDirOverride, quiet)
			}
		}
		return nil
	}
	return startDetachedBackgroundService(dataDir, dataDirOverride, quiet)
}

func startDetachedBackgroundService(dataDir, dataDirOverride string, quiet bool) error {
	if pid, alive := readRunningPID(dataDir); alive {
		if !quiet {
			fmt.Printf("TeleDrive is already running in the background (PID %d).\n", pid)
		}
		return nil
	}
	execPath, err := resolveExecPath()
	if err != nil {
		return err
	}
	cmd := exec.Command(execPath, buildServiceExecArgs(dataDirOverride)...)
	logFile, err := os.OpenFile(filepath.Join(dataDir, "teledrive.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	if err := cmd.Start(); err != nil {
		if logFile != nil {
			logFile.Close()
		}
		return err
	}
	if logFile != nil {
		_ = logFile.Close()
	}
	if !quiet {
		fmt.Printf("Started TeleDrive in the background (PID %d). Logs: %s\n", cmd.Process.Pid, filepath.Join(dataDir, "teledrive.log"))
	}
	return nil
}

func stopBackgroundService(dataDir string, quiet bool) error {
	switch runtime.GOOS {
	case "linux":
		if isLinuxServiceActive() {
			if err := exec.Command("systemctl", "--user", "stop", linuxServiceName).Run(); err == nil {
				if !quiet {
					fmt.Println("TeleDrive background service stopped cleanly (autostart remains enabled; run `drive service uninstall` to disable).")
				}
				return nil
			}
		}
	case "darwin":
		if plistPath, err := macosPlistPath(); err == nil {
			if _, err := os.Stat(plistPath); err == nil {
				_ = exec.Command("launchctl", "unload", plistPath).Run()
			}
		}
	}
	_, err := stopRunningInstance(dataDir, quiet)
	return err
}

func statusBackgroundService(dataDir string) error {
	pid, alive := readRunningPID(dataDir)
	if alive {
		fmt.Printf("Status: running (PID %d)\n", pid)
		if rt, ok := readRunningRuntime(dataDir); ok {
			fmt.Printf("Web UI: http://127.0.0.1:%d (run `drive open` to launch in browser)\n", rt.Port)
		}
	} else {
		fmt.Println("Status: stopped")
	}

	switch runtime.GOOS {
	case "linux":
		if unitPath, err := linuxServiceUnitPath(); err == nil {
			if _, err := os.Stat(unitPath); err == nil {
				if _, err := exec.LookPath("systemctl"); err == nil {
					if isLinuxServiceEnabled() {
						fmt.Printf("Autostart: enabled (%s)\n", unitPath)
					} else {
						fmt.Printf("Autostart: disabled (%s) — run `drive service start` to enable\n", unitPath)
					}
					return nil
				}
				fmt.Printf("Autostart: unit present (%s)\n", unitPath)
				return nil
			}
		}
		fmt.Println("Autostart: not installed (run `drive service start` to enable)")
	case "darwin":
		if plistPath, err := macosPlistPath(); err == nil {
			if _, err := os.Stat(plistPath); err == nil {
				fmt.Printf("Autostart: enabled (%s)\n", plistPath)
				return nil
			}
		}
		fmt.Println("Autostart: not installed (run `drive service start` to enable)")
	case "windows":
		out, err := exec.Command("reg", "query", windowsRunRegPath, "/v", windowsRunRegName).Output()
		if err == nil && strings.Contains(string(out), windowsRunRegName) {
			fmt.Println("Autostart: enabled (HKCU Run)")
		} else {
			fmt.Println("Autostart: not installed (run `drive.exe service start` to enable)")
		}
	}
	return nil
}
