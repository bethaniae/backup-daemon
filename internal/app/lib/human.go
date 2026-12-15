package lib

import (
	"fmt"
	"time"
)

// HumanCount formats a count with decimal SI units (k, M, G, ...), matching
// HumanBytes' decimal base so the UI never mixes 1000 and 1024 scales.
func HumanCount(n int64) string {
	if n < 0 {
		return fmt.Sprintf("%d", n)
	}
	units := []string{"", "k", "M", "G", "T", "P", "E"}
	value := float64(n)
	exp := 0
	for value >= 1000 && exp < len(units)-1 {
		value /= 1000
		exp++
	}
	if exp == 0 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.1f%s", value, units[exp])
}

// HumanBytes formats a byte count with decimal SI units (KB, MB, GB, ...).
func HumanBytes(n int64) string {
	if n < 0 {
		return fmt.Sprintf("%d B", n)
	}
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	value := float64(n)
	exp := 0
	for value >= unit && exp < len(units)-1 {
		value /= unit
		exp++
	}
	return fmt.Sprintf("%.1f %s", value, units[exp-1])
}

// HumanDuration formats a duration as seconds, minutes/seconds, or
// hours/minutes/seconds instead of an ever-growing minute count.
func HumanDuration(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d < time.Minute {
		return fmt.Sprintf("%.0fs", d.Seconds())
	}
	if d >= time.Hour {
		hours := int(d / time.Hour)
		minutes := int((d % time.Hour) / time.Minute)
		seconds := int((d % time.Minute) / time.Second)
		if seconds == 0 {
			return fmt.Sprintf("%dh %02dm", hours, minutes)
		}
		return fmt.Sprintf("%dh %02dm %02ds", hours, minutes, seconds)
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}
