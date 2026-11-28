package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

type repoEditor struct {
	ID           string
	Name         string
	LocalPath    string
	Location     string
	Password     string
	RestUsername string
	RestPassword string
	CACertPath   string
	Notes        string
	Status       string
	Busy         bool
	Loaded       bool
}

type jobEditor struct {
	ID       string
	Name     string
	RepoID   string
	Excludes string
	Tags     string
	Schedule time.Time
	Enabled  bool
	Status   string
	Busy     bool
	Loaded   bool
}

// sourcesPage owns the Sources screen: repository and job editors, list
// selection and confirmation dialogs. All fields are main-thread-only.
type sourcesPage struct {
	svc *services

	repoList, jobList ui.ListState
	repoSel, jobSel   int

	repoEditor repoEditor
	jobEditor  jobEditor

	confirmRepoDelete bool
	confirmJobDelete  bool
}

func newSourcesPage(svc *services) *sourcesPage {
	return &sourcesPage{svc: svc, repoSel: -1, jobSel: -1}
}

func (p *sourcesPage) view(c *ui.Context, cfg config.Config) {
	p.ensure(cfg)
	repos := cfg.Repositories
	jobs := cfg.Jobs

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		pageTitle(c, "Sources")

		ui.Row(c).Grow(1).Gap(16).AlignItems(ui.Stretch).Children(func() {
			// Left: lists of repositories and jobs.
			ui.Column(c).Width(300).Gap(8).Children(func() {
				ui.Button(c, "New source").OnClick(p.newRepo)
				if len(repos) == 0 {
					muted(c, "No sources yet.")
				} else {
					p.repoList.Selected = &p.repoSel
					p.repoList.Key = func(i int) any { return repos[i].ID }
					p.repoList.Label = func(i int) string { return repos[i].Name }
					if ui.List(c, &p.repoList, len(repos), func(i int) {
						ui.Text(c, repos[i].Name).Padding(4, 8).SingleLine()
					}).Grow(1).Changed() {
						p.selectRepo(repos[clampIndex(p.repoSel, len(repos))])
					}
				}

				ui.Divider(c)
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, "Jobs").Bold().Grow(1)
					ui.Button(c, "New job").OnClick(p.newJob)
				})
				if len(jobs) == 0 {
					muted(c, "No jobs yet.")
				} else {
					p.jobList.Selected = &p.jobSel
					p.jobList.Key = func(i int) any { return jobs[i].ID }
					p.jobList.Label = func(i int) string { return jobs[i].Name }
					if ui.List(c, &p.jobList, len(jobs), func(i int) {
						ui.Text(c, jobs[i].Name).Padding(4, 8).SingleLine()
					}).Grow(1).Changed() {
						p.selectJob(jobs[clampIndex(p.jobSel, len(jobs))])
					}
				}
			})

			// Right: editors.
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(14).Children(func() {
					p.repoForm(c, cfg)
					ui.Divider(c)
					p.jobForm(c, cfg)
				})
			})
		})
	})

	if p.confirmRepoDelete {
		switch ui.AlertDialog(c, &p.confirmRepoDelete, "Delete this source?",
			"Its jobs will be deleted too. Backup data in the restic repository is not touched.",
			"Cancel", "Delete") {
		case 1:
			p.deleteRepo()
		}
	}
	if p.confirmJobDelete {
		switch ui.AlertDialog(c, &p.confirmJobDelete, "Delete this job?",
			"The schedule and run history entry for this job are removed. Snapshots stay in the repository.",
			"Cancel", "Delete") {
		case 1:
			p.deleteJob()
		}
	}
}

// --- list / editor loading ----------------------------------------------

func (p *sourcesPage) ensure(cfg config.Config) {
	if len(cfg.Repositories) == 0 {
		p.repoSel = -1
		if !p.repoEditor.Loaded {
			p.repoEditor = repoEditor{Loaded: true}
		}
	} else if !p.repoEditor.Loaded {
		p.repoSel = clampIndex(p.repoSel, len(cfg.Repositories))
		p.loadRepo(cfg.Repositories[p.repoSel])
	}

	if len(cfg.Jobs) == 0 {
		p.jobSel = -1
		if !p.jobEditor.Loaded {
			p.jobEditor = jobEditor{Loaded: true, Schedule: defaultSchedule(), Enabled: true}
		}
	} else if !p.jobEditor.Loaded {
		p.jobSel = clampIndex(p.jobSel, len(cfg.Jobs))
		p.loadJob(cfg.Jobs[p.jobSel])
	}
}

func (p *sourcesPage) loadRepo(r config.Repository) {
	p.repoEditor = repoEditor{
		ID:           r.ID,
		Name:         r.Name,
		LocalPath:    r.LocalPath,
		Location:     r.Location,
		Password:     r.Password,
		RestUsername: r.RestUsername,
		RestPassword: r.RestPassword,
		CACertPath:   r.CACertPath,
		Notes:        notesValue(r),
		Loaded:       true,
	}
}

func (p *sourcesPage) selectRepo(r config.Repository) {
	p.loadRepo(r)
}

func (p *sourcesPage) newRepo() {
	p.repoSel = -1
	loc := ""
	if cfg := p.svc.config(); cfg.Settings.RESTURL != "" {
		loc = "rest:" + strings.TrimRight(cfg.Settings.RESTURL, "/") + "/"
	}
	p.repoEditor = repoEditor{Loaded: true, Name: "New Source", Location: loc}
}

func (p *sourcesPage) saveRepo() {
	e := &p.repoEditor
	if !e.Loaded {
		return
	}
	if strings.TrimSpace(e.Name) == "" || strings.TrimSpace(e.Location) == "" {
		e.Status = "Name and source location are required."
		return
	}
	if strings.TrimSpace(e.LocalPath) == "" {
		e.Status = "Set the local copy folder (the folder to keep synced)."
		return
	}
	loc := normalizeLocation(e.Location)
	if !isValidRepositoryLocation(loc) {
		e.Status = "Source location is not a valid restic location."
		return
	}

	id := e.ID
	if id == "" {
		id = config.NewID()
		e.ID = id
	}

	// Write secrets first: if the credential store is unavailable, keep the
	// plaintext in config.json rather than losing the password.
	typedPassword := e.Password
	if typedPassword != "" {
		if err := p.svc.secrets.Set(config.RepoPasswordKey(id), typedPassword); err == nil {
			typedPassword = ""
		} else {
			p.svc.status.SetKeyringWarning("No OS credential store: repository passwords stay in config.json. Protect that file.")
			e.Status = "Saved without the OS credential store; the password is in config.json."
		}
	}
	typedREST := e.RestPassword
	restStored := false
	if typedREST != "" {
		if err := p.svc.secrets.Set(config.RepoRESTPasswordKey(id), typedREST); err == nil {
			typedREST = ""
			restStored = true
		} else {
			p.svc.status.SetKeyringWarning("No OS credential store: REST passwords stay in config.json. Protect that file.")
		}
	}

	name := strings.TrimSpace(e.Name)
	local := strings.TrimSpace(e.LocalPath)
	restUser := strings.TrimSpace(e.RestUsername)
	ca := strings.TrimSpace(e.CACertPath)
	notes := e.Notes

	err := p.svc.store.Update(func(c *config.Config) error {
		repo := c.FindRepository(id)
		if repo == nil {
			c.Repositories = append(c.Repositories, config.Repository{ID: id})
			repo = &c.Repositories[len(c.Repositories)-1]
		}
		repo.Name = name
		repo.LocalPath = local
		repo.Location = loc
		repo.Notes = &notes
		repo.RestUsername = restUser
		repo.CACertPath = ca
		if e.Password != "" {
			// Empty means the password moved to the credential store.
			repo.Password = typedPassword
		}
		if e.RestPassword != "" {
			repo.RestPassword = typedREST
			if restStored {
				repo.RestPassword = ""
			}
		}
		return nil
	})
	if err != nil {
		e.Status = "Save failed: " + err.Error()
		return
	}
	e.Password = ""
	e.RestPassword = ""
	e.Loaded = true
	if e.Status == "" {
		e.Status = "Saved."
	} else {
		e.Status += " Saved."
	}

	// Keep the list selection on the saved source.
	cfg := p.svc.config()
	for i := range cfg.Repositories {
		if cfg.Repositories[i].ID == id {
			p.repoSel = i
			break
		}
	}
	p.svc.host.Redraw()
}

func (p *sourcesPage) deleteRepo() {
	e := &p.repoEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	err := p.svc.store.Update(func(c *config.Config) error {
		kept := c.Repositories[:0]
		for _, r := range c.Repositories {
			if r.ID != id {
				kept = append(kept, r)
			}
		}
		c.Repositories = kept
		jobs := c.Jobs[:0]
		for _, j := range c.Jobs {
			if j.RepositoryID != id {
				jobs = append(jobs, j)
			}
		}
		c.Jobs = jobs
		return nil
	})
	if err != nil {
		e.Status = "Delete failed: " + err.Error()
		return
	}
	_ = p.svc.secrets.Delete(config.RepoPasswordKey(id))
	_ = p.svc.secrets.Delete(config.RepoRESTPasswordKey(id))

	p.repoEditor = repoEditor{}
	p.jobEditor = jobEditor{}
	p.repoSel = -1
	p.jobSel = -1
	p.ensure(p.svc.config())
	p.svc.host.Redraw()
}

func (p *sourcesPage) editorRepository() config.Repository {
	e := &p.repoEditor
	return config.Repository{
		ID:           e.ID,
		Name:         e.Name,
		LocalPath:    e.LocalPath,
		Location:     normalizeLocation(e.Location),
		Password:     e.Password,
		RestUsername: e.RestUsername,
		RestPassword: e.RestPassword,
		CACertPath:   e.CACertPath,
	}
}

func (p *sourcesPage) testRepo() {
	e := &p.repoEditor
	repo := p.editorRepository()
	e.Busy = true
	e.Status = "Testing connection…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ok := false
		var err error
		resolved, rerr := p.svc.resolver.ResolveDraft(repo)
		if rerr != nil {
			err = rerr
		} else {
			ok = p.svc.restic.IsInitialized(ctx, resolved)
		}
		p.svc.host.Update(func() {
			e.Busy = false
			switch {
			case err != nil:
				e.Status = "Error: " + err.Error()
			case ok:
				e.Status = "Connection OK (source exists)."
			default:
				e.Status = "Source not found. Use Initialize source to create it."
			}
		})
	}()
}

func (p *sourcesPage) initRepo() {
	e := &p.repoEditor
	repo := p.editorRepository()
	e.Busy = true
	e.Status = "Initializing remote source… (your local copy is not touched)"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var result restic.InitResult
		var err error
		resolved, rerr := p.svc.resolver.ResolveDraft(repo)
		if rerr != nil {
			err = rerr
		} else {
			result, err = p.svc.restic.Init(ctx, resolved)
		}
		p.svc.host.Update(func() {
			e.Busy = false
			if err != nil {
				e.Status = "Init failed: " + err.Error()
				return
			}
			e.Status = result.Message
		})
		if err == nil && result.Success {
			p.svc.notifier.Show("Source", fmt.Sprintf("%s: %s", repo.Name, result.Message), false)
		}
	}()
}

// --- jobs ----------------------------------------------------------------

func (p *sourcesPage) loadJob(j config.Job) {
	now := time.Now()
	p.jobEditor = jobEditor{
		ID:       j.ID,
		Name:     j.Name,
		RepoID:   j.RepositoryID,
		Excludes: strings.Join(j.Excludes, "\n"),
		Tags:     strings.Join(j.Tags, ", "),
		Schedule: time.Date(now.Year(), now.Month(), now.Day(), j.ScheduleTime.Hour, j.ScheduleTime.Minute, j.ScheduleTime.Second, 0, time.Local),
		Enabled:  j.Enabled,
		Loaded:   true,
	}
}

func (p *sourcesPage) selectJob(j config.Job) { p.loadJob(j) }

func (p *sourcesPage) newJob() {
	cfg := p.svc.config()
	repoID := ""
	if len(cfg.Repositories) > 0 {
		repoID = cfg.Repositories[0].ID
	}
	p.jobSel = -1
	p.jobEditor = jobEditor{
		Loaded: true, Name: "Daily Backup", RepoID: repoID,
		Schedule: defaultSchedule(), Enabled: true,
	}
}

func (p *sourcesPage) saveJob() {
	e := &p.jobEditor
	if !e.Loaded {
		return
	}
	name := strings.TrimSpace(e.Name)
	if name == "" {
		e.Status = "Job name is required."
		return
	}
	if e.RepoID == "" {
		e.Status = "Choose a source."
		return
	}
	cfg := p.svc.config()
	repo := cfg.FindRepository(e.RepoID)
	if repo == nil || strings.TrimSpace(repo.LocalPath) == "" {
		e.Status = "Set the local copy folder on the source first."
		return
	}
	id := e.ID
	if id == "" {
		id = config.NewID()
		e.ID = id
	}
	excludes := parseList(e.Excludes, "\n")
	tags := parseList(e.Tags, ",")
	schedule := config.DayTime{Hour: e.Schedule.Hour(), Minute: e.Schedule.Minute(), Second: e.Schedule.Second()}
	enabled := e.Enabled

	err := p.svc.store.Update(func(c *config.Config) error {
		j := c.FindJob(id)
		if j == nil {
			c.Jobs = append(c.Jobs, config.Job{ID: id})
			j = &c.Jobs[len(c.Jobs)-1]
		}
		j.Name = name
		j.RepositoryID = e.RepoID
		j.Excludes = excludes
		j.Tags = tags
		j.ScheduleTime = schedule
		j.Enabled = enabled
		return nil
	})
	if err != nil {
		e.Status = "Save failed: " + err.Error()
		return
	}
	e.Status = "Saved."
	cfg = p.svc.config()
	for i := range cfg.Jobs {
		if cfg.Jobs[i].ID == id {
			p.jobSel = i
			break
		}
	}
	p.svc.host.Redraw()
}

func (p *sourcesPage) deleteJob() {
	e := &p.jobEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	err := p.svc.store.Update(func(c *config.Config) error {
		jobs := c.Jobs[:0]
		for _, j := range c.Jobs {
			if j.ID != id {
				jobs = append(jobs, j)
			}
		}
		c.Jobs = jobs
		return nil
	})
	if err != nil {
		e.Status = "Delete failed: " + err.Error()
		return
	}
	p.jobEditor = jobEditor{}
	p.jobSel = -1
	p.ensure(p.svc.config())
	p.svc.host.Redraw()
}

func (p *sourcesPage) runJobNow() {
	e := &p.jobEditor
	if e.ID == "" {
		e.Status = "Save the job first."
		return
	}
	if p.svc.sched.RunNow(e.ID) {
		e.Busy = true
		e.Status = "Running…"
	} else {
		e.Status = "Already running, or the job no longer exists."
	}
}

// backupStarted reflects scheduler events in the open job editor.
func (p *sourcesPage) backupStarted(job config.Job) {
	if p.jobEditor.ID != job.ID {
		return
	}
	p.jobEditor.Busy = true
	p.jobEditor.Status = "Running…"
}

// backupFinished clears the busy flag on the open job editor.
func (p *sourcesPage) backupFinished(entry scheduler.RunEntry) {
	if p.jobEditor.ID != entry.JobID {
		return
	}
	p.jobEditor.Busy = false
	if entry.Success {
		p.jobEditor.Status = "Done."
	} else {
		p.jobEditor.Status = "Failed: " + entry.Detail
	}
}

// --- forms ---------------------------------------------------------------

func (p *sourcesPage) repoForm(c *ui.Context, cfg config.Config) {
	e := &p.repoEditor
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Source details").FontSize(16).Bold()
		if !e.Loaded || (e.ID == "" && e.Name == "") {
			muted(c, "Choose a source on the left, or create one.")
			return
		}
		ui.Form(c, func() {
			ui.Field(c, "Name", func() { ui.TextInput(c, &e.Name).Placeholder("Friendly name") })
			ui.Field(c, "Local folder", func() {
				ui.Row(c).Gap(6).Children(func() {
					ui.TextInput(c, &e.LocalPath).Grow(1).Placeholder("Folder to keep backed up")
					ui.Button(c, "Browse…").OnClick(func() {
						p.svc.host.PickFolder("Choose the local copy folder to sync", e.LocalPath, func(path string) { e.LocalPath = path })
					})
				})
			}).Description("The folder restic reads. It is never modified.")
			ui.Field(c, "Location", func() {
				ui.TextInput(c, &e.Location).Placeholder("rest:https://restic.example.com/myrepo/")
			}).Description("Use rest: for rest-server. sftp:, s3: and rclone: pass through to restic.")
			ui.Field(c, "Password", func() {
				ui.TextInput(c, &e.Password).Password().Placeholder("Leave blank to keep the stored password")
			}).Description("Stored in the OS credential store when available.")
			ui.Field(c, "REST username", func() {
				ui.TextInput(c, &e.RestUsername).Placeholder("rest-server user (optional)")
			})
			ui.Field(c, "REST password", func() {
				ui.TextInput(c, &e.RestPassword).Password().Placeholder("Leave blank to keep the stored password")
			})
			ui.Field(c, "CA certificate", func() {
				ui.Row(c).Gap(6).Children(func() {
					ui.TextInput(c, &e.CACertPath).Grow(1).Placeholder("PEM file (optional)")
					ui.Button(c, "Browse…").OnClick(func() {
						p.svc.host.PickFile("Choose a CA certificate", e.CACertPath, func(path string) { e.CACertPath = path })
					})
				})
			})
			ui.Field(c, "Notes", func() {
				ui.TextArea(c, &e.Notes).Height(60).Placeholder("Optional")
			})
		})

		ui.Row(c).Gap(8).Children(func() {
			ui.PrimaryButton(c, "Save").Disabled(e.Busy).OnClick(p.saveRepo)
			ui.Button(c, "Test connection").Disabled(e.Busy || e.ID == "").OnClick(p.testRepo)
			ui.Button(c, "Initialize source").Disabled(e.Busy || e.ID == "").OnClick(p.initRepo)
			ui.Button(c, "Delete").Disabled(e.Busy || e.ID == "").OnClick(func() { p.confirmRepoDelete = true })
		})
		if e.Busy {
			ui.Progress(c, -1).Label("Working")
		}
		if e.Status != "" {
			ui.Text(c, e.Status).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

func (p *sourcesPage) jobForm(c *ui.Context, cfg config.Config) {
	e := &p.jobEditor
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Backup job").FontSize(16).Bold()
		if !e.Loaded {
			muted(c, "Choose a job on the left, or create one.")
			return
		}
		ui.Form(c, func() {
			ui.Field(c, "Name", func() { ui.TextInput(c, &e.Name).Placeholder("Job name") })
			ui.Field(c, "Source", func() {
				if len(cfg.Repositories) == 0 {
					muted(c, "Add a source first.")
				} else {
					repoSelect(c, &e.RepoID, cfg.Repositories)
				}
			})
			ui.Field(c, "Schedule", func() {
				ui.Row(c).Gap(8).Children(func() {
					ui.TimeInput(c, &e.Schedule).Label("Run daily at")
					ui.Checkbox(c, &e.Enabled, "Enabled")
				})
			})
			ui.Field(c, "Excludes", func() {
				ui.TextArea(c, &e.Excludes).Height(76).Placeholder("One path per line\n*.tmp\nnode_modules")
			})
			ui.Field(c, "Tags", func() {
				ui.TextInput(c, &e.Tags).Placeholder("tag-a, tag-b")
			})
		})

		ui.Row(c).Gap(8).Children(func() {
			ui.PrimaryButton(c, "Save").Disabled(e.Busy).OnClick(p.saveJob)
			ui.Button(c, "Run now").Disabled(e.Busy || e.ID == "").OnClick(p.runJobNow)
			ui.Button(c, "Delete").Disabled(e.Busy || e.ID == "").OnClick(func() { p.confirmJobDelete = true })
		})
		if e.Busy {
			ui.Progress(c, -1).Label("Running")
		}
		if e.Status != "" {
			ui.Text(c, e.Status).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

func clampIndex(i, n int) int {
	if n == 0 {
		return 0
	}
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func defaultSchedule() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 8, 30, 0, 0, time.Local)
}
