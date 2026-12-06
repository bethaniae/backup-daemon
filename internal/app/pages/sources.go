package pages

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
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

// SourcesPage owns the Sources screen: repository editor, list selection
// and confirmation dialog. All fields are main-thread-only.
type SourcesPage struct {
	svc *lib.Services

	repoList ui.ListState
	repoSel  int

	repoEditor repoEditor

	confirmRepoDelete bool
}

func NewSourcesPage(svc *lib.Services) *SourcesPage {
	return &SourcesPage{svc: svc, repoSel: -1}
}

func (p *SourcesPage) View(c *ui.Context, cfg config.Config) {
	p.Ensure(cfg)
	repos := cfg.Repositories

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		components.PageTitle(c, "Sources")

		ui.Row(c).Grow(1).Gap(16).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(300).Gap(16).Children(func() {
				// Rows take the height a List estimates before it has
				// measured them, so the auto-sized scroll area keeps its
				// height from the first frame and the button below it
				// does not move once the rows are measured.
				rowHeight := c.Theme().Space(8)
				ui.Scroll(c).Children(func() {
					if len(repos) == 0 {
						components.Muted(c, "No sources yet.")
					} else {
						p.repoList.Selected = &p.repoSel
						p.repoList.Key = func(i int) any { return repos[i].ID }
						p.repoList.Label = func(i int) string { return repos[i].Name }
						if ui.List(c, &p.repoList, len(repos), func(i int) {
							ui.Row(c).Height(rowHeight).Padding(0, 8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, repos[i].Name).SingleLine()
							})
						}).Changed() {
							p.SelectRepo(repos[clampIndex(p.repoSel, len(repos))])
						}
					}
				})
				ui.Button(c, "New source").OnClick(p.NewRepo)
			})

			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(14).Children(func() {
					p.repoForm(c, cfg)
				})
			})

		})
	})

	if p.confirmRepoDelete {
		switch ui.AlertDialog(c, &p.confirmRepoDelete, "Delete this source?",
			"Its jobs will be deleted too. Backup data in the restic repository is not touched.",
			"Cancel", "Delete") {
		case 1:
			p.DeleteRepo()
		}
	}
}

// --- list / editor loading ----------------------------------------------

func (p *SourcesPage) Ensure(cfg config.Config) {
	if len(cfg.Repositories) == 0 {
		p.repoSel = -1
		if !p.repoEditor.Loaded {
			p.repoEditor = repoEditor{Loaded: true}
		}
	} else if !p.repoEditor.Loaded {
		p.repoSel = clampIndex(p.repoSel, len(cfg.Repositories))
		p.LoadRepo(cfg.Repositories[p.repoSel])
	}
}

func (p *SourcesPage) LoadRepo(r config.Repository) {
	p.repoEditor = repoEditor{
		ID:           r.ID,
		Name:         r.Name,
		LocalPath:    r.LocalPath,
		Location:     r.Location,
		Password:     r.Password,
		RestUsername: r.RestUsername,
		RestPassword: r.RestPassword,
		CACertPath:   r.CACertPath,
		Notes:        lib.NotesValue(r),
		Loaded:       true,
	}
}

func (p *SourcesPage) SelectRepo(r config.Repository) {
	p.LoadRepo(r)
}

// SelectedID returns the source the Sources page shows, for another
// page's default choice.
func (p *SourcesPage) SelectedID(cfg config.Config) string {
	if p.repoEditor.ID != "" {
		return p.repoEditor.ID
	}
	if p.repoSel >= 0 && p.repoSel < len(cfg.Repositories) {
		return cfg.Repositories[p.repoSel].ID
	}
	if len(cfg.Repositories) > 0 {
		return cfg.Repositories[0].ID
	}
	return ""
}

func (p *SourcesPage) NewRepo() {
	p.repoSel = -1
	loc := ""
	if cfg := p.svc.Config(); cfg.Settings.RESTURL != "" {
		loc = "rest:" + strings.TrimRight(cfg.Settings.RESTURL, "/") + "/"
	}
	p.repoEditor = repoEditor{Loaded: true, Name: "New Source", Location: loc}
}

func (p *SourcesPage) SaveRepo() {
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
	loc := lib.NormalizeLocation(e.Location)
	if !lib.IsValidRepositoryLocation(loc) {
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
		if err := p.svc.Secrets.Set(config.RepoPasswordKey(id), typedPassword); err == nil {
			typedPassword = ""
		} else {
			p.svc.Status.SetKeyringWarning("No OS credential store: repository passwords stay in config.json. Protect that file.")
			e.Status = "Saved without the OS credential store; the password is in config.json."
		}
	}
	typedREST := e.RestPassword
	restStored := false
	if typedREST != "" {
		if err := p.svc.Secrets.Set(config.RepoRESTPasswordKey(id), typedREST); err == nil {
			typedREST = ""
			restStored = true
		} else {
			p.svc.Status.SetKeyringWarning("No OS credential store: REST passwords stay in config.json. Protect that file.")
		}
	}

	name := strings.TrimSpace(e.Name)
	local := strings.TrimSpace(e.LocalPath)
	restUser := strings.TrimSpace(e.RestUsername)
	ca := strings.TrimSpace(e.CACertPath)
	notes := e.Notes

	err := p.svc.Store.Update(func(c *config.Config) error {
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
	cfg := p.svc.Config()
	for i := range cfg.Repositories {
		if cfg.Repositories[i].ID == id {
			p.repoSel = i
			break
		}
	}
	p.svc.Host.Redraw()
}

func (p *SourcesPage) DeleteRepo() {
	e := &p.repoEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	err := p.svc.Store.Update(func(c *config.Config) error {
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
	_ = p.svc.Secrets.Delete(config.RepoPasswordKey(id))
	_ = p.svc.Secrets.Delete(config.RepoRESTPasswordKey(id))

	p.repoEditor = repoEditor{}
	p.repoSel = -1
	p.Ensure(p.svc.Config())
	p.svc.Host.Redraw()
}

func (p *SourcesPage) editorRepository() config.Repository {
	e := &p.repoEditor
	return config.Repository{
		ID:           e.ID,
		Name:         e.Name,
		LocalPath:    e.LocalPath,
		Location:     lib.NormalizeLocation(e.Location),
		Password:     e.Password,
		RestUsername: e.RestUsername,
		RestPassword: e.RestPassword,
		CACertPath:   e.CACertPath,
	}
}

func (p *SourcesPage) testRepo() {
	e := &p.repoEditor
	repo := p.editorRepository()
	e.Busy = true
	e.Status = "Testing connection…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ok := false
		var err error
		resolved, rerr := p.svc.Resolver.ResolveDraft(repo)
		if rerr != nil {
			err = rerr
		} else {
			ok = p.svc.Restic.IsInitialized(ctx, resolved)
		}
		p.svc.Host.Update(func() {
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

func (p *SourcesPage) initRepo() {
	e := &p.repoEditor
	repo := p.editorRepository()
	e.Busy = true
	e.Status = "Initializing remote source… (your local copy is not touched)"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var result restic.InitResult
		var err error
		resolved, rerr := p.svc.Resolver.ResolveDraft(repo)
		if rerr != nil {
			err = rerr
		} else {
			result, err = p.svc.Restic.Init(ctx, resolved)
		}
		p.svc.Host.Update(func() {
			e.Busy = false
			if err != nil {
				e.Status = "Init failed: " + err.Error()
				return
			}
			e.Status = result.Message
		})
		if err == nil && result.Success {
			p.svc.Notifier.Show("Source", fmt.Sprintf("%s: %s", repo.Name, result.Message), false)
		}
	}()
}

// --- forms ---------------------------------------------------------------

func (p *SourcesPage) repoForm(c *ui.Context, cfg config.Config) {
	e := &p.repoEditor
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Source details").FontSize(16).Bold()
		if !e.Loaded || (e.ID == "" && e.Name == "") {
			components.Muted(c, "Choose a source on the left, or create one.")
			return
		}
		ui.Form(c, func() {
			ui.Field(c, "Name", func() { ui.TextInput(c, &e.Name).Placeholder("Friendly name") })
			ui.Field(c, "Local folder", func() {
				ui.Row(c).Gap(6).Children(func() {
					ui.TextInput(c, &e.LocalPath).Grow(1).Placeholder("Folder to keep backed up")
					ui.Button(c, "Browse…").OnClick(func() {
						p.svc.Host.PickFolder("Choose the local copy folder to sync", e.LocalPath, func(path string) { e.LocalPath = path })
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
						p.svc.Host.PickFile("Choose a CA certificate", e.CACertPath, func(path string) { e.CACertPath = path })
					})
				})
			})
			ui.Field(c, "Notes", func() {
				ui.TextArea(c, &e.Notes).Height(60).Placeholder("Optional")
			})
		})

		ui.Row(c).Gap(8).Children(func() {
			ui.PrimaryButton(c, "Save").Disabled(e.Busy).OnClick(p.SaveRepo)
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
