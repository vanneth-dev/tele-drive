package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	localdrive "localdrive"
	"localdrive/internal/platform"
)

const githubRepo = "vanneth-dev/tele-drive"

type installKind string

const (
	installDeb          installKind = "deb"
	installMacOSApp     installKind = "macos-app"
	installWindowsSetup installKind = "windows-setup"
	installStandalone   installKind = "standalone"
)

func detectInstallKind(execPath string) installKind {
	clean := filepath.Clean(execPath)
	lower := strings.ToLower(clean)
	switch runtime.GOOS {
	case "linux":
		if clean == "/usr/bin/drive" {
			return installDeb
		}
	case "darwin":
		if strings.Contains(lower, ".app/contents/macos/") {
			return installMacOSApp
		}
	case "windows":
		uninst := filepath.Join(filepath.Dir(clean), "unins000.exe")
		if _, err := os.Stat(uninst); err == nil {
			return installWindowsSetup
		}
	}
	return installStandalone
}

type runtimeState struct {
	PID          int    `json:"pid"`
	Port         int    `json:"port"`
	BootstrapURL string `json:"bootstrapUrl"`
}

func pidFilePath(dataDir string) string {
	return filepath.Join(dataDir, "teledrive.pid")
}

func runtimeFilePath(dataDir string) string {
	return filepath.Join(dataDir, "runtime.json")
}

func writeRuntimeState(dataDir string, port int, bootstrapURL string) error {
	_ = os.WriteFile(pidFilePath(dataDir), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
	b, err := json.Marshal(runtimeState{
		PID:          os.Getpid(),
		Port:         port,
		BootstrapURL: bootstrapURL,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(runtimeFilePath(dataDir), b, 0o600)
}

func removeRuntimeState(dataDir string) {
	_ = os.Remove(pidFilePath(dataDir))
	_ = os.Remove(runtimeFilePath(dataDir))
}

func readRunningRuntime(dataDir string) (runtimeState, bool) {
	b, err := os.ReadFile(runtimeFilePath(dataDir))
	if err != nil {
		return runtimeState{}, false
	}
	var st runtimeState
	if err := json.Unmarshal(b, &st); err != nil || st.PID <= 0 || st.Port <= 0 || st.BootstrapURL == "" {
		return runtimeState{}, false
	}
	if !isProcessAlive(st.PID) {
		removeRuntimeState(dataDir)
		return runtimeState{}, false
	}
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/auth/status", st.Port))
	if err != nil {
		return runtimeState{}, false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return runtimeState{}, false
	}
	return st, true
}

func runOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	noBrowser := fs.Bool("no-browser", false, "Print login URL without opening browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	rt, ok := readRunningRuntime(dataDir)
	if !ok {
		return errors.New("TeleDrive is not currently running (start it with `drive serve` or `drive service start`)")
	}
	fmt.Printf("TeleDrive is running in the background (PID %d) on http://127.0.0.1:%d\n", rt.PID, rt.Port)
	fmt.Printf("Open this URL to sign in locally:\n  %s\n", rt.BootstrapURL)
	if !*noBrowser {
		_ = platform.OpenBrowser(rt.BootstrapURL)
	}
	return nil
}

func removePIDFile(dataDir string) {
	removeRuntimeState(dataDir)
}

func readRunningPID(dataDir string) (int, bool) {
	b, err := os.ReadFile(pidFilePath(dataDir))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	if !isProcessAlive(pid) {
		_ = os.Remove(pidFilePath(dataDir))
		return 0, false
	}
	return pid, true
}

func isProcessAlive(pid int) bool {
	if runtime.GOOS == "windows" {
		out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH").Output()
		return err == nil && strings.Contains(string(out), strconv.Itoa(pid))
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

func stopRunningInstance(dataDir string, quiet bool) (bool, error) {
	pid, alive := readRunningPID(dataDir)
	if !alive {
		if !quiet {
			fmt.Println("TeleDrive is not currently running.")
		}
		return false, nil
	}
	if !quiet {
		fmt.Printf("Stopping TeleDrive (PID %d) gracefully...\n", pid)
		fmt.Println("Active backups will pause safely; already-uploaded versions remain intact and pending files resume on next start.")
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/PID", strconv.Itoa(pid)).Run()
	} else {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !isProcessAlive(pid) {
			removePIDFile(dataDir)
			if !quiet {
				fmt.Println("TeleDrive stopped cleanly.")
			}
			return true, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return true, fmt.Errorf("TeleDrive (PID %d) did not exit within 10s; stop it manually before retrying", pid)
}

func runStop(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	quiet := fs.Bool("quiet", false, "Suppress informational output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	_, err = stopRunningInstance(dataDir, *quiet)
	return err
}

func runVersion() {
	fmt.Printf("TeleDrive %s (%s/%s)\n", localdrive.Version(), runtime.GOOS, runtime.GOARCH)
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func compareSemver(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemverParts(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		out[i], _ = strconv.Atoi(parts[i])
	}
	return out
}

func expectedAssetName(kind installKind) string {
	switch kind {
	case installDeb:
		return "TeleDrive-Ubuntu-Debian.deb"
	case installMacOSApp:
		if runtime.GOARCH == "arm64" {
			return "TeleDrive-macOS-Apple-Silicon.dmg"
		}
		return "TeleDrive-macOS-Intel.dmg"
	case installWindowsSetup:
		return "TeleDrive-Windows-Setup.exe"
	default:
		switch runtime.GOOS {
		case "darwin":
			if runtime.GOARCH == "arm64" {
				return "drive-macOS-Apple-Silicon"
			}
			return "drive-macOS-Intel"
		case "windows":
			return "drive-Windows-x64.exe"
		default:
			return "drive-Linux-x64"
		}
	}
}

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	checkOnly := fs.Bool("check", false, "Check for updates without installing")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	loadAppEnv(dataDir)
	execPath, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	kind := detectInstallKind(execPath)
	current := localdrive.Version()
	fmt.Printf("Installed: TeleDrive %s (%s/%s, method: %s)\n", current, runtime.GOOS, runtime.GOARCH, kind)

	ghToken := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if ghToken == "" {
		ghToken = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}

	client := &http.Client{Timeout: 30 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+githubRepo+"/releases/latest", nil)
	req.Header.Set("User-Agent", "TeleDrive/"+current)
	if ghToken != "" {
		req.Header.Set("Authorization", "Bearer "+ghToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to check GitHub Releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		if ghToken == "" {
			return fmt.Errorf("no public release found (HTTP 404): either %s is a Private repository (set GITHUB_TOKEN or make the repo Public on GitHub) or the latest release workflow is still building", githubRepo)
		}
		return fmt.Errorf("no published release found in %s (HTTP 404); wait for the Release workflow to finish", githubRepo)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub Releases API returned HTTP %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	fmt.Printf("Latest:    TeleDrive %s (%s)\n", latest, rel.HTMLURL)

	if compareSemver(current, latest) >= 0 {
		fmt.Println("You are already on the latest version.")
		return nil
	}

	assetName := expectedAssetName(kind)
	if *checkOnly {
		fmt.Printf("Update available: %s -> %s (artifact: %s)\n", current, latest, assetName)
		fmt.Println("Run `drive update` to download, verify SHA-256, and upgrade while preserving your settings and database.")
		return nil
	}

	var assetURL, sumsURL string
	for _, a := range rel.Assets {
		dl := a.BrowserDownloadURL
		if ghToken != "" && a.URL != "" {
			dl = a.URL
		}
		if a.Name == assetName {
			assetURL = dl
		}
		if a.Name == "SHA256SUMS.txt" {
			sumsURL = dl
		}
	}
	if assetURL == "" {
		return fmt.Errorf("release %s does not contain expected asset %s", rel.TagName, assetName)
	}
	_ = yes // Kept for backward compatibility; `drive update` applies automatically.

	tmpDir, err := os.MkdirTemp("", "teledrive-update-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	downloadPath := filepath.Join(tmpDir, assetName)
	fmt.Printf("Downloading %s...\n", assetName)
	if err := downloadFile(client, assetURL, downloadPath, ghToken); err != nil {
		return err
	}

	if sumsURL != "" {
		sumsPath := filepath.Join(tmpDir, "SHA256SUMS.txt")
		if err := downloadFile(client, sumsURL, sumsPath, ghToken); err != nil {
			return fmt.Errorf("failed to download SHA256SUMS.txt: %w", err)
		}
		if err := verifyFileSHA256(downloadPath, assetName, sumsPath); err != nil {
			return err
		}
		fmt.Println("Verified SHA-256 checksum.")
	}

	wasAutostart := isAutostartEnabled()
	wasRunning, _ := stopRunningInstance(dataDir, false)

	switch kind {
	case installDeb:
		_ = os.Chmod(tmpDir, 0o755)
		_ = os.Chmod(downloadPath, 0o644)
		// Older .deb prerm scripts ran `pkill -TERM -x drive`, which would terminate `drive update` itself.
		// Ignore SIGTERM during apt install so the upgrade finishes and restarts TeleDrive cleanly.
		signal.Ignore(syscall.SIGTERM)
		defer signal.Reset(syscall.SIGTERM)
		fmt.Printf("Installing %s automatically...\n", assetName)
		aptCmd := exec.Command("sudo", "apt", "install", "-y", downloadPath)
		aptCmd.Stdin = os.Stdin
		aptCmd.Stdout = os.Stdout
		aptCmd.Stderr = os.Stderr
		if err := aptCmd.Run(); err != nil {
			return fmt.Errorf("automatic apt install failed: %w", err)
		}
		restartAfterUpdate(dataDir, *dataDirFlag, wasRunning, wasAutostart)
		fmt.Printf("Updated TeleDrive to %s! Your settings, database, and backups in %s are preserved.\n", latest, dataDir)
		return nil

	case installMacOSApp:
		fmt.Printf("Installing %s to /Applications/TeleDrive.app...\n", assetName)
		if err := upgradeMacOSDMG(downloadPath); err != nil {
			return fmt.Errorf("automatic macOS upgrade failed: %w", err)
		}
		restartAfterUpdate(dataDir, *dataDirFlag, wasRunning, wasAutostart)
		fmt.Printf("Updated TeleDrive to %s! Your settings, database, and backups in %s are preserved.\n", latest, dataDir)
		return nil

	case installWindowsSetup:
		fmt.Printf("Installing %s silently...\n", assetName)
		cmd := exec.Command(downloadPath, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("automatic Windows upgrade failed: %w", err)
		}
		restartAfterUpdate(dataDir, *dataDirFlag, wasRunning, wasAutostart)
		fmt.Printf("Updated TeleDrive to %s! Your settings, database, and backups in %s are preserved.\n", latest, dataDir)
		return nil

	default:
		if runtime.GOOS == "windows" {
			oldPath := execPath + ".old"
			_ = os.Remove(oldPath)
			if err := os.Rename(execPath, oldPath); err != nil {
				return fmt.Errorf("failed to stage old executable: %w", err)
			}
			if err := copyFileMode(downloadPath, execPath, 0o755); err != nil {
				_ = os.Rename(oldPath, execPath)
				return err
			}
			_ = exec.Command("cmd", "/C", "ping 127.0.0.1 -n 2 >NUL & del /F /Q "+strconv.Quote(oldPath)).Start()
		} else {
			if err := replaceExecutable(execPath, downloadPath); err != nil {
				return err
			}
		}
		restartAfterUpdate(dataDir, *dataDirFlag, wasRunning, wasAutostart)
		fmt.Printf("Updated %s to TeleDrive %s! Your settings, database, and backups in %s are preserved.\n", execPath, latest, dataDir)
		return nil
	}
}

func upgradeMacOSDMG(dmgPath string) error {
	mntDir, err := os.MkdirTemp("", "teledrive-dmg-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(mntDir)

	if err := exec.Command("hdiutil", "attach", "-nobrowse", "-quiet", "-mountpoint", mntDir, dmgPath).Run(); err != nil {
		return err
	}
	defer func() {
		_ = exec.Command("hdiutil", "detach", "-quiet", mntDir).Run()
	}()

	srcApp := filepath.Join(mntDir, "TeleDrive.app")
	dstApp := "/Applications/TeleDrive.app"
	_ = os.RemoveAll(dstApp)
	if err := exec.Command("ditto", srcApp, dstApp).Run(); err != nil {
		return err
	}
	_ = exec.Command("xattr", "-cr", dstApp).Run()
	_ = exec.Command("codesign", "--force", "--deep", "--sign", "-", dstApp).Run()
	return nil
}

func restartAfterUpdate(dataDir, dataDirOverride string, wasRunning, wasAutostart bool) {
	switch runtime.GOOS {
	case "linux":
		if unitPath, err := linuxServiceUnitPath(); err == nil {
			if _, err := os.Stat(unitPath); err == nil && (wasAutostart || isLinuxServiceEnabled()) {
				_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
				_ = exec.Command("systemctl", "--user", "enable", "--now", linuxServiceName).Run()
				_ = exec.Command("systemctl", "--user", "restart", linuxServiceName).Run()
				return
			}
		}
	case "darwin":
		if plistPath, err := macosPlistPath(); err == nil {
			if _, err := os.Stat(plistPath); err == nil {
				_ = exec.Command("launchctl", "unload", plistPath).Run()
				_ = exec.Command("launchctl", "load", "-w", plistPath).Run()
				return
			}
		}
	}
	if wasRunning {
		_ = startDetachedBackgroundService(dataDir, dataDirOverride, false)
	}
}

func downloadFile(client *http.Client, url, dest, ghToken string) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if ghToken != "" && strings.Contains(url, "api.github.com/") {
		req.Header.Set("Authorization", "Bearer "+ghToken)
		req.Header.Set("Accept", "application/octet-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s returned HTTP %d", url, resp.StatusCode)
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func verifyFileSHA256(filePath, assetName, sumsPath string) error {
	sumsBytes, err := os.ReadFile(sumsPath)
	if err != nil {
		return err
	}
	var expected string
	scanner := bufio.NewScanner(strings.NewReader(string(sumsBytes)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == assetName {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if expected == "" {
		return fmt.Errorf("checksum for %s not found in SHA256SUMS.txt", assetName)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("SHA-256 mismatch for %s (expected %s, got %s)", assetName, expected, actual)
	}
	return nil
}

func replaceExecutable(destPath, srcPath string) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".drive-update-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	if err := copyFileMode(srcPath, tmpPath, 0o755); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func copyFileMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func runUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	purgeData := fs.Bool("purge-data", false, "Also delete personal settings (.env), SQLite database, and backup metadata")
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	loadAppEnv(dataDir)
	execPath, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	kind := detectInstallKind(execPath)

	if !*yes && isInteractiveStdin() {
		r := bufio.NewReader(os.Stdin)
		msg := fmt.Sprintf("Uninstall TeleDrive (%s)? Personal data in %s will be PRESERVED. Continue? (y/N)", kind, dataDir)
		if *purgeData {
			msg = fmt.Sprintf("Uninstall TeleDrive (%s) AND DELETE personal data in %s? Continue? (y/N)", kind, dataDir)
		}
		ans, _ := promptLine(r, msg, "N")
		if !strings.EqualFold(strings.TrimSpace(ans), "y") && !strings.EqualFold(strings.TrimSpace(ans), "yes") {
			fmt.Println("Uninstall cancelled.")
			return nil
		}
	}

	// Remove any background autostart service (systemd / LaunchAgent / Windows Run) and stop running instance.
	_ = uninstallBackgroundService(dataDir, true)
	if _, err := stopRunningInstance(dataDir, false); err != nil {
		return err
	}

	switch kind {
	case installDeb:
		fmt.Println("TeleDrive was installed via Debian/Ubuntu package (.deb).")
		fmt.Println("Run the following command to remove the binary and desktop launcher:")
		fmt.Println("  sudo apt remove teledrive")
	case installWindowsSetup:
		uninst := filepath.Join(filepath.Dir(execPath), "unins000.exe")
		fmt.Printf("Launching Windows uninstaller (%s)...\n", uninst)
		if err := exec.Command(uninst).Start(); err != nil {
			return err
		}
	case installMacOSApp:
		idx := strings.Index(strings.ToLower(execPath), ".app/")
		if idx > 0 {
			appBundle := execPath[:idx+4]
			if err := os.RemoveAll(appBundle); err != nil {
				return fmt.Errorf("failed to remove %s: %w", appBundle, err)
			}
			fmt.Printf("Removed %s.\n", appBundle)
		}
		if home, err := os.UserHomeDir(); err == nil {
			plist := filepath.Join(home, "Library", "LaunchAgents", "dev.vanneth.teledrive.plist")
			if _, err := os.Stat(plist); err == nil {
				_ = os.Remove(plist)
				fmt.Printf("Removed LaunchAgent %s.\n", plist)
			}
		}
	default:
		if runtime.GOOS == "windows" {
			fmt.Printf("Delete the standalone binary to complete removal:\n  Remove-Item %q\n", execPath)
		} else {
			if err := os.Remove(execPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("failed to remove %s: %w", execPath, err)
			}
			fmt.Printf("Removed %s.\n", execPath)
		}
	}

	if *purgeData {
		if err := os.RemoveAll(dataDir); err != nil {
			return fmt.Errorf("failed to remove personal data directory %s: %w", dataDir, err)
		}
		fmt.Printf("Deleted personal data directory: %s\n", dataDir)
	} else {
		fmt.Printf("Preserved personal settings (.env), SQLite database, and backup metadata in:\n  %s\n", dataDir)
	}
	return nil
}
