package pages

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/pathutil"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

type repoEditor struct {
	ID     string
	Loaded bool

	Name         *ui.Signal[string]
	LocalPath    *ui.Signal[string]
	Location     *ui.Signal[string]
	Password     *ui.Signal[string]
	RestUsername *ui.Signal[string]
	RestPassword *ui.Signal[string]
	CACertPath   *ui.Signal[string]
	Notes        *ui.Signal[string]
	Status       *ui.Signal[string]
	Busy         *ui.Signal[bool]
}

func newRepoEditor() repoEditor {
	return repoEditor{
		Name:         newSignal(""),
		LocalPath:    newSignal(""),
		Location:     newSignal(""),
		Password:     newSignal(""),
		RestUsername: newSignal(""),
		RestPassword: newSignal(""),
		CACertPath:   newSignal(""),
		Notes:        newSignal(""),
		Status:       newSignal(""),
		Busy:         newSignal(false),
	}
}

// SourcesPage owns the Sources screen: repository editor, list selection
// and confirmation dialog. All fields are main-thread-only.
type SourcesPage struct {
	svc *lib.Services
	pageState

	repoSel *ui.Signal[string]

	repoEditor repoEditor
	opMu       sync.Mutex
	editorGen  int
	opSeq      int
	opCancel   context.CancelFunc

	confirmRepoDelete        *ui.Signal[bool]
	confirmClearRepoPassword *ui.Signal[bool]
	confirmClearRESTPassword *ui.Signal[bool]
}

func NewSourcesPage(svc *lib.Services) *SourcesPage {
	return &SourcesPage{
		svc: svc, pageState: newPageState(),
		repoSel:                  newSignal(""),
		repoEditor:               newRepoEditor(),
		confirmRepoDelete:        newSignal(false),
		confirmClearRepoPassword: newSignal(false),
		confirmClearRESTPassword: newSignal(false),
	}
}

func (p *SourcesPage) View(cfg config.Config) {
	ensureOnMount(func() { p.Ensure(cfg) })

	ui.Watch(func() string { return p.repoSel.Get() }, func(id, prev string) {
		if id == "" || id == p.repoEditor.ID {
			return
		}
		if r := cfg.FindRepository(id); r != nil {
			p.LoadRepo(*r)
			p.bump()
		}
	})

	p.content(func() {
		ui.Column().Style(styles.Page).Children(func() {
			components.PageTitle("Sources")

			ui.Row().Style(styles.Split).Children(func() {
				ui.Column().Style(styles.SidePane).Children(func() {
					if len(cfg.Repositories) == 0 {
						components.Muted("No sources yet.")
					} else {
						ui.List(cfg.Repositories, func(r config.Repository) string { return r.ID },
							func(r config.Repository, row ui.ListRow) {
								ui.Row().Style(styles.Row).Children(func() {
									ui.Text(r.Name).Style(styles.RowOneLine)
								})
							}).Select(p.repoSel).RowStyle(styles.RowHover).Style(styles.Bounded)
					}
					ui.Button("New source").OnClick(p.NewRepo)
				})

				ui.ScrollView().Style(styles.ScrollGrow).Children(func() {
					ui.Column().Style(styles.Stack).Children(func() {
						p.repoForm()
					})
				})
			})
		})
	})

	ui.AlertDialog(p.confirmRepoDelete, "Delete this source?",
		"Its jobs will be deleted too. Backup data in the restic repository is not touched.",
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Delete", Destructive: true, OnClick: p.DeleteRepo})
	ui.AlertDialog(p.confirmClearRepoPassword, "Clear the stored repository password?",
		"This removes it from the OS credential store and config.json. Backups fail until you set a new password.",
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Clear password", Destructive: true, OnClick: p.ClearRepoPassword})
	ui.AlertDialog(p.confirmClearRESTPassword, "Clear the stored REST password?",
		"This removes it from the OS credential store and config.json.",
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Clear REST password", Destructive: true, OnClick: p.ClearRESTPassword})
}

// --- list / editor loading ----------------------------------------------

// cancelOp invalidation is done under opMu because a finished operation may
// check its generation from a background goroutine in headless tests.
func (p *SourcesPage) cancelOpLocked() {
	p.opSeq++
	if p.opCancel != nil {
		p.opCancel()
		p.opCancel = nil
	}
}

// beginOp begins a cancellable operation and returns its context, sequence
// and the editor generation it belongs to.
func (p *SourcesPage) beginOp(timeout time.Duration) (context.Context, int, int, context.CancelFunc) {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	if p.opCancel != nil {
		p.opCancel()
		p.opCancel = nil
	}
	p.opSeq++
	seq := p.opSeq
	gen := p.editorGen
	ctx, cancel := context.WithTimeout(p.svc.Context(), timeout)
	p.opCancel = cancel
	return ctx, seq, gen, cancel
}

// withCurrentOp runs fn while holding the operation lock only if seq/gen are
// still current. This keeps a stale completion from racing with a switch.
func (p *SourcesPage) withCurrentOp(seq, gen int, fn func()) bool {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	if seq != p.opSeq || gen != p.editorGen {
		return false
	}
	p.opCancel = nil
	fn()
	return true
}

// editorChanged invalidates the editor identity and cancels any operation tied
// to the previous selection.
func (p *SourcesPage) editorChanged() {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	p.editorGen++
	p.cancelOpLocked()
}

func (p *SourcesPage) Ensure(cfg config.Config) {
	repos := cfg.Repositories
	e := &p.repoEditor
	if len(repos) == 0 {
		p.repoSel.Set("")
		if !e.Loaded {
			p.editorChanged()
			*e = newRepoEditor()
			e.Loaded = true
		}
		return
	}
	if e.Loaded && e.ID != "" && cfg.FindRepository(e.ID) == nil {
		p.editorChanged()
		*e = newRepoEditor()
	}
	if !e.Loaded {
		p.repoSel.Set(repos[0].ID)
		p.LoadRepo(repos[0])
	} else if p.repoSel.Get() == "" && e.ID != "" {
		p.repoSel.Set(e.ID)
	}
}

func (p *SourcesPage) LoadRepo(r config.Repository) {
	p.editorChanged()
	e := &p.repoEditor
	location := lib.RedactLocation(r.Location)
	restUser := r.RestUsername
	restPassword := r.RestPassword
	if creds, err := restic.ParseRESTCredentials(r.Location); err == nil {
		location = creds.RepoUrl
		if creds.Username != "" {
			restUser = creds.Username
		}
		if creds.Password != "" {
			restPassword = creds.Password
		}
	}
	e.ID = r.ID
	e.Name.Set(r.Name)
	e.LocalPath.Set(r.LocalPath)
	e.Location.Set(location)
	e.Password.Set(r.Password)
	e.RestUsername.Set(restUser)
	e.RestPassword.Set(restPassword)
	e.CACertPath.Set(r.CACertPath)
	e.Notes.Set(lib.NotesValue(r))
	e.Status.Set("")
	e.Busy.Set(false)
	e.Loaded = true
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
	if id := p.repoSel.Peek(); id != "" && cfg.FindRepository(id) != nil {
		return id
	}
	if len(cfg.Repositories) > 0 {
		return cfg.Repositories[0].ID
	}
	return ""
}

func (p *SourcesPage) NewRepo() {
	p.editorChanged()
	p.repoSel.Set("")
	loc := ""
	restUser := ""
	restPassword := ""
	if cfg := p.svc.Config(); cfg.Settings.RESTURL != "" {
		loc = lib.RESTLocationFromURL(cfg.Settings.RESTURL)
		if creds, err := restic.ParseRESTCredentials(loc); err == nil {
			loc = creds.RepoUrl
			restUser = creds.Username
			restPassword = creds.Password
		}
	}
	e := newRepoEditor()
	e.Loaded = true
	e.Name.Set("New Source")
	e.Location.Set(loc)
	e.RestUsername.Set(restUser)
	e.RestPassword.Set(restPassword)
	p.repoEditor = e
	p.bump()
}

type secretSnapshot struct {
	value  string
	exists bool
}

func snapshotSecret(secrets config.SecretStore, key string) secretSnapshot {
	if secrets == nil {
		return secretSnapshot{}
	}
	v, err := secrets.Get(key)
	if err == nil && v != "" {
		return secretSnapshot{value: v, exists: true}
	}
	return secretSnapshot{}
}

func restoreSecret(secrets config.SecretStore, key string, snap secretSnapshot) {
	if secrets == nil {
		return
	}
	if snap.exists {
		_ = secrets.Set(key, snap.value)
	} else {
		_ = secrets.Delete(key)
	}
}

func (p *SourcesPage) SaveRepo() {
	e := &p.repoEditor
	if !e.Loaded {
		return
	}
	name := strings.TrimSpace(e.Name.Get())
	location := strings.TrimSpace(e.Location.Get())
	if name == "" || location == "" {
		e.Status.Set("Name and source location are required.")
		return
	}
	if strings.TrimSpace(e.LocalPath.Get()) == "" {
		e.Status.Set("Set the local copy folder (the folder to keep synced).")
		return
	}
	local, err := pathutil.Absolute(e.LocalPath.Get())
	if err != nil {
		e.Status.Set("Local folder: " + err.Error())
		return
	}
	ca, err := pathutil.RequireFile(e.CACertPath.Get(), "CA certificate")
	if err != nil {
		e.Status.Set(err.Error())
		return
	}
	loc := lib.NormalizeLocation(location)
	if !lib.IsValidRepositoryLocation(loc) {
		e.Status.Set("Source location is not a valid restic location.")
		return
	}
	if restic.HasEmbeddedCredentials(loc) {
		if _, err := restic.ParseRESTCredentials(loc); err != nil {
			e.Status.Set("Source location has invalid embedded credentials: " + err.Error())
			return
		}
	}
	cfg := p.svc.Config()
	typedPassword := e.Password.Get()
	if typedPassword == "" && cfg.FindRepository(e.ID) == nil {
		e.Status.Set("Enter the repository password.")
		return
	}

	// Generate a new ID locally; it only becomes the editor's ID after the
	// config write succeeds.
	id := e.ID
	if id == "" {
		id = config.NewID()
	}
	repoPasswordKey := config.RepoPasswordKey(id)
	restPasswordKey := config.RepoRESTPasswordKey(id)
	oldRepoSecret := snapshotSecret(p.svc.Secrets, repoPasswordKey)
	oldRestSecret := snapshotSecret(p.svc.Secrets, restPasswordKey)

	// Write secrets first, keeping plaintext fallbacks when the credential
	// store is unavailable. If the config write fails, restore both entries
	// so ID/secret state stays consistent.
	var warnings []string
	repoPassword := ""
	if typedPassword != "" {
		if err := p.svc.Secrets.Set(repoPasswordKey, typedPassword); err != nil {
			// Do not leave an older credential-store entry behind that would
			// take precedence over the new plaintext fallback.
			_ = p.svc.Secrets.Delete(repoPasswordKey)
			repoPassword = typedPassword
			warnings = append(warnings, fmt.Sprintf("repository password kept in config.json (%v)", err))
		}
	}

	restUser := strings.TrimSpace(e.RestUsername.Get())
	restUpdate := config.ApplyRESTCredentials(id, loc, restUser, e.RestPassword.Get(), p.svc.Secrets)
	loc = restUpdate.Location
	restUser = restUpdate.Username
	restPassword := ""
	if restUpdate.PasswordUpdated {
		if !restUpdate.Stored {
			restPassword = restUpdate.Password
			warnings = append(warnings, fmt.Sprintf("REST password kept in config.json (%v)", restUpdate.StoreErr))
		}
	}
	notes := e.Notes.Get()

	err = p.svc.Store.Update(func(c *config.Config) error {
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
		if typedPassword != "" {
			// Empty means the password moved to the credential store.
			repo.Password = repoPassword
		}
		if restUpdate.PasswordUpdated {
			repo.RestPassword = restPassword
		}
		return nil
	})
	if err != nil {
		restoreSecret(p.svc.Secrets, repoPasswordKey, oldRepoSecret)
		restoreSecret(p.svc.Secrets, restPasswordKey, oldRestSecret)
		e.Status.Set("Save failed: " + err.Error())
		return
	}
	e.LocalPath.Set(local)
	e.CACertPath.Set(ca)
	e.Location.Set(loc)
	e.RestUsername.Set(restUser)
	e.ID = id
	e.Password.Set("")
	e.RestPassword.Set("")
	e.Loaded = true
	if len(warnings) > 0 {
		msg := "Saved without the OS credential store: " + strings.Join(warnings, "; ") + "."
		e.Status.Set(msg)
		p.svc.Status.SetKeyringWarning(strings.Join(warnings, "; "))
	} else {
		e.Status.Set("Saved.")
	}
	p.repoSel.Set(id)
	p.svc.ConfigChanged()
	p.bump()
}

// deleteStoredSecret removes a credential-store entry. A missing entry or a
// platform without a credential store is not an error; a locked or failing
// store is, so the caller can refuse to leave inconsistent state behind.
func (p *SourcesPage) deleteStoredSecret(key string) error {
	if p.svc.Secrets == nil {
		return nil
	}
	err := p.svc.Secrets.Delete(key)
	if err == nil || errors.Is(err, config.ErrSecretNotFound) || errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return err
}

// ClearRepoPassword removes the stored repository passphrase from both the
// credential store and config.json.
func (p *SourcesPage) ClearRepoPassword() {
	p.confirmClearRepoPassword.Set(false)
	e := &p.repoEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	if err := p.deleteStoredSecret(config.RepoPasswordKey(id)); err != nil {
		e.Status.Set("Could not clear repository password: " + err.Error())
		p.bump()
		return
	}
	err := p.svc.Store.Update(func(c *config.Config) error {
		if repo := c.FindRepository(id); repo != nil {
			repo.Password = ""
		}
		return nil
	})
	if err != nil {
		e.Status.Set("Clear failed: " + err.Error())
		p.bump()
		return
	}
	e.Password.Set("")
	e.Status.Set("Stored repository password cleared.")
	p.svc.ConfigChanged()
	p.bump()
}

// ClearRESTPassword removes the stored rest-server password from both the
// credential store and config.json, including any legacy credentials
// embedded in the location URL.
func (p *SourcesPage) ClearRESTPassword() {
	p.confirmClearRESTPassword.Set(false)
	e := &p.repoEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	if err := p.deleteStoredSecret(config.RepoRESTPasswordKey(id)); err != nil {
		e.Status.Set("Could not clear REST password: " + err.Error())
		p.bump()
		return
	}
	err := p.svc.Store.Update(func(c *config.Config) error {
		repo := c.FindRepository(id)
		if repo == nil {
			return nil
		}
		repo.RestPassword = ""
		if creds, err := restic.ParseRESTCredentials(repo.Location); err == nil {
			repo.Location = creds.RepoUrl
			if creds.Username != "" && repo.RestUsername == "" {
				repo.RestUsername = creds.Username
			}
		}
		return nil
	})
	if err != nil {
		e.Status.Set("Clear failed: " + err.Error())
		p.bump()
		return
	}
	e.RestPassword.Set("")
	if loc := lib.NormalizeLocation(e.Location.Get()); loc != "" {
		if creds, err := restic.ParseRESTCredentials(loc); err == nil {
			e.Location.Set(creds.RepoUrl)
			if creds.Username != "" && strings.TrimSpace(e.RestUsername.Get()) == "" {
				e.RestUsername.Set(creds.Username)
			}
		}
	}
	e.Status.Set("Stored REST password cleared.")
	p.svc.ConfigChanged()
	p.bump()
}

func (p *SourcesPage) DeleteRepo() {
	e := &p.repoEditor
	if e.ID == "" {
		return
	}
	id := e.ID
	var removedJobs []string
	for _, j := range p.svc.Config().Jobs {
		if j.RepositoryID == id {
			removedJobs = append(removedJobs, j.ID)
		}
	}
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
		e.Status.Set("Delete failed: " + err.Error())
		return
	}
	if p.svc.Status != nil {
		for _, jobID := range removedJobs {
			p.svc.Status.RemoveJob(jobID)
		}
	}
	_ = p.svc.Secrets.Delete(config.RepoPasswordKey(id))
	_ = p.svc.Secrets.Delete(config.RepoRESTPasswordKey(id))

	p.editorChanged()
	p.repoEditor = newRepoEditor()
	p.repoSel.Set("")
	p.svc.ConfigChanged()
	p.Ensure(p.svc.Config())
	p.bump()
}

func (p *SourcesPage) editorRepository() config.Repository {
	e := &p.repoEditor
	local, err := pathutil.Absolute(e.LocalPath.Get())
	if err != nil {
		local = strings.TrimSpace(e.LocalPath.Get())
	}
	ca, err := pathutil.Absolute(e.CACertPath.Get())
	if err != nil {
		ca = strings.TrimSpace(e.CACertPath.Get())
	}
	return config.Repository{
		ID:           e.ID,
		Name:         e.Name.Get(),
		LocalPath:    local,
		Location:     lib.NormalizeLocation(e.Location.Get()),
		Password:     e.Password.Get(),
		RestUsername: e.RestUsername.Get(),
		RestPassword: e.RestPassword.Get(),
		CACertPath:   ca,
	}
}

func (p *SourcesPage) testRepo() {
	if !p.repoEditor.Loaded || p.repoEditor.ID == "" {
		return
	}
	e := &p.repoEditor
	repo := p.editorRepository()
	ctx, seq, gen, cancel := p.beginOp(30 * time.Second)
	e.Busy.Set(true)
	e.Status.Set("Testing connection…")
	p.bump()
	p.svc.Go(func() {
		defer cancel()
		var check restic.RepoCheck
		var err error
		resolved, rerr := p.svc.Resolver.ResolveDraft(repo)
		if rerr != nil {
			err = rerr
		} else {
			check = p.svc.Restic.CheckRepository(ctx, resolved)
		}
		p.svc.Host.Update(func() {
			p.withCurrentOp(seq, gen, func() {
				e.Busy.Set(false)
				switch {
				case err != nil:
					e.Status.Set("Error: " + err.Error())
				case check.State == restic.RepoStateInitialized:
					e.Status.Set("Connection OK (source exists).")
				case check.State == restic.RepoStateNotInitialized:
					e.Status.Set("Source not found. Use Initialize source to create it.")
				case check.State == restic.RepoStateAuth:
					e.Status.Set("Authentication failed: " + check.Message)
				case check.State == restic.RepoStateUnreachable:
					e.Status.Set("Connection failed: " + check.Message)
				default:
					e.Status.Set("Test failed: " + check.Message)
				}
				p.bump()
			})
		})
	})
}

func (p *SourcesPage) initRepo() {
	if !p.repoEditor.Loaded || p.repoEditor.ID == "" {
		return
	}
	e := &p.repoEditor
	repo := p.editorRepository()
	ctx, seq, gen, cancel := p.beginOp(2 * time.Minute)
	e.Busy.Set(true)
	e.Status.Set("Initializing remote source… (your local copy is not touched)")
	p.bump()
	p.svc.Go(func() {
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
			p.withCurrentOp(seq, gen, func() {
				e.Busy.Set(false)
				if err != nil {
					e.Status.Set("Init failed: " + err.Error())
					p.bump()
					return
				}
				e.Status.Set(result.Message)
				p.bump()
				if result.Success {
					p.svc.Notifier.Show("Source", fmt.Sprintf("%s: %s", repo.Name, result.Message), false)
				}
			})
		})
	})
}

// --- forms ---------------------------------------------------------------

func (p *SourcesPage) repoForm() {
	e := &p.repoEditor

	ui.Column().Style(styles.StackTight).Children(func() {
		ui.Text("Source details").Style(styles.SectionTitle)
		if !e.Loaded || (e.ID == "" && e.Name.Peek() == "") {
			components.Muted("Choose a source on the left, or create one.")
			return
		}
		ui.Form(func() {
			ui.Field("Name", func() {
				ui.TextInput(e.Name).Placeholder("Friendly name")
			})
			ui.Field("Local folder", func() {
				ui.Row().Style(styles.FieldRow).Children(func() {
					ui.TextInput(e.LocalPath).Placeholder("Folder to keep backed up").Style(styles.Grow)
					ui.Button("Browse…").OnClick(func() {
						p.svc.Host.PickFolder("Choose the local copy folder to sync", e.LocalPath.Peek(), func(path string) {
							e.LocalPath.Set(path)
						})
					})
				})
			}).Description("The folder restic reads. It is never modified.")
			ui.Field("Location", func() {
				ui.TextInput(e.Location).Placeholder("rest:https://restic.example.com/myrepo/")
			}).Description("Use rest: for rest-server. sftp:, s3: and rclone: pass through to restic.")
			ui.Field("Password", func() {
				ui.Row().Style(styles.FieldRow).Children(func() {
					ui.TextInput(e.Password).Password(true).Placeholder("Leave blank to keep the stored password").Style(styles.Grow)
					ui.Button("Clear").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(func() {
						p.confirmClearRepoPassword.Set(true)
					})
				})
			}).Description("Stored in the OS credential store when available.")
			ui.Field("REST username", func() {
				ui.TextInput(e.RestUsername).Placeholder("rest-server user (optional)")
			})
			ui.Field("REST password", func() {
				ui.Row().Style(styles.FieldRow).Children(func() {
					ui.TextInput(e.RestPassword).Password(true).Placeholder("Leave blank to keep the stored password").Style(styles.Grow)
					ui.Button("Clear").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(func() {
						p.confirmClearRESTPassword.Set(true)
					})
				})
			})
			ui.Field("CA certificate", func() {
				ui.Row().Style(styles.FieldRow).Children(func() {
					ui.TextInput(e.CACertPath).Placeholder("PEM file (optional)").Style(styles.Grow)
					ui.Button("Browse…").OnClick(func() {
						p.svc.Host.PickFile("Choose a CA certificate", e.CACertPath.Peek(), func(path string) {
							e.CACertPath.Set(path)
						})
					})
				})
			})
			ui.Field("Notes", func() {
				ui.TextArea(e.Notes).Placeholder("Optional").Style(styles.NotesArea)
			})
		})

		ui.Row().Style(styles.ControlRow).Children(func() {
			ui.PrimaryButton("Save").Disabled(func() bool { return e.Busy.Get() }).OnClick(p.SaveRepo)
			ui.Button("Test connection").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(p.testRepo)
			ui.Button("Initialize source").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(p.initRepo)
			ui.Button("Delete").Disabled(func() bool { return e.Busy.Get() || e.ID == "" }).OnClick(func() {
				p.confirmRepoDelete.Set(true)
			})
		})
		ui.Show(func() bool { return e.Busy.Get() }, func() {
			ui.ProgressBar(-1).Label("Working").Style(styles.ProgressMedium)
		})
		ui.Show(func() bool { return e.Status.Get() != "" }, func() {
			ui.Text(e.Status).Style(styles.Status)
		})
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
