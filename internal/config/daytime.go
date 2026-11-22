// Package config reads and writes the Backup Manager config.json, keeping
// the schema and app-data paths used by the C# application.
package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DayTime is a time of day stored as the C# TimeSpan string "08:30:00".
// It also accepts "08:30" and "8:30:00".
type DayTime struct {
	Hour   int
	Minute int
	Second int
}

// NewDayTime returns a DayTime at h:m.
func NewDayTime(h, m int) DayTime { return DayTime{Hour: h, Minute: m} }

// Duration returns the time elapsed since midnight.
func (d DayTime) Duration() time.Duration {
	return time.Duration(d.Hour)*time.Hour + time.Duration(d.Minute)*time.Minute + time.Duration(d.Second)*time.Second
}

// On returns the local time at this time of day on date y-m-d.
func (d DayTime) On(year int, month time.Month, day int, loc *time.Location) time.Time {
	return time.Date(year, month, day, d.Hour, d.Minute, d.Second, 0, loc)
}

// String returns "HH:MM".
func (d DayTime) String() string { return fmt.Sprintf("%02d:%02d", d.Hour, d.Minute) }

// StringWithSeconds returns "HH:MM:SS", the C# TimeSpan format.
func (d DayTime) StringWithSeconds() string {
	return fmt.Sprintf("%02d:%02d:%02d", d.Hour, d.Minute, d.Second)
}

// ParseDayTime accepts the formats C# and this app write.
func ParseDayTime(s string) (DayTime, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return DayTime{}, fmt.Errorf("empty time")
	}
	// A TimeSpan may carry a day part, e.g. "1.08:30:00", and may carry
	// fractional seconds, e.g. "08:30:00.5000000". Times of day do not need
	// either, but configs written by other tools may contain them.
	if i := strings.IndexByte(s, '.'); i > 0 {
		if _, err := strconv.Atoi(s[:i]); err == nil && strings.Contains(s[i+1:], ":") {
			s = s[i+1:]
		}
	}
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return DayTime{}, fmt.Errorf("invalid time %q: want HH:MM", s)
	}
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return DayTime{}, fmt.Errorf("invalid time %q: %w", s, err)
		}
		nums[i] = n
	}
	h, m := nums[0], nums[1]
	sec := 0
	if len(nums) == 3 {
		sec = nums[2]
	}
	if h < 0 || h > 23 || m < 0 || m > 59 || sec < 0 || sec > 59 {
		return DayTime{}, fmt.Errorf("invalid time %q", s)
	}
	return DayTime{Hour: h, Minute: m, Second: sec}, nil
}

// UnmarshalJSON parses a TimeSpan string.
func (d *DayTime) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == `""` {
		*d = DayTime{}
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	parsed, err := ParseDayTime(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// MarshalJSON writes the C# TimeSpan format.
func (d DayTime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + d.StringWithSeconds() + `"`), nil
}
