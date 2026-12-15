package lib

import (
	"strings"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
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
	// Collapse accidental repeated rest: prefixes ("rest:rest:https://...").
	for strings.HasPrefix(strings.ToLower(loc), "rest:rest:") {
		loc = strings.TrimSpace(loc[len("rest:"):])
	}
	lower := strings.ToLower(loc)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "rest:" + loc
	}
	return loc
}

// RESTLocationFromURL turns a Settings REST base URL into a repository
// location idempotently, accepting bare http(s) URLs as well as rest: URLs.
func RESTLocationFromURL(raw string) string {
	loc := NormalizeLocation(raw)
	if loc == "" {
		return ""
	}
	return strings.TrimRight(loc, "/") + "/"
}

// RedactLocation strips embedded credentials from a location for display.
// It never returns userinfo from the input, even when the URL is malformed.
func RedactLocation(loc string) string {
	if creds, err := restic.ParseRESTCredentials(loc); err == nil {
		return creds.RepoUrl
	}
	return redactLocationUserInfo(loc)
}

func redactLocationUserInfo(loc string) string {
	scheme := strings.Index(loc, "://")
	if scheme < 0 {
		return loc
	}
	start := scheme + 3
	end := strings.IndexAny(loc[start:], "/?#")
	if end < 0 {
		end = len(loc) - start
	}
	at := strings.LastIndexByte(loc[start:start+end], '@')
	if at < 0 {
		return loc
	}
	return loc[:start] + "***" + loc[start+at:]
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
