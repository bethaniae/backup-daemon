package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
)

func (a *App) sourcesView(c *ui.Context, cfg config.Config) {
	a.ensureSources()
	repos := cfg.Repositories
	jobs := cfg.Jobs

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		pageTitle(c, "Sources")

		ui.Row(c).Grow(1).Gap(16).AlignItems(ui.Stretch).Children(func() {
			// Left: lists of repositories and jobs.
			ui.Column(c).Width(300).Gap(8).Children(func() {
				ui.Button(c, "New source").OnClick(a.newRepo)
				if len(repos) == 0 {
					muted(c, "No sources yet.")
				} else {
					a.repoList.Selected = &a.repoSel
					a.repoList.Key = func(i int) any { return repos[i].ID }
					a.repoList.Label = func(i int) string { return repos[i].Name }
					if ui.List(c, &a.repoList, len(repos), func(i int) {
						ui.Text(c, repos[i].Name).Padding(4, 8).SingleLine()
					}).Grow(1).Changed() {
						a.selectRepo(repos[clampIndex(a.repoSel, len(repos))])
					}
				}

				ui.Divider(c)
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, "Jobs").Bold().Grow(1)
					ui.Button(c, "New job").OnClick(a.newJob)
				})
				if len(jobs) == 0 {
					muted(c, "No jobs yet.")
				} else {
					a.jobList.Selected = &a.jobSel
					a.jobList.Key = func(i int) any { return jobs[i].ID }
					a.jobList.Label = func(i int) string { return jobs[i].Name }
					if ui.List(c, &a.jobList, len(jobs), func(i int) {
						ui.Text(c, jobs[i].Name).Padding(4, 8).SingleLine()
					}).Grow(1).Changed() {
						a.selectJob(jobs[clampIndex(a.jobSel, len(jobs))])
					}
				}
			})

			// Right: editors.
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).Gap(14).Children(func() {
					a.repoForm(c, cfg)
					ui.Divider(c)
					a.jobForm(c, cfg)
				})
			})
		})
	})

	if a.confirmRepoDelete {
		switch ui.AlertDialog(c, &a.confirmRepoDelete, "Delete this source?",
			"Its jobs will be deleted too. Backup data in the restic repository is not touched.",
			"Cancel", "Delete") {
		case 1:
			a.deleteRepo()
		}
	}
	if a.confirmJobDelete {
		switch ui.AlertDialog(c, &a.confirmJobDelete, "Delete this job?",
			"The schedule and run history entry for this job are removed. Snapshots stay in the repository.",
			"Cancel", "Delete") {
		case 1:
			a.deleteJob()
		}
	}
}

func (a *App) repoForm(c *ui.Context, cfg config.Config) {
	e := &a.repoEditor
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
						a.pickFolder("Choose the local copy folder to sync", e.LocalPath, func(p string) { e.LocalPath = p })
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
						a.pickFile("Choose a CA certificate", e.CACertPath, func(p string) { e.CACertPath = p })
					})
				})
			})
			ui.Field(c, "Notes", func() {
				ui.TextArea(c, &e.Notes).Height(60).Placeholder("Optional")
			})
		})

		ui.Row(c).Gap(8).Children(func() {
			ui.PrimaryButton(c, "Save").Disabled(e.Busy).OnClick(a.saveRepo)
			ui.Button(c, "Test connection").Disabled(e.Busy || e.ID == "").OnClick(a.testRepo)
			ui.Button(c, "Initialize source").Disabled(e.Busy || e.ID == "").OnClick(a.initRepo)
			ui.Button(c, "Delete").Disabled(e.Busy || e.ID == "").OnClick(func() { a.confirmRepoDelete = true })
		})
		if e.Busy {
			ui.Progress(c, -1).Label("Working")
		}
		if e.Status != "" {
			ui.Text(c, e.Status).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

func (a *App) jobForm(c *ui.Context, cfg config.Config) {
	e := &a.jobEditor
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
			ui.PrimaryButton(c, "Save").Disabled(e.Busy).OnClick(a.saveJob)
			ui.Button(c, "Run now").Disabled(e.Busy || e.ID == "").OnClick(a.runJobNow)
			ui.Button(c, "Delete").Disabled(e.Busy || e.ID == "").OnClick(func() { a.confirmJobDelete = true })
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
