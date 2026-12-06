package lib

import "github.com/bethaniae/backup-daemon/internal/config"

func NotesValue(r config.Repository) string {
	if r.Notes == nil {
		return ""
	}
	return *r.Notes
}

