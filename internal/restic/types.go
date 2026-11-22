package restic

import "time"

// Repository is everything needed to reach one restic repository.
type Repository struct {
	// Location is the restic repository location, e.g. rest:https://host/repo/
	// or sftp:user@host:/srv/restic/repo.
	Location string
	// Password is the restic repository passphrase.
	Password string
	// RESTUsername and RESTPassword authenticate against rest-server.
	RESTUsername string
	RESTPassword string
	// CACertPath is an optional PEM certificate passed with --cacert.
	CACertPath string
	// LocalPath is the local folder backed up into the repository.
	LocalPath string
}

// Backend is the transport inferred from a location's prefix.
type Backend string

const (
	BackendREST   Backend = "rest"
	BackendSFTP   Backend = "sftp"
	BackendS3     Backend = "s3"
	BackendRclone Backend = "rclone"
	BackendLocal  Backend = "local"
	BackendOther  Backend = "other"
)

// BackendOf reports the transport a location uses.
func BackendOf(location string) Backend {
	switch {
	case hasPrefixFold(location, "rest:"):
		return BackendREST
	case hasPrefixFold(location, "sftp:"):
		return BackendSFTP
	case hasPrefixFold(location, "s3:"):
		return BackendS3
	case hasPrefixFold(location, "rclone:"):
		return BackendRclone
	case location == "":
		return BackendOther
	case hasPrefixFold(location, "local:"), isLocalPath(location):
		return BackendLocal
	default:
		return BackendOther
	}
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		p := prefix[i]
		if 'A' <= p && p <= 'Z' {
			p += 'a' - 'A'
		}
		if c != p {
			return false
		}
	}
	return true
}

func isLocalPath(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '/' || s[0] == '.' || s[0] == '~' {
		return true
	}
	// A Windows drive path, e.g. C:\backup or C:/backup.
	return len(s) >= 2 && s[1] == ':' &&
		(('a' <= s[0] && s[0] <= 'z') || ('A' <= s[0] && s[0] <= 'Z'))
}

// Progress is one JSON event from `restic backup --json`.
type Progress struct {
	MessageType string  `json:"message_type"`
	PercentDone float64 `json:"percent_done"`
	FilesDone   int64   `json:"files_done"`
	TotalFiles  int64   `json:"total_files"`
	BytesDone   int64   `json:"bytes_done"`
	TotalBytes  int64   `json:"total_bytes"`
	CurrentFile string  `json:"current_file"`
	DataAdded   int64   `json:"data_added"`
	FilesNew    int64   `json:"files_new"`
	Error       string  `json:"error"`
}

// BackupResult summarizes a finished backup.
type BackupResult struct {
	BytesAdded int64
	FilesNew   int64
}

// Snapshot is one entry of `restic snapshots --json`.
type Snapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Username string    `json:"username"`
	Tags     []string  `json:"tags"`
	Paths    []string  `json:"paths"`
	Tree     string    `json:"tree"`
	Summary  *Summary  `json:"summary"`
}

// Summary is the optional summary restic attaches to a snapshot.
type Summary struct {
	TotalBytesProcessed int64 `json:"total_bytes_processed"`
	TotalBytesAdded     int64 `json:"total_bytes_added"`
}

// Node is one entry of `restic ls --json`. restic emits either a node per
// line or an object holding a nodes array, depending on its version.
type Node struct {
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Nodes []Node `json:"nodes"`
}

// InitResult reports a non-destructive repository initialization.
type InitResult struct {
	Success       bool
	AlreadyExists bool
	Message       string
}
