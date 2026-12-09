package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

func TestCheckResticMissing(t *testing.T) {
	a := testApp(t)
	a.Restic = restic.New(filepath.Join(t.TempDir(), "does-not-exist"), t.TempDir())
	a.checkRestic()
	state := a.Status.Snapshot()
	if !state.ResticMissing {
		t.Fatalf("expected restic to be reported missing: %+v", state)
	}
	if !strings.Contains(state.Status, "restic not found") {
		t.Errorf("status = %q", state.Status)
	}
}

func TestNormalizeLocation(t *testing.T) {
	if got := lib.NormalizeLocation("https://restic.example.com/repo/"); got != "rest:https://restic.example.com/repo/" {
		t.Errorf("NormalizeLocation = %q", got)
	}
	if got := lib.NormalizeLocation("rest:https://x/y"); got != "rest:https://x/y" {
		t.Errorf("NormalizeLocation changed a rest: URL: %q", got)
	}
	if !lib.IsValidRepositoryLocation("backups/repo") || !lib.IsValidRepositoryLocation("rest:https://x/y") {
		t.Error("valid locations rejected")
	}
	if lib.IsValidRepositoryLocation("  ") {
		t.Error("empty location accepted")
	}
}
