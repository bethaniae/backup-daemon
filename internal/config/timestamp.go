package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Timestamp is a JSON date-time. It accepts the RFC 3339 forms the C# app
// writes and also the zone-less ISO 8601 forms a hand-edited file may use
// (interpreted as UTC). Being lenient here matters: a single unparseable
// date must not turn the whole config into a "corrupt" file.
type Timestamp struct {
	time.Time
}

var timestampLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05.9999999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

// UnmarshalJSON parses a date-time.
func (t *Timestamp) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == `""` {
		t.Time = time.Time{}
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	for _, layout := range timestampLayouts {
		if v, err := time.Parse(layout, s); err == nil {
			t.Time = v
			return nil
		}
	}
	return fmt.Errorf("invalid timestamp %q", s)
}

// MarshalJSON writes RFC 3339 with a UTC zone.
func (t Timestamp) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.UTC().Format(time.RFC3339Nano))
}

// NewTimestamp returns a Timestamp for t.
func NewTimestamp(t time.Time) Timestamp { return Timestamp{Time: t} }
