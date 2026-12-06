package lib

import "time"

func LocalTime(t time.Time) string {
	return t.In(time.Local).Format("Jan 2, 15:04")
}
