package pages

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

type jobEditor struct {
	ID     string
	Loaded bool

	Name     *ui.Signal[string]
	RepoID   *ui.Signal[string]
	Excludes *ui.Signal[string]
	Tags     *ui.Signal[string]
	Schedule *ui.Signal[time.Time]
	Enabled  *ui.Signal[bool]
	Status   *ui.Signal[string]
	Busy     *ui.Signal[bool]
}

func newJobEditor() jobEditor {
	return jobEditor{
		Name:     newSignal(""),
		RepoID:   newSignal(""),
		Excludes: newSignal(""),
		Tags:     newSignal(""),
		Schedule: newSignal(defaultSchedule()),
		Enabled:  newSignal(true),
		Status:   newSignal(""),
		Busy:     newSignal(false),
	}
}

// JobsPage owns the Jobs screen: the backup job list, editor and
// confirmation dialog. All fields are main-thread-only.
type JobsPage struct {
	svc *lib.Services
	pageState

	jobSel *ui.Signal[string]

	jobEditor jobEditor

	confirmJobDelete *ui.Signal[bool]
}

func NewJobsPage(svc *lib.Services) *JobsPage {
	return &JobsPage{
		svc: svc, pageState: newPageState(),
		jobSel:           newSignal(""),
		jobEditor:        newJobEditor(),
		confirmJobDelete: newSignal(false),
	}
}

func (p *JobsPage) View(cfg config.Config) {
	ensureOnMount(func() { p.Ensure(cfg) })

	ui.Watch(func() string { return p.jobSel.Get() }, func(id, prev string) {
		if id == "" || id == p.jobEditor.ID {
			return
		}
		if j := cfg.FindJob(id); j != nil {
			p.LoadJob(*j)
			p.bump()
		}
	})

	p.content(func() {
		ui.Column().Style(styles.Page).Children(func() {
			components.PageTitle("Jobs")

			ui.Row().Style(styles.Split).Children(func() {
				ui.Column().Style(styles.SidePane).Children(func() {
					if len(cfg.Jobs) == 0 {
						components.Muted("No jobs yet.")
					} else {
						ui.List(cfg.Jobs, func(j config.Job) string { return j.ID },
							func(j config.Job, row ui.ListRow) {
								ui.Row().Style(styles.Row).Children(func() {
									ui.Text(j.Name).Style(styles.RowOneLine)
								})
							}).Select(p.jobSel).RowStyle(styles.RowHover).Style(styles.Bounded)
					}
					ui.Button("New job").OnClick(p.NewJob)
				})

				ui.ScrollView().Style(styles.ScrollGrow).Children(func() {
					ui.Column().Style(styles.Stack).Children(func() {
						p.jobForm(cfg)
					})
				})
			})
		})
	})

	ui.AlertDialog(p.confirmJobDelete, "Delete this job?",
		"The schedule and run history entry for this job are removed. Snapshots stay in the repository.",
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Delete", Destructive: true, OnClick: p.DeleteJob})
}

// --- list / editor loading ----------------------------------------------

func (p *JobsPage) Ensure(cfg config.Config) {
	// Jobs may have been removed, or moved, with a source deleted on the
	// Sources page: keep the editor and the list choice together.
	if p.jobEditor.Loaded && p.jobEditor.ID != "" {
		if cfg.FindJob(p.jobEditor.ID) == nil {
			p.jobEditor = newJobEditor()
			p.jobSel.Set("")
		}
	}

	if len(cfg.Jobs) == 0 {
		p.jobSel.Set("")
		if !p.jobEditor.Loaded {
			p.jobEditor = newJobEditor()
			p.jobEditor.Loaded = true
		}
	} else if !p.jobEditor.Loaded {
		p.jobSel.Set(cfg.Jobs[0].ID)
		p.LoadJob(cfg.Jobs[0])
	} else if p.jobSel.Get() == "" && p.jobEditor.ID != "" {
		p.jobSel.Set(p.jobEditor.ID)
	}
}

func (p *JobsPage) LoadJob(j config.Job) {
	now := time.Now()
	e := &p.jobEditor
	e.ID = j.ID
	e.Name.Set(j.Name)
	e.RepoID.Set(j.RepositoryID)
	e.Excludes.Set(strings.Join(j.Excludes, "\n"))
	e.Tags.Set(strings.Join(j.Tags, ", "))
	e.Schedule.Set(time.Date(now.Year(), now.Month(), now.Day(), j.ScheduleTime.Hour, j.ScheduleTime.Minute, j.ScheduleTime.Second, 0, time.Local))
	e.Enabled.Set(j.Enabled)
	e.Status.Set("")
	e.Busy.Set(false)
	e.Loaded = true
}

func (p *JobsPage) SelectJob(j config.Job) { p.LoadJob(j) }

func (p *JobsPage) NewJob() {
	cfg := p.svc.Config()
	repoID := ""
	if len(cfg.Repositories) > 0 {
		repoID = cfg.Repositories[0].ID
	}
	p.jobSel.Set("")
	e := newJobEditor()
	e.Loaded = true
	e.Name.Set("Daily Backup")
	e.RepoID.Set(repoID)
	p.jobEditor = e
	p.bump()
}

func (p *JobsPage) SaveJob() {
	e := &p.jobEditor
	if !e.Loaded {
		return
	}
	name := strings.TrimSpace(e.Name.Get())
	if name == "" {
		e.Status.Set("Job name is required.")
		return
	}
	if e.RepoID.Get() == "" {
		e.Status.Set("Choose a source.")
		return
	}
	cfg := p.svc.Config()
	repo := cfg.FindRepository(e.RepoID.Get())
	if repo == nil || strings.TrimSpace(repo.LocalPath) == "" {
		e.Status.Set("Set the local copy folder on the source first.")
		return
	}
	id := e.ID
	if id == "" {
		id = config.NewID()
		e.ID = id
	}
	excludes := lib.ParseList(e.Excludes.Get(), "\n")
	tags := lib.ParseList(e.Tags.Get(), ",")
	schedule := config.DayTime{Hour: e.Schedule.Get().Hour(), Minute: e.Schedule.Get().Minute(), Second: e.Schedule.Get().Second()}
	enabled := e.Enabled.Get()

	err := p.svc.Store.Update(func(c *config.Config) error {
		j := c.FindJob(id)
		if j == nil {
			c.Jobs = append(c.Jobs, config.Job{ID: id})
			j = &c.Jobs[len(c.Jobs)-1]
		}
		j.Name = name
		j.RepositoryID = e.RepoID.Get()
		j.Excludes = excludes
		j.Tags = tags
		j.ScheduleTime = schedule
		j.Enabled = enabled
		return nil
	})
	if err != nil {
		e.Status.Set("Save failed: " + err.Error())
		return
	}
	e.Status.Set("Saved.")
	p.jobSel.Set(id)
	p.svc.ConfigChanged()
	p.bump()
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
		e.Status.Set("Delete failed: " + err.Error())
		return
	}
	if p.svc.Status != nil {
		p.svc.Status.RemoveJob(id)
	}
	p.jobEditor = newJobEditor()
	p.jobSel.Set("")
	p.svc.ConfigChanged()
	p.Ensure(p.svc.Config())
	p.bump()
}

func (p *JobsPage) RunJobNow() {
	e := &p.jobEditor
	if e.ID == "" {
		e.Status.Set("Save the job first.")
		return
	}
	if p.svc.Sched.RunNow(e.ID) {
		e.Busy.Set(true)
		e.Status.Set("Running…")
	} else {
		e.Status.Set("Already running, or the job no longer exists.")
	}
	p.bump()
}

// BackupStarted reflects scheduler events in the open job editor.
func (p *JobsPage) BackupStarted(job config.Job) {
	if p.jobEditor.ID != job.ID {
		return
	}
	p.jobEditor.Busy.Set(true)
	p.jobEditor.Status.Set("Running…")
	p.bump()
}

// BackupFinished clears the busy flag on the open job editor.
func (p *JobsPage) BackupFinished(entry scheduler.RunEntry) {
	if p.jobEditor.ID != entry.JobID {
		return
	}
	p.jobEditor.Busy.Set(false)
	if entry.Success {
		p.jobEditor.Status.Set("Done.")
	} else {
		p.jobEditor.Status.Set("Failed: " + entry.Detail)
	}
	p.bump()
}

// --- forms ---------------------------------------------------------------

func (p *JobsPage) jobForm(cfg config.Config) {
	e := &p.jobEditor

	ui.Column().Style(styles.StackTight).Children(func() {
		ui.Text("Backup job").Style(styles.SectionTitle)
		if !e.Loaded || (e.ID == "" && e.Name.Peek() == "") {
			components.Muted("Choose a job on the left, or create one.")
			return
		}
		ui.Form(func() {
			ui.Field("Name", func() {
				ui.TextInput(e.Name).Placeholder("Job name")
			})
			ui.Field("Source", func() {
				if len(cfg.Repositories) == 0 {
					components.Muted("Add a source first.")
				} else {
					components.RepoSelect(e.RepoID, cfg.Repositories)
				}
			})
			ui.Field("Schedule", func() {
				ui.Row().Style(styles.ControlRow).Children(func() {
					ui.TimeInput(e.Schedule).Label("Run daily at")
					ui.Checkbox(e.Enabled, "Enabled")
				})
			})
			ui.Field("Excludes", func() {
				ui.TextArea(e.Excludes).Placeholder("One path per line\n*.tmp\nnode_modules").Style(styles.ExcludesArea)
			})
			ui.Field("Tags", func() {
				ui.TextInput(e.Tags).Placeholder("tag-a, tag-b")
			})
		})

		ui.Row().Style(styles.ControlRow).Children(func() {
			ui.PrimaryButton("Save").Disabled(func() bool { return e.Busy.Get() }).OnClick(p.SaveJob)
			ui.Button("Run now").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(p.RunJobNow)
			ui.Button("Delete").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(func() {
				p.confirmJobDelete.Set(true)
			})
		})
		ui.Show(func() bool { return e.Busy.Get() }, func() {
			ui.ProgressBar(-1).Label("Running").Style(styles.ProgressMedium)
		})
		ui.Show(func() bool { return e.Status.Get() != "" }, func() {
			ui.Text(e.Status).Style(styles.Status)
		})
	})
}

func defaultSchedule() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 8, 30, 0, 0, time.Local)
}
