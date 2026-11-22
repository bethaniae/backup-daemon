package config

import (
	"testing"
	"time"
)

func TestParseDayTime(t *testing.T) {
	tests := []struct {
		in   string
		h, m int
	}{{"08:30:00", 8, 30}, {"08:30", 8, 30}, {"8:05:09", 8, 5}, {"1.09:15:00", 9, 15}, {"08:30:00.5000000", 8, 30}}
	for _, tt := range tests {
		got, err := ParseDayTime(tt.in)
		if err != nil {
			t.Fatalf("ParseDayTime(%q): %v", tt.in, err)
		}
		if got.Hour != tt.h || got.Minute != tt.m {
			t.Errorf("ParseDayTime(%q) = %02d:%02d, want %02d:%02d", tt.in, got.Hour, got.Minute, tt.h, tt.m)
		}
	}
	for _, bad := range []string{"", "24:00", "08:60", "noon", "08"} {
		if _, err := ParseDayTime(bad); err == nil {
			t.Errorf("ParseDayTime(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestDayTimeJSON(t *testing.T) {
	var d DayTime
	if err := d.UnmarshalJSON([]byte(`"08:30"`)); err != nil {
		t.Fatal(err)
	}
	b, err := d.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `"08:30:00"` {
		t.Fatalf("MarshalJSON = %s, want \"08:30:00\"", b)
	}
	on := d.On(2025, time.March, 4, time.Local)
	if on.Hour() != 8 || on.Minute() != 30 {
		t.Fatalf("On = %v", on)
	}
}

func TestTimestampIsLenient(t *testing.T) {
	values := []string{
		`"2025-01-02T03:04:05Z"`,
		`"2025-01-02T03:04:05.1234567Z"`,
		`"2025-01-02T03:04:05"`,
		`"2025-01-02 03:04:05"`,
		`"2025-01-02"`,
	}
	for _, raw := range values {
		var ts Timestamp
		if err := ts.UnmarshalJSON([]byte(raw)); err != nil {
			t.Errorf("UnmarshalJSON(%s): %v", raw, err)
			continue
		}
		if ts.IsZero() {
			t.Errorf("UnmarshalJSON(%s) returned a zero time", raw)
		}
	}
	var ts Timestamp
	if err := ts.UnmarshalJSON([]byte(`"not a date"`)); err == nil {
		t.Error("expected an error for invalid input")
	}
}
