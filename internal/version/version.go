// Package version holds the build-time version of the application.
package version

// Value is set at build time with -ldflags "-X .../internal/version.Value=x.y.z".
// Development builds report "dev".
var Value = "dev"

// Full may hold a version with a commit hash. It falls back to Value.
var Full = ""

// Current returns the bare version, e.g. "1.2.3".
func Current() string { return Value }

// Informational returns the full version, including a commit when provided.
func Informational() string {
	if Full != "" {
		return Full
	}
	return Value
}
