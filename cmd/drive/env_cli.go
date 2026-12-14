package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"localdrive/internal/database"
	"localdrive/internal/envconfig"
)

func isInteractiveStdin() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// loadAppEnv loads the single canonical <dataDir>/.env regardless of CWD or launcher.
// Existing process environment variables always take precedence over file values.
func loadAppEnv(dataDir string) {
	database.LoadDotEnv(envconfig.EnvPath(dataDir))
}

func promptLine(r *bufio.Reader, label, def string) (string, error) {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	val := strings.TrimSpace(line)
	if val == "" {
		return def, nil
	}
	return val, nil
}

func runInteractiveEnvSetup(dataDir string, in io.Reader) (envconfig.FileState, error) {
	cur, err := envconfig.Read(dataDir)
	if err != nil {
		return envconfig.FileState{}, err
	}
	s := cur.Settings
	r := bufio.NewReader(in)

	fmt.Printf("\nTeleDrive .env setup (%s)\n", cur.Path)
	fmt.Println("Press Enter to keep the default shown in [brackets].")

	for {
		rawPort, err := promptLine(r, "Web UI port (PORT)", strconv.Itoa(s.Port))
		if err != nil {
			return envconfig.FileState{}, err
		}
		p, err := strconv.Atoi(rawPort)
		if err != nil || p < 1 || p > 65535 {
			fmt.Println("  Invalid port: enter a number between 1 and 65535.")
			continue
		}
		s.Port = p
		break
	}

	for {
		rawS3, err := promptLine(r, "S3 gateway port (S3_PORT)", strconv.Itoa(s.S3Port))
		if err != nil {
			return envconfig.FileState{}, err
		}
		p, err := strconv.Atoi(rawS3)
		if err != nil || p < 1 || p > 65535 || p == s.Port {
			fmt.Printf("  Invalid S3 port: enter a number between 1 and 65535 different from %d.\n", s.Port)
			continue
		}
		s.S3Port = p
		break
	}

	for {
		rawDB, err := promptLine(r, "Database driver (sqlite or pgsql)", envconfig.NormalizeDBType(s.DBType))
		if err != nil {
			return envconfig.FileState{}, err
		}
		lower := strings.ToLower(strings.TrimSpace(rawDB))
		if lower != "sqlite" && lower != "pgsql" && lower != "postgres" && lower != "postgresql" {
			fmt.Println("  Please enter 'sqlite' or 'pgsql'.")
			continue
		}
		s.DBType = envconfig.NormalizeDBType(lower)
		break
	}

	if s.DBType == "pgsql" {
		dbURL, err := promptLine(r, "PostgreSQL DATABASE_URL (leave blank to enter host/user/db separately)", s.DatabaseURL)
		if err != nil {
			return envconfig.FileState{}, err
		}
		s.DatabaseURL = dbURL
		if strings.TrimSpace(dbURL) == "" {
			if s.DBHost, err = promptLine(r, "DB_HOST", s.DBHost); err != nil {
				return envconfig.FileState{}, err
			}
			if s.DBPort, err = promptLine(r, "DB_PORT", s.DBPort); err != nil {
				return envconfig.FileState{}, err
			}
			if s.DBUser, err = promptLine(r, "DB_USER", s.DBUser); err != nil {
				return envconfig.FileState{}, err
			}
			if s.DBPassword, err = promptLine(r, "DB_PASSWORD", s.DBPassword); err != nil {
				return envconfig.FileState{}, err
			}
			if s.DBName, err = promptLine(r, "DB_NAME", s.DBName); err != nil {
				return envconfig.FileState{}, err
			}
			if s.DBSSLMode, err = promptLine(r, "DB_SSLMODE", s.DBSSLMode); err != nil {
				return envconfig.FileState{}, err
			}
		}
	}

	saved, err := envconfig.SaveStructured(dataDir, s)
	if err != nil {
		return envconfig.FileState{}, err
	}
	fmt.Printf("Saved .env to %s\n\n", saved.Path)
	return saved, nil
}

func maybePromptFirstRunEnv(dataDir string) error {
	if !isInteractiveStdin() {
		return nil
	}
	if _, err := os.Stat(envconfig.EnvPath(dataDir)); err == nil {
		return nil
	}

	r := bufio.NewReader(os.Stdin)
	ans, err := promptLine(r, fmt.Sprintf("No .env config found at %s. Set up .env now? (Y/n)", envconfig.EnvPath(dataDir)), "Y")
	if err != nil {
		return err
	}
	lower := strings.ToLower(strings.TrimSpace(ans))
	if lower == "n" || lower == "no" {
		return nil
	}
	_, err = runInteractiveEnvSetup(dataDir, r)
	return err
}

func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	_, err = runInteractiveEnvSetup(dataDir, os.Stdin)
	return err
}

func runEnv(args []string) error {
	sub := "show"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}

	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")

	switch sub {
	case "show":
		if err := fs.Parse(rest); err != nil {
			return err
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		st, err := envconfig.Read(dataDir)
		if err != nil {
			return err
		}
		redacted := envconfig.Redact(st.Raw)
		if st.Exists {
			fmt.Printf("# Path: %s (secrets redacted)\n\n%s", st.Path, redacted)
		} else {
			fmt.Printf("# No .env file yet at %s (using defaults; run `drive config edit` or `drive setup`)\n\n%s", st.Path, redacted)
		}
		return nil

	case "path":
		if err := fs.Parse(rest); err != nil {
			return err
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		fmt.Println(envconfig.EnvPath(dataDir))
		return nil

	case "edit":
		if err := fs.Parse(rest); err != nil {
			return err
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		st, err := envconfig.EditWithEditor(dataDir, openInEditor)
		if err != nil {
			return err
		}
		fmt.Printf("Saved and validated %s (PORT=%d, S3_PORT=%d, DB_TYPE=%s).\n",
			st.Path, st.Settings.Port, st.Settings.S3Port, envconfig.NormalizeDBType(st.Settings.DBType))
		fmt.Println("To apply changes to a running TeleDrive instance: run `drive stop` and start TeleDrive again.")
		return nil

	case "set":
		// Support both `drive config set KEY=VALUE --data-dir ...` and `drive config set --data-dir ... KEY=VALUE`
		var kvArg string
		var flagArgs []string
		for i := 0; i < len(rest); i++ {
			if strings.HasPrefix(rest[i], "-") {
				flagArgs = append(flagArgs, rest[i])
				if !strings.Contains(rest[i], "=") && i+1 < len(rest) {
					i++
					flagArgs = append(flagArgs, rest[i])
				}
			} else if kvArg == "" {
				kvArg = rest[i]
			}
		}
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		k, v, ok := strings.Cut(kvArg, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return fmt.Errorf("usage: drive config set KEY=VALUE [--data-dir <dir>]")
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		st, err := envconfig.SetKey(dataDir, k, v)
		if err != nil {
			return err
		}
		fmt.Printf("Updated %s in %s.\nTo apply changes, run `drive stop` and restart TeleDrive.\n", strings.TrimSpace(k), st.Path)
		return nil

	default:
		return fmt.Errorf("unknown config subcommand: %s (expected edit, show, path, or set)", sub)
	}
}

func openInEditor(path string) error {
	editor := strings.TrimSpace(os.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	var cmd *exec.Cmd
	switch {
	case editor != "":
		parts := strings.Fields(editor)
		parts = append(parts, path)
		cmd = exec.Command(parts[0], parts[1:]...)
	case runtime.GOOS == "windows":
		cmd = exec.Command("notepad", path)
	case runtime.GOOS == "darwin":
		if _, err := exec.LookPath("nano"); err == nil && isInteractiveStdin() {
			cmd = exec.Command("nano", path)
		} else if _, err := exec.LookPath("open"); err == nil {
			// -W waits for TextEdit/default text editor to close before validating.
			cmd = exec.Command("open", "-W", "-t", path)
		} else {
			cmd = exec.Command("vi", path)
		}
	default:
		bin := "vi"
		if _, err := exec.LookPath("nano"); err == nil {
			bin = "nano"
		}
		cmd = exec.Command(bin, path)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
