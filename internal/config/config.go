package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/bethaniae/backup-daemon/internal/pathutil"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

// Repository is one restic repository plus the local folder backed up to it.
type Repository struct {
	ID           string  `json:"Id"`
	Name         string  `json:"Name"`
	LocalPath    string  `json:"LocalPath"`
	Location     string  `json:"Location"`
	Password     string  `json:"Password"` // keyring fallback when no credential store exists
	Notes        *string `json:"Notes"`
	RestUsername string  `json:"RestUsername,omitempty"`
	RestPassword string  `json:"RestPassword,omitempty"` // keyring fallback
	CACertPath   string  `json:"CACertPath,omitempty"`
}

// Job is one scheduled backup.
type Job struct {
	ID             string     `json:"Id"`
	Name           string     `json:"Name"`
	RepositoryID   string     `json:"RepositoryId"`
	Excludes       []string   `json:"Excludes"`
	Tags           []string   `json:"Tags"`
	Enabled        bool       `json:"Enabled"`
	ScheduleTime   DayTime    `json:"ScheduleTime"`
	LastRunUTC     *Timestamp `json:"LastRunUtc"`
	LastSuccessUTC *Timestamp `json:"LastSuccessUtc"`
	// LastScheduledDate is the local YYYY-MM-DD slot of the last successful
	// scheduled run. Manual runs do not touch it, and failed or cancelled
	// runs leave the slot open for a later tick.
	LastScheduledDate string `json:"LastScheduledDate,omitempty"`

	// parseWarning is set by UnmarshalJSON when a field was repaired instead
	// of rejecting the job; Config.UnmarshalJSON turns it into a store warning.
	parseWarning string
}

// Settings are app-wide options.
type Settings struct {
	ResticPath           string  `json:"ResticPath"`
	StartWithOS          bool    `json:"StartWithOs"`
	StartHidden          bool    `json:"StartHidden"`
	ActivateDucky        bool    `json:"ActivateDucky"`
	NotificationsEnabled bool    `json:"NotificationsEnabled"`
	AutoAcceptNewHosts   bool    `json:"AutoAcceptNewHosts"`
	StrictSFTPHostKeys   bool    `json:"StrictSftpHostKeys,omitempty"`
	SchedulePaused       bool    `json:"SchedulePaused,omitempty"`
	DownloadFolder       *string `json:"DownloadFolder"`
	// RESTURL is a convenience prefix used when adding new sources.
	RESTURL      string `json:"RestURL,omitempty"`
	RestUsername string `json:"RestUsername,omitempty"`
	CACertPath   string `json:"CACertPath,omitempty"`
}

// RunRecord is a persisted recent-activity entry shown on the dashboard.
type RunRecord struct {
	TimestampUTC   Timestamp `json:"TimestampUtc"`
	JobID          string    `json:"JobId"`
	JobName        string    `json:"JobName"`
	RepositoryName string    `json:"RepositoryName"`
	Success        bool      `json:"Success"`
	Detail         string    `json:"Detail"`
	DurationNS     int64     `json:"DurationNs"`
	BytesAdded     int64     `json:"BytesAdded"`
	Manual         bool      `json:"Manual"`
}

// Config is the whole config.json document.
type Config struct {
	Repositories        []Repository `json:"Repositories"`
	Jobs                []Job        `json:"Jobs"`
	Settings            Settings     `json:"Settings"`
	LastVersionCheckUTC *Timestamp   `json:"LastVersionCheckUtc"`
	RecentRuns          []RunRecord  `json:"RecentRuns,omitempty"`

	// loadWarnings holds non-fatal per-entity parse problems found while
	// decoding this config; Open surfaces them as store warnings.
	loadWarnings []string
}

// UnmarshalJSON decodes the document field by field so one malformed job or
// repository cannot turn the whole config into a corrupt file. Invalid jobs
// and repositories are skipped (invalid schedule times fall back to the job
// default) and recorded as warnings.
func (c *Config) UnmarshalJSON(b []byte) error {
	var raw struct {
		Repositories        json.RawMessage `json:"Repositories"`
		Jobs                json.RawMessage `json:"Jobs"`
		Settings            json.RawMessage `json:"Settings"`
		LastVersionCheckUTC json.RawMessage `json:"LastVersionCheckUtc"`
		RecentRuns          json.RawMessage `json:"RecentRuns"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := Default()
	var warnings []string
	if len(raw.Repositories) > 0 && string(raw.Repositories) != "null" {
		var items []json.RawMessage
		if err := json.Unmarshal(raw.Repositories, &items); err != nil {
			return fmt.Errorf("decode Repositories: %w", err)
		}
		repos := make([]Repository, 0, len(items))
		for i, item := range items {
			var repo Repository
			if err := json.Unmarshal(item, &repo); err != nil {
				warnings = append(warnings, fmt.Sprintf("Skipped invalid repository #%d: %v", i+1, err))
				continue
			}
			repos = append(repos, repo)
		}
		out.Repositories = repos
	}
	if len(raw.Jobs) > 0 && string(raw.Jobs) != "null" {
		var items []json.RawMessage
		if err := json.Unmarshal(raw.Jobs, &items); err != nil {
			return fmt.Errorf("decode Jobs: %w", err)
		}
		jobs := make([]Job, 0, len(items))
		for i, item := range items {
			var job Job
			if err := json.Unmarshal(item, &job); err != nil {
				warnings = append(warnings, fmt.Sprintf("Skipped invalid job #%d: %v", i+1, err))
				continue
			}
			if job.parseWarning != "" {
				name := job.Name
				if name == "" {
					name = fmt.Sprintf("#%d", i+1)
				}
				warnings = append(warnings, fmt.Sprintf("Job %q: %s; using %s", name, job.parseWarning, job.ScheduleTime))
			}
			jobs = append(jobs, job)
		}
		out.Jobs = jobs
	}
	if len(raw.Settings) > 0 && string(raw.Settings) != "null" {
		if err := json.Unmarshal(raw.Settings, &out.Settings); err != nil {
			warnings = append(warnings, fmt.Sprintf("Settings could not be read; using defaults: %v", err))
			out.Settings = Default().Settings
		}
	}
	if len(raw.LastVersionCheckUTC) > 0 && string(raw.LastVersionCheckUTC) != "null" {
		var ts Timestamp
		if err := json.Unmarshal(raw.LastVersionCheckUTC, &ts); err != nil {
			warnings = append(warnings, fmt.Sprintf("Ignored invalid LastVersionCheckUtc: %v", err))
		} else {
			out.LastVersionCheckUTC = &ts
		}
	}
	if len(raw.RecentRuns) > 0 && string(raw.RecentRuns) != "null" {
		var items []json.RawMessage
		if err := json.Unmarshal(raw.RecentRuns, &items); err != nil {
			warnings = append(warnings, fmt.Sprintf("Ignored invalid RecentRuns: %v", err))
		} else {
			for i, item := range items {
				var rec RunRecord
				if err := json.Unmarshal(item, &rec); err != nil {
					warnings = append(warnings, fmt.Sprintf("Skipped invalid recent run #%d: %v", i+1, err))
					continue
				}
				out.RecentRuns = append(out.RecentRuns, rec)
			}
		}
	}
	*c = out
	c.loadWarnings = warnings
	return nil
}

// Default returns the same defaults the C# app constructed.
func Default() Config {
	return Config{
		Repositories: []Repository{},
		Jobs:         []Job{},
		Settings: Settings{
			ResticPath:           "restic",
			NotificationsEnabled: true,
		},
	}
}

// UnmarshalJSON applies the C# app's defaults before decoding, so fields
// missing from older configs keep their default values.
func (s *Settings) UnmarshalJSON(b []byte) error {
	type alias Settings
	tmp := alias(Settings{
		ResticPath:           "restic",
		NotificationsEnabled: true,
	})
	if err := json.Unmarshal(b, &tmp); err != nil {
		return err
	}
	*s = Settings(tmp)
	return nil
}

// UnmarshalJSON applies the C# job defaults before decoding, so a job
// without a ScheduleTime keeps 08:30 while an explicit "00:00:00" (midnight)
// is preserved.
func (j *Job) UnmarshalJSON(b []byte) error {
	type alias Job
	tmp := alias(Job{
		Name:         "Daily Backup",
		Enabled:      true,
		Excludes:     []string{},
		Tags:         []string{},
		ScheduleTime: NewDayTime(8, 30),
	})
	var aux struct {
		*alias
		ScheduleTime json.RawMessage `json:"ScheduleTime"`
	}
	aux.alias = &tmp
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	parseWarning := ""
	if len(aux.ScheduleTime) > 0 && string(aux.ScheduleTime) != "null" {
		var dt DayTime
		if err := json.Unmarshal(aux.ScheduleTime, &dt); err != nil {
			parseWarning = fmt.Sprintf("invalid schedule time %s (%v)", string(aux.ScheduleTime), err)
		} else {
			tmp.ScheduleTime = dt
		}
	}
	*j = Job(tmp)
	j.parseWarning = parseWarning
	return nil
}

// Normalize fills gaps left by hand editing or older versions and gives
// every entity an ID. It reports whether anything changed so callers can
// persist generated IDs and defaults.
func (c *Config) Normalize() (changed bool) {
	if c.Repositories == nil {
		c.Repositories = []Repository{}
		changed = true
	}
	if c.Jobs == nil {
		c.Jobs = []Job{}
		changed = true
	}
	if c.Settings.ResticPath == "" {
		c.Settings.ResticPath = "restic"
		changed = true
	}
	if normalized := normalizeSettingBinary(c.Settings.ResticPath); normalized != c.Settings.ResticPath {
		c.Settings.ResticPath = normalized
		changed = true
	}
	if normalized := restic.RESTLocationFromURL(c.Settings.RESTURL); normalized != c.Settings.RESTURL {
		c.Settings.RESTURL = normalized
		changed = true
	}
	if normalized := normalizeStoredPath(c.Settings.CACertPath); normalized != c.Settings.CACertPath {
		c.Settings.CACertPath = normalized
		changed = true
	}
	if c.Settings.DownloadFolder != nil {
		if normalized := normalizeStoredPath(*c.Settings.DownloadFolder); normalized != *c.Settings.DownloadFolder {
			*c.Settings.DownloadFolder = normalized
			changed = true
		}
	}
	for i := range c.Repositories {
		r := &c.Repositories[i]
		if r.ID == "" {
			r.ID = NewID()
			changed = true
		}
		if r.Name == "" {
			r.Name = "My Source"
			changed = true
		}
		if normalized := restic.NormalizeLocation(r.Location); normalized != r.Location {
			r.Location = normalized
			changed = true
		}
		if normalized := normalizeStoredPath(r.LocalPath); normalized != r.LocalPath {
			r.LocalPath = normalized
			changed = true
		}
		if normalized := normalizeStoredPath(r.CACertPath); normalized != r.CACertPath {
			r.CACertPath = normalized
			changed = true
		}
	}
	for i := range c.Jobs {
		j := &c.Jobs[i]
		if j.ID == "" {
			j.ID = NewID()
			changed = true
		}
		if j.Name == "" {
			j.Name = "Daily Backup"
			changed = true
		}
		if j.Excludes == nil {
			j.Excludes = []string{}
			changed = true
		}
		if j.Tags == nil {
			j.Tags = []string{}
			changed = true
		}
	}
	return changed
}

// normalizeStoredPath trims a configured path and expands ~ without requiring
// it to exist or forcing a relative path against whatever working directory
// this launch happens to have. Runtime code resolves it to an absolute path
// before running restic.
func normalizeStoredPath(p string) string {
	normalized, err := pathutil.ExpandHome(p)
	if err != nil {
		return strings.TrimSpace(p)
	}
	return normalized
}

func normalizeSettingBinary(p string) string {
	normalized, err := pathutil.Binary(p)
	if err != nil {
		return strings.TrimSpace(p)
	}
	return normalized
}

// NewID returns a 32-character hex ID, like Guid.NewGuid().ToString("N").
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand should never fail; fall back to a timestamp so the app
		// still has a stable identity for this run.
		return hex.EncodeToString([]byte(time.Now().UTC().Format("20060102150405.000000000")))
	}
	return hex.EncodeToString(b[:])
}

// FindRepository returns the repository with id.
func (c *Config) FindRepository(id string) *Repository {
	for i := range c.Repositories {
		if c.Repositories[i].ID == id {
			return &c.Repositories[i]
		}
	}
	return nil
}

// FindJob returns the job with id.
func (c *Config) FindJob(id string) *Job {
	for i := range c.Jobs {
		if c.Jobs[i].ID == id {
			return &c.Jobs[i]
		}
	}
	return nil
}

// Clone deep-copies a config, so callers can read a stable snapshot.
func (c Config) Clone() Config {
	out := c
	out.Repositories = make([]Repository, len(c.Repositories))
	copy(out.Repositories, c.Repositories)
	for i := range out.Repositories {
		if c.Repositories[i].Notes != nil {
			n := *c.Repositories[i].Notes
			out.Repositories[i].Notes = &n
		}
	}
	out.Jobs = make([]Job, len(c.Jobs))
	copy(out.Jobs, c.Jobs)
	for i := range out.Jobs {
		out.Jobs[i].Excludes = append([]string(nil), c.Jobs[i].Excludes...)
		out.Jobs[i].Tags = append([]string(nil), c.Jobs[i].Tags...)
		if c.Jobs[i].LastRunUTC != nil {
			t := *c.Jobs[i].LastRunUTC
			out.Jobs[i].LastRunUTC = &t
		}
		if c.Jobs[i].LastSuccessUTC != nil {
			t := *c.Jobs[i].LastSuccessUTC
			out.Jobs[i].LastSuccessUTC = &t
		}
	}
	if c.Settings.DownloadFolder != nil {
		d := *c.Settings.DownloadFolder
		out.Settings.DownloadFolder = &d
	}
	if c.LastVersionCheckUTC != nil {
		t := *c.LastVersionCheckUTC
		out.LastVersionCheckUTC = &t
	}
	out.RecentRuns = append([]RunRecord(nil), c.RecentRuns...)
	return out
}
