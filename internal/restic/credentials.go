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

// redactUserInfo removes any user:password@ section from a URL-like location
// without parsing it, so it is safe to use even for malformed URLs.
func redactUserInfo(loc string) string {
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
	return loc[:start] + loc[start+at+1:]
}

// RedactLocation strips embedded credentials from a location for display,
// logs and error messages. It never returns the password, even when the URL
// is malformed.
func RedactLocation(loc string) string {
	if creds, err := ParseRESTCredentials(loc); err == nil {
		return creds.RepoUrl
	}
	return redactUserInfo(loc)
}

// HasEmbeddedCredentials reports whether a location appears to carry a
// user:password@ section in its authority. It works on malformed URLs too.
func HasEmbeddedCredentials(loc string) bool {
	scheme := strings.Index(loc, "://")
	if scheme < 0 {
		return false
	}
	start := scheme + 3
	end := strings.IndexAny(loc[start:], "/?#")
	if end < 0 {
		end = len(loc) - start
	}
	return strings.IndexByte(loc[start:start+end], '@') >= 0
}

// ParseRESTCredentials removes HTTP basic-auth credentials embedded in a
// rest: location and returns them separately. A location without
// credentials is returned unchanged.
//
//	rest:https://user:pass@example.com/repo/
//	-> rest:https://example.com/repo/, username "user", password "pass"
//
// Errors only ever include the redacted location, never the embedded
// password.
func ParseRESTCredentials(location string) (Credentials, error) {
	creds := Credentials{}
	redacted := redactUserInfo(location)
	if !hasPrefixFold(location, "rest:") {
		return creds, fmt.Errorf("missing rest prefix in url %s", redacted)
	}
	raw := location[len("rest:"):]
	u, err := url.Parse(raw)
	if err != nil {
		detail := err
		if uerr, ok := err.(*url.Error); ok && uerr.Err != nil {
			detail = uerr.Err
		}
		return creds, fmt.Errorf("error when parsing url %s: %v", redacted, detail)
	}
	if u.User == nil {
		return creds, fmt.Errorf("no userinfo in url %s", redacted)
	}
	creds.Username = u.User.Username()
	if p, ok := u.User.Password(); ok {
		creds.Password = p
	}
	if creds.Username == "" && creds.Password == "" {
		return creds, fmt.Errorf("credentials cannot be null in url %s", redacted)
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
