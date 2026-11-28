package restic

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/docker/docker/libcontainerd/local"
)

type Credentials struct {
	RepoUrl  string
	Username string
	Password string
}

// SplitRESTCredentials removes HTTP basic-auth credentials embedded in a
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
