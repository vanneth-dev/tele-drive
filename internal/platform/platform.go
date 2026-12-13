package platform

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/zalando/go-keyring"
)

const KeyringService = "teledrive-local"

var (
	ErrKeyringUnavailable = errors.New("OS keyring is unavailable or locked")
	ErrKeyringNotFound    = errors.New("keyring entry not found")
	ErrInvalidPath        = errors.New("invalid or unsafe path")
	ErrSymlinkEscape      = errors.New("symlink or junction escapes approved root")
	ErrReservedName       = errors.New("path contains a Windows reserved filename")
)

type Keyring interface {
	Get(service, account string) (string, error)
	Set(service, account, value string) error
	Delete(service, account string) error
}

type OSKeyring struct{}

func (OSKeyring) Get(service, account string) (string, error) {
	val, err := keyring.Get(service, account)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrKeyringNotFound
		}
		return "", fmt.Errorf("%w: %s", ErrKeyringUnavailable, KeyringInstructions())
	}
	return val, nil
}

func (OSKeyring) Set(service, account, value string) error {
	if err := keyring.Set(service, account, value); err != nil {
		return fmt.Errorf("%w: %s", ErrKeyringUnavailable, KeyringInstructions())
	}
	return nil
}

func (OSKeyring) Delete(service, account string) error {
	err := keyring.Delete(service, account)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("%w: %s", ErrKeyringUnavailable, KeyringInstructions())
	}
	return nil
}

func IsKeyringUnavailable(err error) bool {
	return errors.Is(err, ErrKeyringUnavailable)
}

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func IsWindowsReservedName(name string) bool {
	base := name
	if idx := strings.IndexByte(base, '.'); idx >= 0 {
		base = base[:idx]
	}
	base = strings.TrimRight(base, " .")
	return windowsReservedNames[strings.ToUpper(base)]
}

func ValidateRelativePath(rel string) (string, error) {
	if rel == "" {
		return "", ErrInvalidPath
	}
	if strings.ContainsRune(rel, 0) {
		return "", ErrInvalidPath
	}
	normalized := strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(normalized, "/") || strings.HasPrefix(normalized, "//") {
		return "", ErrInvalidPath
	}
	if len(normalized) >= 2 && unicode.IsLetter(rune(normalized[0])) && normalized[1] == ':' {
		return "", ErrInvalidPath
	}
	parts := strings.Split(normalized, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", ErrInvalidPath
		}
		if strings.ContainsRune(seg, ':') {
			return "", ErrInvalidPath
		}
		for _, r := range seg {
			if r < 0x20 || r == 0x7f {
				return "", ErrInvalidPath
			}
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return "", ErrInvalidPath
		}
		if IsWindowsReservedName(seg) {
			return "", fmt.Errorf("%w: %s", ErrReservedName, seg)
		}
		cleanParts = append(cleanParts, seg)
	}
	if len(cleanParts) == 0 {
		return "", ErrInvalidPath
	}
	return path.Join(cleanParts...), nil
}

func ValidateFolderPath(rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" || trimmed == "/" || trimmed == "." {
		return "", nil
	}
	trimmed = strings.TrimPrefix(strings.ReplaceAll(trimmed, "\\", "/"), "/")
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" {
		return "", nil
	}
	return ValidateRelativePath(trimmed)
}

func SafeJoin(root, rel string) (string, error) {
	cleanRel, err := ValidateRelativePath(rel)
	if err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", err
	}

	parts := strings.Split(cleanRel, "/")
	cur := resolvedRoot
	for _, part := range parts {
		next := filepath.Join(cur, part)
		isLink, err := IsSymlinkOrJunction(next)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if isLink {
			target, err := filepath.EvalSymlinks(next)
			if err != nil {
				return "", ErrSymlinkEscape
			}
			if !isWithinRoot(resolvedRoot, target) {
				return "", ErrSymlinkEscape
			}
			return "", ErrSymlinkEscape
		}
		cur = next
	}

	if !isWithinRoot(resolvedRoot, cur) {
		return "", ErrInvalidPath
	}
	return cur, nil
}

func isWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func DetectCaseCollision(existing []string, candidate string) bool {
	lower := strings.ToLower(candidate)
	for _, item := range existing {
		if item != candidate && strings.ToLower(item) == lower {
			return true
		}
	}
	return false
}

func OSName() string {
	return runtime.GOOS
}
