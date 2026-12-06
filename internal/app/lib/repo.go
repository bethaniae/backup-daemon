package lib

import (
	"strings"

	"github.com/bethaniae/backup-daemon/internal/config"
)

func RepoName(cfg config.Config, id string) string {
	if r := cfg.FindRepository(id); r != nil {
		return r.Name
	}
	return "(missing source)"
}

// isValidRepositoryLocation reports whether restic can be pointed at loc.
func IsValidRepositoryLocation(loc string) bool {
	// restic accepts absolute and relative local paths as well as every
	// scheme prefix. Only emptiness is clearly invalid.
	return strings.TrimSpace(loc) != ""
}

func NormalizeLocation(loc string) string {
	loc = strings.TrimSpace(loc)
	lower := strings.ToLower(loc)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "rest:" + loc
	}
	return loc
}

func ParseList(text string, sep string) []string {
	var out []string
	for _, part := range strings.Split(text, sep) {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
