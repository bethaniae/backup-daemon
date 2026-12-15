package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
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
}

// Settings are app-wide options.
type Settings struct {
	ResticPath           string  `json:"ResticPath"`
	StartWithOS          bool    `json:"StartWithOs"`
	StartHidden          bool    `json:"StartHidden"`
	ActivateDucky        bool    `json:"ActivateDucky"`
	NotificationsEnabled bool    `json:"NotificationsEnabled"`
	AutoAcceptNewHosts   bool    `json:"AutoAcceptNewHosts"`
	DownloadFolder       *string `json:"DownloadFolder"`
	// RESTURL is a convenience prefix used when adding new sources.
	RESTURL      string `json:"RestURL,omitempty"`
	RestUsername string `json:"RestUsername,omitempty"`
	CACertPath   string `json:"CACertPath,omitempty"`
}

// Config is the whole config.json document.
type Config struct {
	Repositories        []Repository `json:"Repositories"`
	Jobs                []Job        `json:"Jobs"`
	Settings            Settings     `json:"Settings"`
	LastVersionCheckUTC *Timestamp   `json:"LastVersionCheckUtc"`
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
	if err := json.Unmarshal(b, &tmp); err != nil {
		return err
	}
	*j = Job(tmp)
	return nil
}

// Normalize fills gaps left by hand editing or older versions and gives
// every entity an ID.
func (c *Config) Normalize() {
	if c.Repositories == nil {
		c.Repositories = []Repository{}
	}
	if c.Jobs == nil {
		c.Jobs = []Job{}
	}
	if c.Settings.ResticPath == "" {
		c.Settings.ResticPath = "restic"
	}
	for i := range c.Repositories {
		r := &c.Repositories[i]
		if r.ID == "" {
			r.ID = NewID()
		}
		if r.Name == "" {
			r.Name = "My Source"
		}
	}
	for i := range c.Jobs {
		j := &c.Jobs[i]
		if j.ID == "" {
			j.ID = NewID()
		}
		if j.Name == "" {
			j.Name = "Daily Backup"
		}
		if j.Excludes == nil {
			j.Excludes = []string{}
		}
		if j.Tags == nil {
			j.Tags = []string{}
		}
	}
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
	return out
}
