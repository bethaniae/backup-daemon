package pages

import (
	"fmt"
	"sort"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

// schedulerRunEntry keeps dashboard code short.
type schedulerRunEntry = scheduler.RunEntry

type DashboardStore struct {
	// Status follows the running backup, the restic probe and recent runs.
	Status *ui.Signal[lib.RuntimeState]
	// Config returns the latest config snapshot; ConfigVersion wakes the
	// views that read it after config.json changed.
	Config          func() config.Config
	ConfigVersion   *ui.Signal[int]
	WarningsVersion *ui.Signal[int]
	SyncNow         func()
	Navigate        func(path string)
	Warnings        func() []string
}

type DashboardPage struct {
	store DashboardStore
}

func NewDashboardPage(store DashboardStore) *DashboardPage {
	if store.Config == nil {
		store.Config = func() config.Config { return config.Default() }
	}
	if store.ConfigVersion == nil {
		store.ConfigVersion = ui.NewSignal(0)
	}
	if store.WarningsVersion == nil {
		store.WarningsVersion = ui.NewSignal(0)
	}
	if store.Status == nil {
		store.Status = ui.NewSignalFunc(lib.RuntimeState{}, nil)
	}
	if store.SyncNow == nil {
		store.SyncNow = func() {}
	}
	if store.Navigate == nil {
		store.Navigate = func(string) {}
	}
	if store.Warnings == nil {
		store.Warnings = func() []string { return nil }
	}
	return &DashboardPage{store: store}
}

func (p *DashboardPage) View() {
	status := p.store.Status

	ui.ScrollView().Style(styles.PageScroll).Children(func() {
		ui.Column().Style(styles.Stack).Children(func() {
			components.PageTitle("Dashboard")

			components.Card(func() {
				ui.Column().Style(styles.StackTight).Children(func() {
					ui.Show(func() bool { return status.Get().Backing }, func() {
						ui.Text(func() string {
							return fmt.Sprintf("Backing up %s…", status.Get().BackingJob)
						}).Style(styles.CardTitle)
						ui.ProgressBar(func() float64 {
							st := status.Get()
							if st.Indeterminate {
								return -1
							}
							return st.Percent / 100
						}).Style(styles.FillWidth).Label("Backup progress")
						ui.Text(func() string { return status.Get().Detail }).Style(styles.Muted)
					}, func() {
						ui.Text(func() string {
							text := status.Get().Status
							if text == "" {
								return "Welcome to Backup Manager."
							}
							return text
						}).Style(styles.Body)
					})
					ui.Show(func() bool { return status.Get().ResticMissing }, func() {
						components.ErrorText("⚠ restic binary not found. Set its path in Settings.")
					})
					ui.Text(func() string {
						// ConfigVersion is read so this line follows a
						// finished backup, which updates the jobs' times.
						p.store.ConfigVersion.Get()
						cfg := p.store.Config()
						if last := lastSuccessful(cfg); last != nil {
							return fmt.Sprintf("Last successful backup: %s (%s)", lib.LocalTime(last.LastSuccessUTC.Time), last.Name)
						}
						return "No backups yet"
					}).Style(styles.Muted)
				})
			})

			ui.Row().Style(styles.ToolbarWide).Children(func() {
				ui.PrimaryButton("Sync new data now").
					Style(s.MinWidth(190), s.MinHeight(46)).
					Disabled(func() bool { return status.Get().Backing }).
					OnClick(p.store.SyncNow)
				ui.Button("Pull a copy from a backup").
					Style(s.MinWidth(190), s.MinHeight(46)).
					OnClick(func() { p.store.Navigate("backups") })
			})

			ui.Text("Recent activity").Style(styles.CardTitle)
			ui.DynamicOn(func() string {
				recent := status.Get().Recent
				if len(recent) == 0 {
					return "0"
				}
				last := recent[len(recent)-1]
				return fmt.Sprintf("%d/%d", len(recent), last.TimestampUTC.UnixNano())
			}, func(string) {
				recent := status.Peek().Recent
				if len(recent) == 0 {
					components.Muted("No runs yet. Use Sync new data now, or wait for a scheduled job.")
					return
				}
				runs := append([]runRow(nil), toRunRows(recent)...)
				sort.SliceStable(runs, func(i, j int) bool { return runs[i].At.After(runs[j].At) })
				cols := []ui.TableColumn{
					{Title: "When", Width: 140},
					{Title: "Job"},
					{Title: "Source", Width: 150},
					{Title: "Result", Width: 100},
					{Title: "Duration", Width: 90, Align: s.End},
					{Title: "Added", Width: 90, Align: s.End},
				}
				ui.Table(runs, func(r runRow) string { return r.Key }, cols, func(r runRow, col int) {
					switch col {
					case 0:
						ui.Text(lib.LocalTime(r.At)).Style(styles.TableCell)
					case 1:
						ui.Text(r.Job).Style(styles.TableCell)
					case 2:
						ui.Text(r.Repository).Style(styles.TableCell)
					case 3:
						text := "Failed"
						color := s.Palette.Danger
						if r.Success {
							text, color = "Success", s.Palette.Success
						}
						ui.Text(text).Style(styles.TableCell, s.TextColor(color))
					case 4:
						ui.Text(lib.HumanDuration(r.Duration)).Style(styles.TableCell)
					case 5:
						ui.Text(lib.HumanBytes(r.BytesAdded)).Style(styles.TableCell)
					}
				}).Style(styles.RecentTable)
			})

			ui.Dynamic(func() {
				p.store.WarningsVersion.Get()
				for _, warning := range p.store.Warnings() {
					components.ErrorText(warning)
				}
			})
			ui.Show(func() bool { return status.Get().KeyringWarning != "" }, func() {
				components.ErrorText(status.Peek().KeyringWarning)
			})
		})
	})
}

type runRow struct {
	Key        string
	At         time.Time
	Job        string
	Repository string
	Success    bool
	Duration   time.Duration
	BytesAdded int64
}

func toRunRows(entries []schedulerRunEntry) []runRow {
	rows := make([]runRow, len(entries))
	for i, e := range entries {
		rows[i] = runRow{
			Key:        fmt.Sprintf("%d/%s", e.TimestampUTC.UnixNano(), e.JobID),
			At:         e.TimestampUTC,
			Job:        e.JobName,
			Repository: e.RepositoryName,
			Success:    e.Success,
			Duration:   e.Duration,
			BytesAdded: e.BytesAdded,
		}
	}
	return rows
}

func lastSuccessful(cfg config.Config) *config.Job {
	var best *config.Job
	for i := range cfg.Jobs {
		j := &cfg.Jobs[i]
		if j.LastSuccessUTC == nil {
			continue
		}
		if best == nil || j.LastSuccessUTC.After(best.LastSuccessUTC.Time) {
			best = j
		}
	}
	return best
}
