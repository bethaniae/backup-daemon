package pages

import (
	"fmt"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

// schedulerRunEntry keeps dashboard code short.
type schedulerRunEntry = scheduler.RunEntry

type DashboardStore struct {
	State func() lib.RuntimeState
	SyncNow func()
	Navigate func(path string)
	Warnings func() []string
}

func NewDashboardStore(state func() lib.RuntimeState, syncNow func(), navigate func(path string), warnings func() []string) DashboardStore {
	return DashboardStore{
		State: state,
		SyncNow: syncNow,
		Navigate: navigate,
		Warnings: warnings,
	}
}

type DashboardPage struct {
	store DashboardStore
}

func NewDashboardPage(store DashboardStore) *DashboardPage {
	return &DashboardPage{
		store: store,
	}
}

func (p *DashboardPage) View(c *ui.Context, cfg config.Config) {
	t := c.Theme()
	state := p.store.State()
	last := lastSuccessful(cfg)

	ui.Scroll(c).Fill().Padding(20, 20).Children(func() {
		ui.Column(c).Gap(14).Children(func() {
			components.PageTitle(c, "Dashboard")

			components.Card(c, func() {
				ui.Column(c).Gap(8).Children(func() {
					if state.Backing {
						ui.Textf(c, "Backing up %s…", state.BackingJob).FontSize(15).Bold()
						value := state.Percent / 100
						if state.Indeterminate {
							value = -1
						}
						ui.Progress(c, value).Label("Backup progress")
						components.Muted(c, state.Detail)
					} else {
						status := state.Status
						if status == "" {
							status = "Welcome to Backup Manager."
						}
						ui.Text(c, status).FontSize(15)
					}
					if state.ResticMissing {
						components.ErrorText(c, "⚠ restic binary not found. Set its path in Settings.")
					}
					if last != nil {
						components.Muted(c, fmt.Sprintf("Last successful backup: %s (%s)", lib.LocalTime(last.LastSuccessUTC.Time), last.Name))
					} else {
						components.Muted(c, "No backups yet")
					}
				})
			})

			ui.Row(c).Gap(12).Children(func() {
				ui.PrimaryButton(c, "Sync new data now").
					MinWidth(190).MinHeight(46).
					Disabled(state.Backing).
					OnClick(p.store.SyncNow)
				ui.Button(c, "Pull a copy from a backup").
					MinWidth(190).MinHeight(46).
					OnClick(func() {
						p.store.Navigate("backups")
					})
			})

			ui.Text(c, "Recent activity").FontSize(15).Bold()
			if len(state.Recent) == 0 {
				components.Muted(c, "No runs yet. Use Sync new data now, or wait for a scheduled job.")
			} else {
				runs := append([]runRow(nil), toRunRows(state.Recent)...)
				sort.SliceStable(runs, func(i, j int) bool { return runs[i].At.After(runs[j].At) })
				cols := []ui.TableColumn{
					{Title: "When", Width: 140},
					{Title: "Job"},
					{Title: "Source", Width: 150},
					{Title: "Result", Width: 100},
					{Title: "Duration", Width: 90, Align: ui.End},
					{Title: "Added", Width: 90, Align: ui.End},
				}
				ui.Table(c, nil, cols, len(runs), func(row, col int) {
					r := runs[row]
					switch col {
					case 0:
						ui.Text(c, lib.LocalTime(r.At)).SingleLine()
					case 1:
						ui.Text(c, r.Job).SingleLine()
					case 2:
						ui.Text(c, r.Repository).SingleLine()
					case 3:
						text := "Failed"
						color := t.Danger
						if r.Success {
							text, color = "Success", t.Success
						}
						ui.Text(c, text).TextColor(color).SingleLine()
					case 4:
						ui.Text(c, lib.HumanDuration(r.Duration)).SingleLine()
					case 5:
						ui.Text(c, lib.HumanBytes(r.BytesAdded)).SingleLine()
					}
				}).Height(260)
			}

			for _, warning := range p.store.Warnings() {
				components.ErrorText(c, warning)
			}
			if state.KeyringWarning != "" {
				components.ErrorText(c, state.KeyringWarning)
			}
		})
	})
}

type runRow struct {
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
		rows[i] = runRow{At: e.TimestampUTC, Job: e.JobName, Repository: e.RepositoryName, Success: e.Success, Duration: e.Duration, BytesAdded: e.BytesAdded}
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
