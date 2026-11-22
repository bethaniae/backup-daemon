package restic

import (
	"net/url"
	"strings"
)

// SplitRESTCredentials removes HTTP basic-auth credentials embedded in a
// rest: location and returns them separately. A location without
// credentials is returned unchanged.
//
//	rest:https://user:pass@example.com/repo/
//	-> rest:https://example.com/repo/, username "user", password "pass"
func SplitRESTCredentials(location string) (clean, username, password string) {
	clean = location
	if !hasPrefixFold(location, "rest:") {
		return clean, "", ""
	}
	raw := location[len("rest:"):]
	u, err := url.Parse(raw)
	if err != nil {
		return clean, "", ""
	}
	if u.User == nil {
		return clean, "", ""
	}
	username = u.User.Username()
	if p, ok := u.User.Password(); ok {
		password = p
	}
	if username == "" && password == "" {
		return clean, "", ""
	}
	u.User = nil
	// url.URL.String keeps the path, query and trailing slash. restic accepts
	// the result, and no secret remains in the config or argv.
	clean = "rest:" + u.String()
	return clean, username, password
}

// HasRESTCredentials reports whether a rest: location embeds a password.
func HasRESTCredentials(location string) bool {
	_, _, password := SplitRESTCredentials(location)
	return password != ""
}

// normalizeError trims restic's stderr for an error message.
func normalizeError(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "restic failed"
	}
	return s
}
