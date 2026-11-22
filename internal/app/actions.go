package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

// --- dialogs -------------------------------------------------------------

func (a *App) pickFolder(title, initial string, apply func(string)) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.win,
			Title:             title,
			DefaultPath:       initial,
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.uiUpdate(func() { apply(paths[0]) })
	}()
}

func (a *App) pickFile(title, initial string, apply func(string)) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.win,
			Title:       title,
			DefaultPath: initial,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.uiUpdate(func() { apply(paths[0]) })
	}()
}

// --- sources -------------------------------------------------------------

func (a *App) ensureSources() {
	cfg := a.config()
	if len(cfg.Repositories) == 0 {
		a.repoSel = -1
		if !a.repoEditor.Loaded {
			a.repoEditor = repoEditor{Loaded: true}
		}
	} else if !a.repoEditor.Loaded {
		a.repoSel = clampIndex(a.repoSel, len(cfg.Repositories))
		a.loadRepo(cfg.Repositories[a.repoSel])
	}

	if len(cfg.Jobs) == 0 {
		a.jobSel = -1
		if !a.jobEditor.Loaded {
			a.jobEditor = jobEditor{Loaded: true, Schedule: defaultSchedule(), Enabled: true}
		}
	} else if !a.jobEditor.Loaded {
		a.jobSel = clampIndex(a.jobSel, len(cfg.Jobs))
		a.loadJob(cfg.Jobs[a.jobSel])
	}
}

func (a *App) loadRepo(r config.Repository) {
	a.repoEditor = repoEditor{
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

func (a *App) selectRepo(r config.Repository) {
	a.loadRepo(r)
}

func (a *App) newRepo() {
	a.repoSel = -1
	loc := ""
	if cfg := a.config(); cfg.Settings.RESTURL != "" {
		loc = "rest:" + strings.TrimRight(cfg.Settings.RESTURL, "/") + "/"
	}
	a.repoEditor = repoEditor{Loaded: true, Name: "New Source", Location: loc}
}

func (a *App) saveRepo() {
	e := &a.repoEditor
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
		if err := a.secrets.Set(config.RepoPasswordKey(id), typedPassword); err == nil {
			typedPassword = ""
		} else {
			a.setKeyringWarning("No OS credential store: repository passwords stay in config.json. Protect that file.")
			e.Status = "Saved without the OS credential store; the password is in config.json."
		}
	}
	typedREST := e.RestPassword
	restStored := false
	if typedREST != "" {
		if err := a.secrets.Set(config.RepoRESTPasswordKey(id), typedREST); err == nil {
			typedREST = ""
			restStored = true
		} else {
			a.setKeyringWarning("No OS credential store: REST passwords stay in config.json. Protect that file.")
		}
	}

	name := strings.TrimSpace(e.Name)
	local := strings.TrimSpace(e.LocalPath)
	restUser := strings.TrimSpace(e.RestUsername)
	ca := strings.TrimSpace(e.CACertPath)
	notes := e.Notes

	err := a.store.Update(func(c *config.Config) error {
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
	cfg := a.config()
	for i := range cfg.Repositories {
		if cfg.Repositories[i].ID == id {
			a.repoSel = i
			break
		}
	}
	a.redraw()
}

func (a *App) deleteRepo() {
	e := &a.repoEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	err := a.store.Update(func(c *config.Config) error {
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
	_ = a.secrets.Delete(config.RepoPasswordKey(id))
	_ = a.secrets.Delete(config.RepoRESTPasswordKey(id))

	a.repoEditor = repoEditor{}
	a.jobEditor = jobEditor{}
	a.repoSel = -1
	a.jobSel = -1
	a.backupRepoID = ""
	a.snapshots = nil
	a.contents = nil
	a.snapRepoLoaded = ""
	a.snapStatus = ""
	a.ensureSources()
	a.ensureBackups()
	a.redraw()
}

func (a *App) editorRepository() config.Repository {
	e := &a.repoEditor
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

// resolveEditorRepository resolves secrets for a possibly unsaved editor.
func (a *App) resolveEditorRepository(repo config.Repository) (restic.Repository, error) {
	cfg := a.config()
	password := repo.Password
	if password == "" && repo.ID != "" {
		var err error
		password, err = config.ResolveRepositoryPassword(repo, a.secrets)
		if err != nil {
			return restic.Repository{}, err
		}
	}
	if password == "" {
		return restic.Repository{}, errMissingPassword
	}
	restPassword := repo.RestPassword
	if restPassword == "" && repo.ID != "" {
		restPassword = config.ResolveRESTPassword(repo, a.secrets)
	}
	user := repo.RestUsername
	if user == "" {
		user = cfg.Settings.RestUsername
	}
	ca := repo.CACertPath
	if ca == "" {
		ca = cfg.Settings.CACertPath
	}
	return restic.Repository{
		Location: repo.Location, Password: password,
		RESTUsername: user, RESTPassword: restPassword,
		CACertPath: ca, LocalPath: repo.LocalPath,
	}, nil
}

func (a *App) testRepo() {
	e := &a.repoEditor
	repo := a.editorRepository()
	e.Busy = true
	e.Status = "Testing connection…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ok := false
		var err error
		resolved, rerr := a.resolveEditorRepository(repo)
		if rerr != nil {
			err = rerr
		} else {
			ok = a.restic.IsInitialized(ctx, resolved)
		}
		a.uiUpdate(func() {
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

func (a *App) initRepo() {
	e := &a.repoEditor
	repo := a.editorRepository()
	e.Busy = true
	e.Status = "Initializing remote source… (your local copy is not touched)"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var result restic.InitResult
		var err error
		resolved, rerr := a.resolveEditorRepository(repo)
		if rerr != nil {
			err = rerr
		} else {
			result, err = a.restic.Init(ctx, resolved)
		}
		a.uiUpdate(func() {
			e.Busy = false
			if err != nil {
				e.Status = "Init failed: " + err.Error()
				return
			}
			e.Status = result.Message
		})
		if err == nil && result.Success {
			a.notifier.Show("Source", fmt.Sprintf("%s: %s", repo.Name, result.Message), false)
		}
	}()
}

// --- jobs ----------------------------------------------------------------

func (a *App) loadJob(j config.Job) {
	now := time.Now()
	a.jobEditor = jobEditor{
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

func (a *App) selectJob(j config.Job) { a.loadJob(j) }

func (a *App) newJob() {
	cfg := a.config()
	repoID := ""
	if len(cfg.Repositories) > 0 {
		repoID = cfg.Repositories[0].ID
	}
	a.jobSel = -1
	a.jobEditor = jobEditor{
		Loaded: true, Name: "Daily Backup", RepoID: repoID,
		Schedule: defaultSchedule(), Enabled: true,
	}
}

func (a *App) saveJob() {
	e := &a.jobEditor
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
	cfg := a.config()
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

	err := a.store.Update(func(c *config.Config) error {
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
	cfg = a.config()
	for i := range cfg.Jobs {
		if cfg.Jobs[i].ID == id {
			a.jobSel = i
			break
		}
	}
	a.redraw()
}

func (a *App) deleteJob() {
	e := &a.jobEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	err := a.store.Update(func(c *config.Config) error {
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
	a.jobEditor = jobEditor{}
	a.jobSel = -1
	a.ensureSources()
	a.redraw()
}

func (a *App) runJobNow() {
	e := &a.jobEditor
	if e.ID == "" {
		e.Status = "Save the job first."
		return
	}
	if a.sched.RunNow(e.ID) {
		e.Busy = true
		e.Status = "Running…"
	} else {
		e.Status = "Already running, or the job no longer exists."
	}
}
