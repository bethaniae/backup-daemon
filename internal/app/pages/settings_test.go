package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
)

func TestSettingsRendersDefaults(t *testing.T) {
	dir := t.TempDir()
	store, err := config.Open(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	editor := newSettingsEditor()
	// Loaded skips the asynchronous restic version probe in a headless
	// test; the async path is exercised in the real app.
	editor.Loaded = true
	editor.ResticPath.Set("restic")
	editor.Notifications.Set(true)
	editor.ResticVersion.Set("restic 0.18.1")
	p := &SettingsPage{
		svc:    &lib.Services{Store: store, Status: &lib.AppRuntime{}},
		editor: editor,
	}
	tt := ui.NewTester(func() { p.View(store.Snapshot()) }, 800, 700)
	assertViewClean(t, tt)
	for _, want := range []string{"Settings", "restic binary", "Show notifications", "Start Backup Manager when I log in", "Activate Ducky"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
}

func settingsActionServices(t *testing.T) (*SettingsPage, *lib.Services) {
	t.Helper()
	svc, _, _, _, _ := actionServices(t)
	p := NewSettingsPage(svc)
	p.editor.Loaded = true
	return p, svc
}

func writeVersionScript(t *testing.T, dir, name, output string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	body := "#!/bin/sh\necho '" + output + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTestResticPathUpdatesStatusAndVersion(t *testing.T) {
	p, svc := settingsActionServices(t)
	good := writeVersionScript(t, t.TempDir(), "restic", "restic 9.9.9")
	p.editor.ResticPath.Set(good)
	p.testResticPath()
	if got := p.editor.Status.Get(); got != "Checking restic…" {
		t.Errorf("initial status = %q", got)
	}
	waitPageStatus(t, svc, func() string { return p.editor.Status.Get() }, "restic found: restic 9.9.9")
	if got := p.editor.ResticVersion.Get(); got != "restic 9.9.9" {
		t.Errorf("version = %q", got)
	}

	missing := filepath.Join(t.TempDir(), "no-such-restic")
	p.editor.ResticPath.Set(missing)
	p.testResticPath()
	waitPageStatus(t, svc, func() string { return p.editor.Status.Get() }, "restic test failed")
	if got := p.editor.ResticVersion.Get(); !strings.Contains(got, "Not found") {
		t.Errorf("failure version = %q", got)
	}
}

func TestTestResticPathDropsOutOfOrderProbe(t *testing.T) {
	p, svc := settingsActionServices(t)
	dir := t.TempDir()
	gate := t.TempDir()
	t.Setenv("GATE", gate)
	script := func(name string) string {
		path := filepath.Join(dir, name)
		body := `#!/bin/sh
base=$(basename "$0")
touch "$GATE/started-$base"
while [ ! -f "$GATE/go-$base" ]; do sleep 0.01; done
echo "restic $base"
`
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := script("resticA")
	second := script("resticB")

	p.editor.ResticPath.Set(first)
	p.testResticPath()
	waitForPath(t, filepath.Join(gate, "started-resticA"))
	p.editor.ResticPath.Set(second)
	p.testResticPath()
	waitForPath(t, filepath.Join(gate, "started-resticB"))

	if err := os.WriteFile(filepath.Join(gate, "go-resticB"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitPageStatus(t, svc, func() string { return p.editor.Status.Get() }, "restic found: restic resticB")
	if err := os.WriteFile(filepath.Join(gate, "go-resticA"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	svc.Host.Update(func() {
		if got := p.editor.ResticVersion.Get(); got != "restic resticB" {
			t.Errorf("stale probe overwrote version: %q", got)
		}
		if got := p.editor.Status.Get(); got != "restic found: restic resticB" {
			t.Errorf("stale probe overwrote status: %q", got)
		}
	})
	svc.StopWork(2 * time.Second)
}

func TestSaveSettingsNormalizesAndTrimsPathsAndURL(t *testing.T) {
	p, svc := settingsActionServices(t)
	p.setOpenAtLogin = func(bool) error { return nil }
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, []byte("pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	resticScript := writeVersionScript(t, dir, "restic", "restic 1.0.0")
	p.editor.ResticPath.Set(" " + resticScript + " ")
	p.editor.RESTURL.Set("  rest:rest:https://restic.example.com/  ")
	p.editor.RestUsername.Set(" alice ")
	p.editor.CACertPath.Set(" " + ca + " ")
	p.editor.DownloadFolder.Set(" ~/pulls ")
	p.saveSettings()
	if got := p.editor.Status.Get(); got != "Settings saved." {
		t.Fatalf("status = %q", got)
	}
	settings := svc.Config().Settings
	if settings.ResticPath != resticScript {
		t.Errorf("ResticPath = %q", settings.ResticPath)
	}
	if settings.RESTURL != "rest:https://restic.example.com/" {
		t.Errorf("RESTURL = %q", settings.RESTURL)
	}
	if settings.RestUsername != "alice" {
		t.Errorf("RestUsername = %q", settings.RestUsername)
	}
	if settings.CACertPath != ca {
		t.Errorf("CACertPath = %q", settings.CACertPath)
	}
	if settings.DownloadFolder == nil || *settings.DownloadFolder != filepath.Join(home, "pulls") {
		t.Errorf("DownloadFolder = %v", settings.DownloadFolder)
	}
	svc.StopWork(2 * time.Second)
}

func TestDeleteLegacyBackupFromSettings(t *testing.T) {
	p, svc := settingsActionServices(t)
	backup := svc.Paths.Backup
	if err := os.WriteFile(backup, []byte(`{"Repositories":[{"Password":"pw"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p.DeleteLegacyBackup()
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("backup still exists: %v", err)
	}
	if got := p.editor.Status.Get(); got != "Old config backup deleted." {
		t.Errorf("status = %q", got)
	}
}

func TestSaveSettingsPersistsStrictSFTP(t *testing.T) {
	p, svc := settingsActionServices(t)
	p.setOpenAtLogin = func(bool) error { return nil }
	p.editor.StrictSFTP.Set(true)
	p.saveSettings()
	if !svc.Config().Settings.StrictSFTPHostKeys {
		t.Error("StrictSFTPHostKeys was not saved")
	}
	svc.StopWork(2 * time.Second)
}

func TestSaveSettingsRejectsMissingCACert(t *testing.T) {
	p, svc := settingsActionServices(t)
	p.editor.CACertPath.Set(filepath.Join(t.TempDir(), "missing.pem"))
	p.saveSettings()
	if got := p.editor.Status.Get(); !strings.Contains(got, "does not exist") {
		t.Errorf("status = %q, want missing CA error", got)
	}
	svc.StopWork(2 * time.Second)
}

func TestSaveSettingsReprobesRestic(t *testing.T) {
	p, svc := settingsActionServices(t)
	p.setOpenAtLogin = func(bool) error { return nil }
	good := writeVersionScript(t, t.TempDir(), "restic", "restic 7.7.7")
	probed := make(chan string, 1)
	svc.SetResticProber(func() {
		probed <- svc.Config().Settings.ResticPath
	})
	p.editor.ResticPath.Set(good)
	p.saveSettings()
	select {
	case got := <-probed:
		if got != good {
			t.Errorf("probe used %q, want %q", got, good)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("saving settings did not trigger a restic re-probe")
	}
	if got := p.editor.Status.Get(); got != "Settings saved." {
		t.Errorf("status = %q", got)
	}
	svc.StopWork(2 * time.Second)
}
