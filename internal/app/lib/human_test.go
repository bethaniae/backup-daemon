package lib

import (
	"testing"
	"time"
)

func TestHumanCountAndBytesUseDecimalUnits(t *testing.T) {
	counts := map[int64]string{
		0:       "0",
		999:     "999",
		1000:    "1.0k",
		1500:    "1.5k",
		1234:    "1.2k",
		2000000: "2.0M",
	}
	for n, want := range counts {
		if got := HumanCount(n); got != want {
			t.Errorf("HumanCount(%d) = %q, want %q", n, got, want)
		}
	}
	bytes := map[int64]string{
		0:         "0 B",
		999:       "999 B",
		1000:      "1.0 KB",
		1536:      "1.5 KB",
		2_500_000: "2.5 MB",
	}
	for n, want := range bytes {
		if got := HumanBytes(n); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestHumanDurationHours(t *testing.T) {
	tests := map[time.Duration]string{
		0:                             "—",
		45 * time.Second:              "45s",
		2*time.Minute + 3*time.Second: "2m 03s",
		2*time.Hour + 5*time.Minute + 3*time.Second: "2h 05m 03s",
		2 * time.Hour: "2h 00m",
	}
	for d, want := range tests {
		if got := HumanDuration(d); got != want {
			t.Errorf("HumanDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
