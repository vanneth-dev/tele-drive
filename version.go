package localdrive

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var embeddedVersion string

// VersionOverride can be injected via -ldflags "-X localdrive.VersionOverride=X.Y.Z".
var VersionOverride string

// Version returns the single-source-of-truth TeleDrive release version.
func Version() string {
	if v := strings.TrimSpace(VersionOverride); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	v := strings.TrimSpace(embeddedVersion)
	if v == "" {
		return "0.0.0-dev"
	}
	return strings.TrimPrefix(v, "v")
}
