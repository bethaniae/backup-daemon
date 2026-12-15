package restic

import (
	"fmt"
	"net/url"
	"strings"
)

type Credentials struct {
	RepoUrl  string
	Username string
	Password string
}

// NormalizeLocation trims whitespace and makes a rest location canonical:
// bare http(s) URLs get the rest: prefix, and accidental repeated rest:
// prefixes are collapsed.
func NormalizeLocation(loc string) string {
	loc = strings.TrimSpace(loc)
	for hasPrefixFold(strings.TrimSpace(loc), "rest:") {
		rest := strings.TrimSpace(loc[len("rest:"):])
		if hasPrefixFold(rest, "rest:") {
			loc = rest
			continue
		}
		break
	}
	lower := strings.ToLower(loc)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "rest:" + loc
	}
	return loc
}

// RESTLocationFromURL turns a Settings REST base URL into a repository
// location idempotently, accepting bare http(s) URLs, rest: URLs, surrounding
// whitespace and repeated trailing slashes.
func RESTLocationFromURL(raw string) string {
	loc := NormalizeLocation(raw)
	if loc == "" {
		return ""
	}
	return strings.TrimRight(loc, "/") + "/"
}

// ParseRESTCredentials removes HTTP basic-auth credentials embedded in a
// rest: location and returns them separately. A location without
// credentials is returned unchanged.
//
//	rest:https://user:pass@example.com/repo/
//	-> rest:https://example.com/repo/, username "user", password "pass"
func ParseRESTCredentials(location string) (Credentials, error) {
	creds := Credentials{}
	if !hasPrefixFold(location, "rest:") {
		return creds, fmt.Errorf("missing rest prefix in url %s", location)
	}
	raw := location[len("rest:"):]
	u, err := url.Parse(raw)
	if err != nil {
		return creds, fmt.Errorf("error when parsing url: %w", err)
	}
	if u.User == nil {
		return creds, fmt.Errorf("user is nil from url: %s", location)
	}
	creds.Username = u.User.Username()
	if p, ok := u.User.Password(); ok {
		creds.Password = p
	}
	if creds.Username == "" && creds.Password == "" {
		return creds, fmt.Errorf("credentials cannot be null in url: %s", location)
	}
	u.User = nil

	creds.RepoUrl = "rest:" + u.String()
	return creds, nil
}

// normalizeError trims restic's stderr for an error message.
func normalizeError(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "restic failed"
	}
	return s
}
