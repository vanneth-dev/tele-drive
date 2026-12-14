package envconfig

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultPort   = 8765
	DefaultS3Port = 9000
)

type Settings struct {
	Port        int    `json:"port"`
	S3Port      int    `json:"s3Port"`
	DBType      string `json:"dbType"`
	DatabaseURL string `json:"databaseUrl"`
	DBHost      string `json:"dbHost"`
	DBPort      string `json:"dbPort"`
	DBUser      string `json:"dbUser"`
	DBPassword  string `json:"dbPassword"`
	DBName      string `json:"dbName"`
	DBSSLMode   string `json:"dbSslMode"`
}

type FileState struct {
	Path     string   `json:"path"`
	Exists   bool     `json:"exists"`
	Raw      string   `json:"raw"`
	Settings Settings `json:"settings"`
}

func EnvPath(dataDir string) string {
	return filepath.Join(dataDir, ".env")
}

func DefaultSettings() Settings {
	return Settings{
		Port:      DefaultPort,
		S3Port:    DefaultS3Port,
		DBType:    "sqlite",
		DBHost:    "127.0.0.1",
		DBPort:    "5432",
		DBUser:    "postgres",
		DBName:    "teledrive",
		DBSSLMode: "disable",
	}
}

func NormalizeDBType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pgsql", "postgres", "postgresql", "pg":
		return "pgsql"
	default:
		return "sqlite"
	}
}

func Validate(s Settings) error {
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("PORT must be between 1 and 65535 (got %d)", s.Port)
	}
	if s.S3Port < 1 || s.S3Port > 65535 {
		return fmt.Errorf("S3_PORT must be between 1 and 65535 (got %d)", s.S3Port)
	}
	if s.Port == s.S3Port {
		return fmt.Errorf("PORT and S3_PORT must be different (both %d)", s.Port)
	}
	rawType := strings.ToLower(strings.TrimSpace(s.DBType))
	switch rawType {
	case "", "sqlite", "sqlite3", "pgsql", "postgres", "postgresql", "pg":
	default:
		return fmt.Errorf("DB_TYPE must be 'sqlite' or 'pgsql' (got %q)", s.DBType)
	}
	return nil
}

func ParseKeyValues(raw string) map[string]string {
	out := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

func ParseSettings(raw string) (Settings, error) {
	s := DefaultSettings()
	kv := ParseKeyValues(raw)

	if v, ok := kv["PORT"]; ok && strings.TrimSpace(v) != "" {
		p, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return s, fmt.Errorf("invalid PORT %q: %w", v, err)
		}
		s.Port = p
	}
	if v, ok := kv["S3_PORT"]; ok && strings.TrimSpace(v) != "" {
		p, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return s, fmt.Errorf("invalid S3_PORT %q: %w", v, err)
		}
		s.S3Port = p
	}
	if v, ok := kv["DB_TYPE"]; ok && strings.TrimSpace(v) != "" {
		s.DBType = strings.TrimSpace(v)
	}
	if v, ok := kv["DATABASE_URL"]; ok {
		s.DatabaseURL = v
	}
	if v, ok := kv["DB_HOST"]; ok && v != "" {
		s.DBHost = v
	}
	if v, ok := kv["DB_PORT"]; ok && v != "" {
		s.DBPort = v
	}
	if v, ok := kv["DB_USER"]; ok && v != "" {
		s.DBUser = v
	}
	if v, ok := kv["DB_PASSWORD"]; ok {
		s.DBPassword = v
	}
	if v, ok := kv["DB_NAME"]; ok && v != "" {
		s.DBName = v
	}
	if v, ok := kv["DB_SSLMODE"]; ok && v != "" {
		s.DBSSLMode = v
	}
	return s, nil
}

func formatValue(val string) string {
	if val == "" {
		return ""
	}
	if strings.ContainsAny(val, " \t#\"'\r\n") {
		escaped := strings.ReplaceAll(val, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return val
}

var managedKeys = map[string]bool{
	"PORT":         true,
	"S3_PORT":      true,
	"DB_TYPE":      true,
	"DATABASE_URL": true,
	"DB_HOST":      true,
	"DB_PORT":      true,
	"DB_USER":      true,
	"DB_PASSWORD":  true,
	"DB_NAME":      true,
	"DB_SSLMODE":   true,
}

func Render(s Settings, existingRaw string) string {
	s.DBType = NormalizeDBType(s.DBType)
	var b strings.Builder
	b.WriteString("# TeleDrive configuration (.env)\n")
	b.WriteString("# Restart TeleDrive after editing this file for changes to take effect.\n\n")
	b.WriteString("# Loopback ports\n")
	fmt.Fprintf(&b, "PORT=%d\n", s.Port)
	fmt.Fprintf(&b, "S3_PORT=%d\n\n", s.S3Port)
	b.WriteString("# Database driver: sqlite (default) or pgsql\n")
	fmt.Fprintf(&b, "DB_TYPE=%s\n", s.DBType)

	if s.DBType == "pgsql" {
		if strings.TrimSpace(s.DatabaseURL) != "" {
			fmt.Fprintf(&b, "DATABASE_URL=%s\n", formatValue(strings.TrimSpace(s.DatabaseURL)))
		} else {
			b.WriteString("# DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/teledrive?sslmode=disable\n")
		}
		fmt.Fprintf(&b, "DB_HOST=%s\n", formatValue(fallback(s.DBHost, "127.0.0.1")))
		fmt.Fprintf(&b, "DB_PORT=%s\n", formatValue(fallback(s.DBPort, "5432")))
		fmt.Fprintf(&b, "DB_USER=%s\n", formatValue(fallback(s.DBUser, "postgres")))
		fmt.Fprintf(&b, "DB_PASSWORD=%s\n", formatValue(s.DBPassword))
		fmt.Fprintf(&b, "DB_NAME=%s\n", formatValue(fallback(s.DBName, "teledrive")))
		fmt.Fprintf(&b, "DB_SSLMODE=%s\n", formatValue(fallback(s.DBSSLMode, "disable")))
	} else {
		if strings.TrimSpace(s.DatabaseURL) != "" {
			fmt.Fprintf(&b, "# DATABASE_URL=%s\n", formatValue(strings.TrimSpace(s.DatabaseURL)))
		} else {
			b.WriteString("# DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/teledrive?sslmode=disable\n")
		}
		fmt.Fprintf(&b, "# DB_HOST=%s\n", formatValue(fallback(s.DBHost, "127.0.0.1")))
		fmt.Fprintf(&b, "# DB_PORT=%s\n", formatValue(fallback(s.DBPort, "5432")))
		fmt.Fprintf(&b, "# DB_USER=%s\n", formatValue(fallback(s.DBUser, "postgres")))
		fmt.Fprintf(&b, "# DB_PASSWORD=%s\n", formatValue(s.DBPassword))
		fmt.Fprintf(&b, "# DB_NAME=%s\n", formatValue(fallback(s.DBName, "teledrive")))
		fmt.Fprintf(&b, "# DB_SSLMODE=%s\n", formatValue(fallback(s.DBSSLMode, "disable")))
	}

	// Preserve any extra custom non-managed key=value lines from existing .env.
	var extras []string
	if existingRaw != "" {
		scanner := bufio.NewScanner(strings.NewReader(existingRaw))
		for scanner.Scan() {
			rawLine := scanner.Text()
			trimmed := strings.TrimSpace(rawLine)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			clean := strings.TrimPrefix(trimmed, "export ")
			k, _, ok := strings.Cut(clean, "=")
			if !ok {
				continue
			}
			key := strings.TrimSpace(k)
			if key != "" && !managedKeys[key] {
				extras = append(extras, rawLine)
			}
		}
	}
	if len(extras) > 0 {
		b.WriteString("\n# Custom environment variables\n")
		for _, line := range extras {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func fallback(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}

func Read(dataDir string) (FileState, error) {
	p := EnvPath(dataDir)
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			def := DefaultSettings()
			return FileState{
				Path:     p,
				Exists:   false,
				Raw:      Render(def, ""),
				Settings: def,
			}, nil
		}
		return FileState{}, err
	}
	raw := string(b)
	s, err := ParseSettings(raw)
	if err != nil {
		return FileState{
			Path:     p,
			Exists:   true,
			Raw:      raw,
			Settings: DefaultSettings(),
		}, nil
	}
	s.DBType = NormalizeDBType(s.DBType)
	return FileState{
		Path:     p,
		Exists:   true,
		Raw:      raw,
		Settings: s,
	}, nil
}

func writeAtomic(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".env.tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func SaveStructured(dataDir string, s Settings) (FileState, error) {
	if err := Validate(s); err != nil {
		return FileState{}, err
	}
	p := EnvPath(dataDir)
	existingBytes, _ := os.ReadFile(p)
	rendered := Render(s, string(existingBytes))
	if err := writeAtomic(p, []byte(rendered)); err != nil {
		return FileState{}, err
	}
	return Read(dataDir)
}

func SaveRaw(dataDir string, raw string) (FileState, error) {
	s, err := ParseSettings(raw)
	if err != nil {
		return FileState{}, err
	}
	if err := Validate(s); err != nil {
		return FileState{}, err
	}
	if raw != "" && !strings.HasSuffix(raw, "\n") {
		raw += "\n"
	}
	p := EnvPath(dataDir)
	if err := writeAtomic(p, []byte(raw)); err != nil {
		return FileState{}, err
	}
	return Read(dataDir)
}

func SetKey(dataDir, key, value string) (FileState, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, " =\t\r\n") {
		return FileState{}, fmt.Errorf("invalid env key %q", key)
	}
	st, err := Read(dataDir)
	if err != nil {
		return FileState{}, err
	}
	lines := strings.Split(strings.TrimRight(st.Raw, "\n"), "\n")
	updated := false
	newLine := fmt.Sprintf("%s=%s", key, formatValue(value))
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		uncommented := strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
		uncommented = strings.TrimPrefix(uncommented, "export ")
		k, _, ok := strings.Cut(uncommented, "=")
		if ok && strings.TrimSpace(k) == key {
			lines[i] = newLine
			updated = true
			break
		}
	}
	if !updated {
		lines = append(lines, newLine)
	}
	return SaveRaw(dataDir, strings.Join(lines, "\n")+"\n")
}

// EnvInt returns the parsed positive integer value of the environment variable, or fallbackVal if unset/invalid.
func EnvInt(key string, fallbackVal int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallbackVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > 65535 {
		return fallbackVal
	}
	return v
}

// EnsureFile ensures <dataDir>/.env exists with safe defaults and user-only (0600) permissions.
// Existing files are preserved untouched.
func EnsureFile(dataDir string) (FileState, bool, error) {
	p := EnvPath(dataDir)
	if _, err := os.Stat(p); err == nil {
		st, readErr := Read(dataDir)
		return st, false, readErr
	}
	def := DefaultSettings()
	st, err := SaveStructured(dataDir, def)
	return st, err == nil, err
}

// EditWithEditor copies <dataDir>/.env to a private temp file (0600), opens it via openEditor,
// validates the edited contents before applying, and preserves the last working file if validation fails.
func EditWithEditor(dataDir string, openEditor func(tempPath string) error) (FileState, error) {
	if openEditor == nil {
		return FileState{}, errors.New("editor callback is required")
	}
	cur, _, err := EnsureFile(dataDir)
	if err != nil {
		return FileState{}, err
	}
	dir := filepath.Dir(cur.Path)
	tmp, err := os.CreateTemp(dir, ".env.edit-*")
	if err != nil {
		return FileState{}, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return FileState{}, err
	}
	if _, err := tmp.WriteString(cur.Raw); err != nil {
		tmp.Close()
		return FileState{}, err
	}
	if err := tmp.Close(); err != nil {
		return FileState{}, err
	}

	if err := openEditor(tmpPath); err != nil {
		return FileState{}, fmt.Errorf("editor exited with error (existing .env preserved): %w", err)
	}

	editedBytes, err := os.ReadFile(tmpPath)
	if err != nil {
		return FileState{}, fmt.Errorf("failed to read edited config (existing .env preserved): %w", err)
	}
	editedRaw := string(editedBytes)
	parsed, err := ParseSettings(editedRaw)
	if err != nil {
		return FileState{}, fmt.Errorf("validation failed (existing .env preserved): %s", sanitizeParseErr(err))
	}
	if err := Validate(parsed); err != nil {
		return FileState{}, fmt.Errorf("validation failed (existing .env preserved): %w", err)
	}
	if editedRaw != "" && !strings.HasSuffix(editedRaw, "\n") {
		editedRaw += "\n"
	}
	if err := writeAtomic(cur.Path, []byte(editedRaw)); err != nil {
		return FileState{}, err
	}
	_ = os.Remove(tmpPath)
	cleanup = false
	return Read(dataDir)
}

func sanitizeParseErr(err error) string {
	// Never leak raw secret values in validation errors; only report key-level issue.
	msg := err.Error()
	if strings.Contains(msg, "invalid PORT") {
		return "invalid PORT value (must be an integer between 1 and 65535)"
	}
	if strings.Contains(msg, "invalid S3_PORT") {
		return "invalid S3_PORT value (must be an integer between 1 and 65535)"
	}
	return "invalid configuration syntax"
}

// Redact masks secret values in .env text so they are never printed to terminals or logs.
func Redact(raw string) string {
	var b strings.Builder
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		prefix := ""
		rest := trimmed
		if strings.HasPrefix(rest, "export ") {
			prefix = "export "
			rest = strings.TrimPrefix(rest, "export ")
		}
		k, v, ok := strings.Cut(rest, "=")
		if !ok {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		upper := strings.ToUpper(key)
		switch {
		case upper == "DATABASE_URL" && val != "":
			b.WriteString(prefix + key + "=" + redactURL(val) + "\n")
		case isSecretKey(upper) && val != "":
			b.WriteString(prefix + key + "=********\n")
		default:
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func isSecretKey(upperKey string) bool {
	for _, needle := range []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "API_KEY", "PRIVATE_KEY"} {
		if strings.Contains(upperKey, needle) {
			return true
		}
	}
	return false
}

func redactURL(raw string) string {
	unquoted := strings.Trim(raw, `"'`)
	u, err := url.Parse(unquoted)
	if err != nil || u.User == nil {
		if strings.Contains(unquoted, "@") {
			return "********"
		}
		return raw
	}
	if _, hasPass := u.User.Password(); hasPass {
		u.User = url.UserPassword(u.User.Username(), "********")
		return u.String()
	}
	return raw
}
