package pages

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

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

// JobsPage owns the Jobs screen: the backup job list, editor and
// confirmation dialog. All fields are main-thread-only.
type JobsPage struct {
	svc *lib.Services

	jobList ui.ListState
	jobSel  int

	jobEditor jobEditor

	confirmJobDelete bool
}

func NewJobsPage(svc *lib.Services) *JobsPage {
	return &JobsPage{svc: svc, jobSel: -1}
}

func (p *JobsPage) View(c *ui.Context, cfg config.Config) {
	p.Ensure(cfg)
	jobs := cfg.Jobs

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		components.PageTitle(c, "Jobs")

		ui.Row(c).Grow(1).Gap(16).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(300).Gap(16).Children(func() {
				// Rows take the height a List estimates before it has
				// measured them, so the auto-sized scroll area keeps its
				// height from the first frame and the button below it
				// does not move once the rows are measured.
				rowHeight := c.Theme().Space(8)
				ui.Scroll(c).Children(func() {
					if len(jobs) == 0 {
						components.Muted(c, "No jobs yet.")
					} else {
						p.jobList.Selected = &p.jobSel
						p.jobList.Key = func(i int) any { return jobs[i].ID }
						p.jobList.Label = func(i int) string { return jobs[i].Name }
						if ui.List(c, &p.jobList, len(jobs), func(i int) {
							ui.Row(c).Height(rowHeight).Padding(0, 8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, jobs[i].Name).SingleLine()
							})
						}).Changed() {
							p.SelectJob(jobs[clampIndex(p.jobSel, len(jobs))])
						}
					}
				})
				ui.Button(c, "New job").OnClick(p.NewJob)
			})

			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(14).Children(func() {
					p.jobForm(c, cfg)
				})
			})
		})
	})

	if p.confirmJobDelete {
		switch ui.AlertDialog(c, &p.confirmJobDelete, "Delete this job?",
			"The schedule and run history entry for this job are removed. Snapshots stay in the repository.",
			"Cancel", "Delete") {
		case 1:
			p.DeleteJob()
		}
	}
}

// --- list / editor loading ----------------------------------------------

func (p *JobsPage) Ensure(cfg config.Config) {
	// Jobs may have been removed, or moved, with a source deleted on the
	// Sources page: keep the editor and the list choice together.
	if p.jobEditor.Loaded && p.jobEditor.ID != "" {
		found := -1
		for i := range cfg.Jobs {
			if cfg.Jobs[i].ID == p.jobEditor.ID {
				found = i
				break
			}
		}
		if found < 0 {
			p.jobEditor = jobEditor{}
			p.jobSel = -1
		} else {
			p.jobSel = found
		}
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

func (p *JobsPage) loadJob(j config.Job) {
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

func (p *JobsPage) SelectJob(j config.Job) { p.loadJob(j) }

func (p *JobsPage) NewJob() {
	cfg := p.svc.Config()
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

func (p *JobsPage) SaveJob() {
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
	cfg := p.svc.Config()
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
	excludes := lib.ParseList(e.Excludes, "\n")
	tags := lib.ParseList(e.Tags, ",")
	schedule := config.DayTime{Hour: e.Schedule.Hour(), Minute: e.Schedule.Minute(), Second: e.Schedule.Second()}
	enabled := e.Enabled

	err := p.svc.Store.Update(func(c *config.Config) error {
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
	cfg = p.svc.Config()
	for i := range cfg.Jobs {
		if cfg.Jobs[i].ID == id {
			p.jobSel = i
			break
		}
	}
	p.svc.Host.Redraw()
}

func (p *JobsPage) DeleteJob() {
	e := &p.jobEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	err := p.svc.Store.Update(func(c *config.Config) error {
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
	p.Ensure(p.svc.Config())
	p.svc.Host.Redraw()
}

func (p *JobsPage) RunJobNow() {
	e := &p.jobEditor
	if e.ID == "" {
		e.Status = "Save the job first."
		return
	}
	if p.svc.Sched.RunNow(e.ID) {
		e.Busy = true
		e.Status = "Running…"
	} else {
		e.Status = "Already running, or the job no longer exists."
	}
}

// BackupStarted reflects scheduler events in the open job editor.
func (p *JobsPage) BackupStarted(job config.Job) {
	if p.jobEditor.ID != job.ID {
		return
	}
	p.jobEditor.Busy = true
	p.jobEditor.Status = "Running…"
}

// BackupFinished clears the busy flag on the open job editor.
func (p *JobsPage) BackupFinished(entry scheduler.RunEntry) {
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

func (p *JobsPage) jobForm(c *ui.Context, cfg config.Config) {
	e := &p.jobEditor
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Backup job").FontSize(16).Bold()
		if !e.Loaded || (e.ID == "" && e.Name == "") {
			components.Muted(c, "Choose a job on the left, or create one.")
			return
		}
		ui.Form(c, func() {
			ui.Field(c, "Name", func() { ui.TextInput(c, &e.Name).Placeholder("Job name") })
			ui.Field(c, "Source", func() {
				if len(cfg.Repositories) == 0 {
					components.Muted(c, "Add a source first.")
				} else {
					components.RepoSelect(c, &e.RepoID, cfg.Repositories)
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
			ui.PrimaryButton(c, "Save").Disabled(e.Busy).OnClick(p.SaveJob)
			ui.Button(c, "Run now").Disabled(e.Busy || e.ID == "").OnClick(p.RunJobNow)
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

func defaultSchedule() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 8, 30, 0, 0, time.Local)
}
