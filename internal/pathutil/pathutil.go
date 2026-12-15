// Package pathutil normalizes user-entered filesystem paths, which may be
// whitespace-padded, home-relative (~/...), or relative to the process
// working directory (which differs between terminal and autostart launches).
package pathutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ExpandHome trims surrounding whitespace and expands a leading ~ or ~/ (or
// ~\ on Windows) using the current user's home directory. Unlike Absolute it
// leaves relative paths relative.
func ExpandHome(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expand home directory: %w", err)
		}
		rest := strings.TrimLeft(p[1:], `/\`)
		if rest == "" {
			return filepath.Clean(home), nil
		}
		return filepath.Join(home, rest), nil
	}
	if strings.HasPrefix(p, "~") {
		return "", fmt.Errorf("unsupported home path %q (use ~ or ~/...)", p)
	}
	return p, nil
}

// Absolute trims p, expands ~, and resolves relative paths against the
// current working directory. An empty path stays empty.
func Absolute(p string) (string, error) {
	p, err := ExpandHome(p)
	if err != nil || p == "" {
		return p, err
	}
	if !filepath.IsAbs(p) {
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", fmt.Errorf("resolve path %q: %w", p, err)
		}
		p = abs
	}
	return filepath.Clean(p), nil
}

// Binary normalizes a restic executable setting. A bare command name such as
// "restic" stays bare so PATH lookup keeps working; paths containing a
// separator or ~ are expanded to absolute paths.
func Binary(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "restic", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) ||
		strings.ContainsAny(p, `/\`) || p == "." || p == ".." ||
		strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		return Absolute(p)
	}
	return p, nil
}

// RequireDir resolves p and verifies it is an existing directory.
func RequireDir(p, label string) (string, error) {
	abs, err := Absolute(p)
	if err != nil {
		return "", err
	}
	if abs == "" {
		return "", fmt.Errorf("%s is required", label)
	}
	st, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%s %q does not exist", label, abs)
		}
		return "", fmt.Errorf("%s %q: %w", label, abs, err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s %q is not a folder", label, abs)
	}
	return abs, nil
}

// RequireFile resolves a non-empty p and verifies it is an existing file.
// An empty path is allowed and returns "".
func RequireFile(p, label string) (string, error) {
	abs, err := Absolute(p)
	if err != nil || abs == "" {
		return abs, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%s %q does not exist", label, abs)
		}
		return "", fmt.Errorf("%s %q: %w", label, abs, err)
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s %q is a folder, not a file", label, abs)
	}
	return abs, nil
}
