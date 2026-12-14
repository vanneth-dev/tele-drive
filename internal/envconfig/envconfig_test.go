package envconfig

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestSaveStructuredAndPreserveExtras(t *testing.T) {
	dir := t.TempDir()

	// Seed with a custom variable
	if _, err := SaveRaw(dir, "PORT=8765\nS3_PORT=9000\nDB_TYPE=sqlite\nCUSTOM_FLAG=hello\n"); err != nil {
		t.Fatalf("SaveRaw: %v", err)
	}

	st, err := SaveStructured(dir, Settings{
		Port:        8766,
		S3Port:      9001,
		DBType:      "pgsql",
		DatabaseURL: "postgres://u:p@127.0.0.1:5432/teledrive?sslmode=disable",
		DBHost:      "127.0.0.1",
		DBPort:      "5432",
		DBUser:      "u",
		DBPassword:  "p",
		DBName:      "teledrive",
		DBSSLMode:   "disable",
	})
	if err != nil {
		t.Fatalf("SaveStructured: %v", err)
	}
	if !st.Exists {
		t.Fatal("expected Exists=true")
	}
	if st.Settings.Port != 8766 || st.Settings.S3Port != 9001 || st.Settings.DBType != "pgsql" {
		t.Fatalf("unexpected settings: %+v", st.Settings)
	}
	if !strings.Contains(st.Raw, "CUSTOM_FLAG=hello") {
		t.Fatalf("expected custom variable to be preserved, got:\n%s", st.Raw)
	}
	info, err := os.Stat(st.Path)
	if err != nil {
		t.Fatalf("stat .env: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
}

func TestValidationRejectsSamePortOrInvalidDBType(t *testing.T) {
	dir := t.TempDir()
	if _, err := SaveStructured(dir, Settings{Port: 8765, S3Port: 8765, DBType: "sqlite"}); err == nil {
		t.Fatal("expected error when PORT == S3_PORT")
	}
	if _, err := SaveRaw(dir, "PORT=8765\nS3_PORT=9000\nDB_TYPE=mysql\n"); err == nil {
		t.Fatal("expected error for invalid DB_TYPE")
	}
}

func TestSetKey(t *testing.T) {
	dir := t.TempDir()
	st, err := SetKey(dir, "PORT", "8899")
	if err != nil {
		t.Fatalf("SetKey PORT: %v", err)
	}
	if st.Settings.Port != 8899 {
		t.Fatalf("expected PORT=8899, got %d", st.Settings.Port)
	}
	st, err = SetKey(dir, "MY_CUSTOM", "abc 123")
	if err != nil {
		t.Fatalf("SetKey MY_CUSTOM: %v", err)
	}
	kv := ParseKeyValues(st.Raw)
	if kv["MY_CUSTOM"] != "abc 123" {
		t.Fatalf("expected MY_CUSTOM='abc 123', got %q", kv["MY_CUSTOM"])
	}
}

func TestEditWithEditorRollbackAndApply(t *testing.T) {
	dir := t.TempDir()
	initial, err := SaveStructured(dir, Settings{Port: 8765, S3Port: 9000, DBType: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}

	// Invalid edit must fail AND keep last working .env untouched
	_, err = EditWithEditor(dir, func(tmpPath string) error {
		return os.WriteFile(tmpPath, []byte("PORT=8765\nS3_PORT=8765\nDB_TYPE=sqlite\n"), 0o600)
	})
	if err == nil {
		t.Fatal("expected validation failure for duplicate ports")
	}
	afterFail, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if afterFail.Raw != initial.Raw {
		t.Fatalf("expected existing .env preserved on failure, got:\n%s", afterFail.Raw)
	}

	// Valid edit must apply atomically
	applied, err := EditWithEditor(dir, func(tmpPath string) error {
		return os.WriteFile(tmpPath, []byte("PORT=8770\nS3_PORT=9010\nDB_TYPE=sqlite\n"), 0o600)
	})
	if err != nil {
		t.Fatalf("valid edit failed: %v", err)
	}
	if applied.Settings.Port != 8770 || applied.Settings.S3Port != 9010 {
		t.Fatalf("unexpected applied settings: %+v", applied.Settings)
	}
}

func TestRedactSecrets(t *testing.T) {
	raw := "PORT=8765\nDB_PASSWORD=super-secret-pass\nDATABASE_URL=postgres://user:my-db-pass@127.0.0.1:5432/teledrive?sslmode=disable\nCUSTOM_TOKEN=tok-12345\n"
	redacted := Redact(raw)
	for _, secret := range []string{"super-secret-pass", "my-db-pass", "tok-12345"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("secret %q leaked in redacted output:\n%s", secret, redacted)
		}
	}
	if !strings.Contains(redacted, "PORT=8765") {
		t.Fatalf("expected non-secret PORT preserved, got:\n%s", redacted)
	}
}
