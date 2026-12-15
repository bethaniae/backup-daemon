package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fakeSecrets struct {
	m        map[string]string
	disabled bool
	failErr  error // simulates a locked/transient credential store
	setErr   error // fails only Set
}

func (f *fakeSecrets) Get(key string) (string, error) {
	if f.disabled {
		return "", fmt.Errorf("no store: %w", errors.ErrUnsupported)
	}
	if f.failErr != nil {
		return "", f.failErr
	}
	v, ok := f.m[key]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}

func (f *fakeSecrets) Set(key, value string) error {
	if f.disabled {
		return fmt.Errorf("no store: %w", errors.ErrUnsupported)
	}
	if f.failErr != nil {
		return f.failErr
	}
	if f.setErr != nil {
		return f.setErr
	}
	if f.m == nil {
		f.m = map[string]string{}
	}
	f.m[key] = value
	return nil
}

func (f *fakeSecrets) Delete(key string) error {
	if f.failErr != nil {
		return f.failErr
	}
	delete(f.m, key)
	return nil
}

func writeFixture(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "config.csharp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOpenMigratesCSharpConfig(t *testing.T) {
	dir := t.TempDir()
	original := writeFixture(t, dir)
	sec := &fakeSecrets{}

	store, err := Open(dir, sec, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Snapshot()
	if len(cfg.Repositories) != 1 || len(cfg.Jobs) != 1 {
		t.Fatalf("repositories=%d jobs=%d", len(cfg.Repositories), len(cfg.Jobs))
	}
	repo := cfg.Repositories[0]
	if repo.Password != "" {
		t.Errorf("plaintext password was not cleared: %q", repo.Password)
	}
	if repo.Location != "rest:https://restic.example.com/myrepo/" {
		t.Errorf("location = %q, want credentials removed", repo.Location)
	}
	if repo.RestUsername != "alice" {
		t.Errorf("REST username = %q, want alice", repo.RestUsername)
	}
	if got := sec.m[RepoPasswordKey("repo1")]; got != "repopass" {
		t.Errorf("stored repo password = %q", got)
	}
	if got := sec.m[RepoRESTPasswordKey("repo1")]; got != "restsecret" {
		t.Errorf("stored REST password = %q", got)
	}
	if cfg.Jobs[0].ScheduleTime.String() != "08:30" {
		t.Errorf("schedule = %s", cfg.Jobs[0].ScheduleTime)
	}
	if cfg.Jobs[0].LastRunUTC == nil || !cfg.Jobs[0].LastRunUTC.Time.Equal(mustTime(t, "2025-01-02T03:04:05Z")) {
		t.Errorf("LastRunUtc not parsed: %v", cfg.Jobs[0].LastRunUTC)
	}
	if !cfg.Settings.StartHidden || !cfg.Settings.ActivateDucky {
		t.Errorf("settings not preserved: %+v", cfg.Settings)
	}
	if cfg.Settings.DownloadFolder == nil || *cfg.Settings.DownloadFolder != "/home/me/Downloads" {
		t.Errorf("download folder = %v", cfg.Settings.DownloadFolder)
	}

	backup, err := os.ReadFile(filepath.Join(dir, "config.pre-go.json"))
	if err != nil {
		t.Fatalf("config.pre-go.json: %v", err)
	}
	if string(backup) != string(original) {
		t.Error("pre-go backup does not match the original config")
	}

	// The active config must not contain either plaintext secret.
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(active, &raw); err != nil {
		t.Fatal(err)
	}
	if got := string(active); strings.Contains(got, "repopass") || strings.Contains(got, "restsecret") {
		t.Errorf("active config still contains a secret:\n%s", got)
	}
}

func TestOpenWithoutCredentialStoreKeepsPlaintext(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir)
	sec := &fakeSecrets{disabled: true}
	store, err := Open(dir, sec, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Snapshot()
	repo := cfg.Repositories[0]
	if repo.Password != "repopass" {
		t.Errorf("password = %q, want the plaintext fallback", repo.Password)
	}
	if repo.Location != "rest:https://restic.example.com/myrepo/" {
		t.Errorf("location = %q, want embedded credentials stripped", repo.Location)
	}
	if repo.RestUsername != "alice" || repo.RestPassword != "restsecret" {
		t.Errorf("REST credentials = %q/%q, want plaintext fallback after stripping", repo.RestUsername, repo.RestPassword)
	}
	if len(store.Warnings()) == 0 {
		t.Error("expected a credential-store warning")
	}
}

func TestApplyRESTCredentialsPrecedenceAndFallback(t *testing.T) {
	sec := &fakeSecrets{m: map[string]string{RepoRESTPasswordKey("r1"): "old"}}
	got := ApplyRESTCredentials("r1", " rest:https://urluser:urlpass@example.com/repo/ ", "formuser", "formpass", sec)
	if got.Location != "rest:https://example.com/repo/" {
		t.Errorf("location = %q", got.Location)
	}
	if got.Username != "urluser" {
		t.Errorf("username = %q, want embedded url user to win", got.Username)
	}
	if !got.Stored || got.Password != "" {
		t.Errorf("result = %+v, want password stored", got)
	}
	if sec.m[RepoRESTPasswordKey("r1")] != "urlpass" {
		t.Errorf("stored secret = %q, want urlpass", sec.m[RepoRESTPasswordKey("r1")])
	}

	// With no embedded credentials, an explicit form password replaces a stored one.
	got = ApplyRESTCredentials("r1", "rest:https://example.com/repo/", "formuser", "formpass", sec)
	if got.Username != "formuser" || sec.m[RepoRESTPasswordKey("r1")] != "formpass" {
		t.Errorf("form credentials not applied: %+v, stored=%q", got, sec.m[RepoRESTPasswordKey("r1")])
	}

	// When the store is unavailable, strip the URL and keep a plaintext fallback.
	disabled := &fakeSecrets{disabled: true}
	got = ApplyRESTCredentials("r2", "rest:https://alice:secret@example.com/repo/", "", "", disabled)
	if got.Location != "rest:https://example.com/repo/" || got.Username != "alice" {
		t.Errorf("fallback result = %+v", got)
	}
	if got.Stored || got.Password != "secret" || !got.PasswordUpdated {
		t.Errorf("fallback password = %+v", got)
	}
}

func TestRoundTripAndDefaults(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Snapshot()
	if cfg.Settings.ResticPath != "restic" {
		t.Errorf("default restic path = %q", cfg.Settings.ResticPath)
	}
	if !cfg.Settings.NotificationsEnabled {
		t.Error("notifications should default to on")
	}
	err = store.Update(func(c *Config) error {
		c.Repositories = append(c.Repositories, Repository{Name: "Docs", Location: "/srv/repo", LocalPath: "/docs"})
		c.Jobs = append(c.Jobs, Job{Name: "Docs", RepositoryID: "x", ScheduleTime: NewDayTime(6, 15), Enabled: true})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Snapshot()
	if len(got.Repositories) != 1 || len(got.Jobs) != 1 {
		t.Fatalf("round trip lost data: %+v", got)
	}
	if got.Repositories[0].ID == "" || got.Jobs[0].ID == "" {
		t.Error("normalization did not assign IDs")
	}
	if got.Jobs[0].ScheduleTime.String() != "06:15" {
		t.Errorf("schedule = %s", got.Jobs[0].ScheduleTime)
	}
}

func TestResolvePasswords(t *testing.T) {
	sec := &fakeSecrets{m: map[string]string{RepoPasswordKey("r"): "stored", RepoRESTPasswordKey("r"): "rest"}}
	repo := Repository{ID: "r", Name: "R"}
	pw, err := ResolveRepositoryPassword(repo, sec)
	if err != nil || pw != "stored" {
		t.Fatalf("password = %q, %v", pw, err)
	}
	if got, err := ResolveRESTPassword(repo, sec); err != nil || got != "rest" {
		t.Fatalf("REST password = %q, %v", got, err)
	}
	// A plaintext fallback is the newer value after a failed store update and
	// must beat any older credential-store entry.
	repo.Password = "fallback"
	repo.RestPassword = "restfallback"
	if pw, err := ResolveRepositoryPassword(repo, sec); err != nil || pw != "fallback" {
		t.Fatalf("password = %q, %v, want fallback to win", pw, err)
	}
	if got, err := ResolveRESTPassword(repo, sec); err != nil || got != "restfallback" {
		t.Fatalf("REST password = %q, %v, want fallback to win", got, err)
	}
	empty := &fakeSecrets{}
	if _, err := ResolveRepositoryPassword(Repository{ID: "x", Name: "X"}, empty); err == nil {
		t.Fatal("expected an error for a missing password")
	}
}

func TestResolveRESTPasswordKeyringError(t *testing.T) {
	locked := errors.New("keyring locked")
	sec := &fakeSecrets{failErr: locked}
	repo := Repository{ID: "r", Name: "R"}
	if _, err := ResolveRESTPassword(repo, sec); !errors.Is(err, locked) {
		t.Fatalf("ResolveRESTPassword error = %v, want keyring error", err)
	}
	repo.RestPassword = "fallback"
	if got, err := ResolveRESTPassword(repo, sec); err != nil || got != "fallback" {
		t.Fatalf("ResolveRESTPassword = %q, %v, want plaintext fallback", got, err)
	}
}

func TestApplyRESTCredentialsStripsMalformedCredentialURL(t *testing.T) {
	got := ApplyRESTCredentials("r1", "rest:https://alice:secret@example.com:bad port/repo/", "", "", &fakeSecrets{})
	if strings.Contains(got.Location, "alice") || strings.Contains(got.Location, "secret") {
		t.Fatalf("malformed credential URL retained credentials: %+v", got)
	}
	if !strings.Contains(got.Location, "example.com") {
		t.Errorf("location lost host: %q", got.Location)
	}
}

func TestApplyRESTCredentialsClearsStaleSecretOnSetFailure(t *testing.T) {
	writeErr := errors.New("keyring write denied")
	sec := &fakeSecrets{m: map[string]string{RepoRESTPasswordKey("r1"): "old"}, setErr: writeErr}
	got := ApplyRESTCredentials("r1", "rest:https://example.com/repo/", "alice", "newpass", sec)
	if got.Stored || got.Password != "newpass" || !errors.Is(got.StoreErr, writeErr) {
		t.Fatalf("ApplyRESTCredentials = %+v", got)
	}
	if _, ok := sec.m[RepoRESTPasswordKey("r1")]; ok {
		t.Fatal("stale credential-store entry survived a failed update")
	}
	// Even if a stale store entry could not be deleted, the plaintext
	// fallback wins during resolution.
	sec2 := &fakeSecrets{m: map[string]string{RepoRESTPasswordKey("r1"): "old"}, failErr: errors.New("locked")}
	repo := Repository{ID: "r1", Name: "R", RestPassword: got.Password}
	if pw, err := ResolveRESTPassword(repo, sec2); err != nil || pw != "newpass" {
		t.Fatalf("ResolveRESTPassword = %q, %v, want new fallback", pw, err)
	}
}

func TestOpenPersistsNormalizedIDsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	// Hand-edited config without IDs. Open must save the generated IDs so a
	// second launch does not regenerate them.
	data := `{"Repositories":[{"Name":"Docs","Location":"/srv/repo"}],"Jobs":[{"Name":"Nightly","RepositoryId":"x","ScheduleTime":"06:15:00"}]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg1 := first.Snapshot()
	if len(cfg1.Repositories) != 1 || len(cfg1.Jobs) != 1 {
		t.Fatalf("config = %+v", cfg1)
	}
	repoID, jobID := cfg1.Repositories[0].ID, cfg1.Jobs[0].ID
	if repoID == "" || jobID == "" {
		t.Fatalf("IDs not normalized: repo=%q job=%q", repoID, jobID)
	}
	second, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := second.Snapshot()
	if cfg2.Repositories[0].ID != repoID || cfg2.Jobs[0].ID != jobID {
		t.Fatalf("IDs changed across reopen: %q/%q -> %q/%q",
			repoID, jobID, cfg2.Repositories[0].ID, cfg2.Jobs[0].ID)
	}
}

func TestOpenPersistsDefaultsAfterCorruptRecovery(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, &fakeSecrets{}, nil); err != nil {
		t.Fatal(err)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(active, &raw); err != nil {
		t.Fatalf("recovered config was not rewritten as valid JSON: %v\n%s", err, active)
	}
	// A second launch sees a valid config and creates no new corrupt copy.
	second, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Snapshot().Settings.ResticPath != "restic" {
		t.Errorf("defaults lost: %+v", second.Snapshot().Settings)
	}
}

func TestCorruptCopiesDoNotOverwriteWithinSameSecond(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	first, err := preserveCorruptCopy(dir, now, []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := preserveCorruptCopy(dir, now, []byte("two"))
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("same corrupt filename reused: %s", first)
	}
	a, _ := os.ReadFile(first)
	b, _ := os.ReadFile(second)
	if string(a) != "one" || string(b) != "two" {
		t.Fatalf("contents = %q / %q, want one / two", a, b)
	}
}

func TestOpenToleratesMalformedJobTimeAlongsideValidData(t *testing.T) {
	dir := t.TempDir()
	data := `{
		"Repositories":[{"Id":"r1","Name":"Docs","Location":"/srv/repo"}],
		"Jobs":[
			{"Id":"j1","Name":"Good","RepositoryId":"r1","ScheduleTime":"06:15:00"},
			{"Id":"j2","Name":"BadTime","RepositoryId":"r1","ScheduleTime":"noon"},
			{"Id":"j3","Name":"Good2","RepositoryId":"r1","ScheduleTime":"21:00:00"}
		],
		"Settings":{"ResticPath":"/opt/restic"}
	}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Snapshot()
	if len(cfg.Repositories) != 1 || cfg.Repositories[0].ID != "r1" {
		t.Fatalf("repositories = %+v", cfg.Repositories)
	}
	if len(cfg.Jobs) != 3 {
		t.Fatalf("jobs = %+v, want all three preserved", cfg.Jobs)
	}
	if cfg.Jobs[0].ScheduleTime.String() != "06:15" || cfg.Jobs[2].ScheduleTime.String() != "21:00" {
		t.Errorf("valid schedules lost: %s / %s", cfg.Jobs[0].ScheduleTime, cfg.Jobs[2].ScheduleTime)
	}
	if cfg.Jobs[1].ScheduleTime.String() != "08:30" {
		t.Errorf("invalid schedule = %s, want default 08:30", cfg.Jobs[1].ScheduleTime)
	}
	if cfg.Settings.ResticPath != "/opt/restic" {
		t.Errorf("settings lost: %+v", cfg.Settings)
	}
	if len(store.Warnings()) == 0 {
		t.Error("expected a warning about the invalid job time")
	}
}

func TestPreGoBackupWarnsRetainsAndCanBeRemoved(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir)
	store, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "config.pre-go.json")
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("pre-go backup missing: %v", err)
	}
	foundWarning := false
	for _, w := range store.Warnings() {
		if strings.Contains(w, "plaintext passwords") && strings.Contains(w, "config.pre-go.json") {
			foundWarning = true
		}
	}
	if !foundWarning {
		t.Errorf("expected warning about plaintext passwords in pre-go backup: %v", store.Warnings())
	}
	if !store.HasLegacyBackup() {
		t.Error("HasLegacyBackup = false")
	}
	if err := store.RemoveLegacyBackup(); err != nil {
		t.Fatal(err)
	}
	if store.HasLegacyBackup() {
		t.Error("backup still exists after RemoveLegacyBackup")
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup file still present: %v", err)
	}
	for _, w := range store.Warnings() {
		if strings.Contains(w, "config.pre-go.json") {
			t.Errorf("legacy warning remained after removal: %v", w)
		}
	}
}

func TestPreGoBackupIsPrivateAndNotOverwritten(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes")
	}
	dir := t.TempDir()
	backup := filepath.Join(dir, "config.pre-go.json")
	if err := os.WriteFile(backup, []byte(`{"Repositories":[{"Id":"old","Password":"pw"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"Repositories":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("backup mode = %o, want 600", mode)
	}
	data, _ := os.ReadFile(backup)
	if !strings.Contains(string(data), `"Id":"old"`) {
		t.Errorf("existing backup was overwritten: %s", data)
	}
	if len(store.Warnings()) == 0 {
		t.Error("expected a warning for the existing plaintext backup")
	}
}

func mustTime(t *testing.T, value string) (out time.Time) {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestMidnightScheduleIsPreserved(t *testing.T) {
	var j Job
	if err := json.Unmarshal([]byte(`{"Name":"Nightly","ScheduleTime":"00:00:00"}`), &j); err != nil {
		t.Fatal(err)
	}
	if j.ScheduleTime.String() != "00:00" {
		t.Fatalf("schedule = %s, want midnight", j.ScheduleTime)
	}
	if !j.Enabled {
		t.Error("a job without Enabled should default to enabled")
	}

	var missing Job
	if err := json.Unmarshal([]byte(`{"Name":"Defaults"}`), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.ScheduleTime.String() != "08:30" {
		t.Fatalf("default schedule = %s, want 08:30", missing.ScheduleTime)
	}
}

func TestCorruptConfigIsPreservedAndDefaultsLoad(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir, &fakeSecrets{}, nil)
	if err != nil {
		t.Fatalf("Open with a corrupt config: %v", err)
	}
	if got := store.Snapshot(); got.Settings.ResticPath != "restic" {
		t.Errorf("defaults not applied: %+v", got.Settings)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.corrupt-") {
			found = true
		}
	}
	if !found {
		t.Error("corrupt config was not preserved")
	}
	if len(store.Warnings()) == 0 {
		t.Error("expected a warning about the corrupt config")
	}
}
