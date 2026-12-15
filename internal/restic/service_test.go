package restic

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseRESTCredentials(t *testing.T) {
	tests := []struct {
		in   string
		want Credentials
		err  bool
	}{
		{"rest:https://alice:secret@example.com/repo/", Credentials{RepoUrl: "rest:https://example.com/repo/", Username: "alice", Password: "secret"}, false},
		{"rest:https://example.com/repo/", Credentials{}, true},
		{"rest:https://alice@example.com/repo/", Credentials{RepoUrl: "rest:https://example.com/repo/", Username: "alice"}, false},
		{"rest:https://alice:p%40ss@example.com/repo/", Credentials{RepoUrl: "rest:https://example.com/repo/", Username: "alice", Password: "p@ss"}, false},
		{"sftp:user@host:/srv/repo", Credentials{}, true},
	}
	for _, tt := range tests {
		got, err := ParseRESTCredentials(tt.in)
		if (err != nil) != tt.err {
			t.Errorf("ParseRESTCredentials(%q) error = %v, want error %v", tt.in, err, tt.err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseRESTCredentials(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestServiceNormalizesBinary(t *testing.T) {
	svc := New("  /opt/restic  ", "")
	if got := svc.binary(); got != "/opt/restic" {
		t.Errorf("New binary = %q", got)
	}
	svc.SetBinary("  restic-test  ")
	if got := svc.binary(); got != "restic-test" {
		t.Errorf("SetBinary = %q", got)
	}
	svc.SetBinary("   ")
	if got := svc.binary(); got != "restic" {
		t.Errorf("SetBinary empty = %q", got)
	}
}

func TestNormalizeLocationVariants(t *testing.T) {
	tests := map[string]string{
		" https://example.com/repo/ ":          "rest:https://example.com/repo/",
		"rest:rest:https://example.com/repo/":  "rest:https://example.com/repo/",
		"rest: rest:https://example.com/repo/": "rest:https://example.com/repo/",
		"  /srv/repo  ":                        "/srv/repo",
	}
	for in, want := range tests {
		if got := NormalizeLocation(in); got != want {
			t.Errorf("NormalizeLocation(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseRESTCredentialsRedactsErrors(t *testing.T) {
	inputs := []string{
		"rest:https://alice:secret@example.com:bad port/repo/",
		"https://alice:secret@example.com/repo/",
		"rest:https://alice:secret@example.com/repo/%zz",
	}
	for _, in := range inputs {
		_, err := ParseRESTCredentials(in)
		if err == nil {
			t.Errorf("ParseRESTCredentials(%q) unexpectedly succeeded", in)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "alice") {
			t.Errorf("error leaked credentials for %q: %v", in, err)
		}
	}
}

func TestBuildCmdArgsRedactsMalformedCredentialURL(t *testing.T) {
	malformed := "rest:https://alice:secret@example.com:bad port/repo/"
	env, _ := buildCmdArgs(Repository{Location: malformed}, "", []string{"PATH=/bin"})
	got := value(env, "RESTIC_REPOSITORY")
	if strings.Contains(got, "secret") || strings.Contains(got, "alice") {
		t.Errorf("RESTIC_REPOSITORY leaked credentials: %q", got)
	}
}

func TestBuildCmdArgsStrictSFTP(t *testing.T) {
	_, global := buildCmdArgsWithSFTP(Repository{Location: "sftp:user@host:/repo"}, "", []string{"PATH=/bin"}, true)
	joined := strings.Join(global, " ")
	for _, want := range []string{"-oStrictHostKeyChecking=yes", "-oBatchMode=yes", "-oConnectTimeout=10"} {
		if !strings.Contains(joined, want) {
			t.Errorf("strict sftp options missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "KnownHostsFile="+os.DevNull) || strings.Contains(joined, "StrictHostKeyChecking=no") {
		t.Errorf("strict sftp options still disable host checking: %s", joined)
	}
}

func TestBuildCmdArgsREST(t *testing.T) {
	repo := Repository{
		Location: "rest:https://urluser:urlpass@example.com/repo/",
		Password: "repo-pass", RESTUsername: "api", CACertPath: "/tmp/ca.pem",
	}
	env, global := buildCmdArgs(repo, "/cache", []string{"PATH=/bin"})
	if got := value(env, "RESTIC_REPOSITORY"); got != "rest:https://example.com/repo/" {
		t.Errorf("RESTIC_REPOSITORY = %q", got)
	}
	if got := value(env, "RESTIC_PASSWORD"); got != "repo-pass" {
		t.Errorf("RESTIC_PASSWORD = %q", got)
	}
	if got := value(env, "RESTIC_REST_USERNAME"); got != "api" {
		t.Errorf("RESTIC_REST_USERNAME = %q", got)
	}
	if got := value(env, "RESTIC_REST_PASSWORD"); got != "urlpass" {
		t.Errorf("RESTIC_REST_PASSWORD = %q", got)
	}
	if got := value(env, "RESTIC_CACHE_DIR"); got != "/cache" {
		t.Errorf("RESTIC_CACHE_DIR = %q", got)
	}
	if strings.Join(global, " ") != "--cacert /tmp/ca.pem" {
		t.Errorf("global = %v", global)
	}
	for _, kv := range env {
		if strings.Contains(kv, "urluser") || strings.Contains(kv, "urlpass") && !strings.Contains(kv, "RESTIC_REST_PASSWORD") {
			t.Errorf("credentials leaked into env: %s", kv)
		}
	}
}

func TestBuildCmdArgsKeepsUserCache(t *testing.T) {
	env, _ := buildCmdArgs(Repository{Location: "/repo"}, "/default", []string{"RESTIC_CACHE_DIR=/mine"})
	if got := value(env, "RESTIC_CACHE_DIR"); got != "/mine" {
		t.Errorf("RESTIC_CACHE_DIR = %q, want the parent's", got)
	}
}

func TestBuildCmdArgsSFTP(t *testing.T) {
	env, global := buildCmdArgs(Repository{Location: "sftp:user@host:/repo"}, "", []string{"PATH=/bin"})
	if value(env, "RESTIC_REST_USERNAME") != "" {
		t.Error("REST variables set for sftp")
	}
	if strings.Join(global, " ") != "-o sftp.args="+sftpSSHOptions {
		t.Errorf("global = %v", global)
	}
	for _, opt := range []string{
		"-oBatchMode=yes",
		"-oStrictHostKeyChecking=no",
		"-oUserKnownHostsFile=" + os.DevNull,
		"-oGlobalKnownHostsFile=" + os.DevNull,
		"-oConnectTimeout=",
	} {
		if !strings.Contains(sftpSSHOptions, opt) {
			t.Errorf("sftpSSHOptions missing %q: %s", opt, sftpSSHOptions)
		}
	}

	_, global = buildCmdArgs(Repository{Location: "sftp:user@host:/repo"}, "", []string{"RESTIC_SFTP_COMMAND=ssh"})
	if len(global) != 0 {
		t.Errorf("global = %v with RESTIC_SFTP_COMMAND set", global)
	}
}

func TestBuildCmdArgsS3(t *testing.T) {
	parent := []string{"AWS_ACCESS_KEY_ID=id", "AWS_SECRET_ACCESS_KEY=secret", "AWS_DEFAULT_REGION=eu-west-1"}
	env, global := buildCmdArgs(Repository{Location: "s3:s3.amazonaws.com/bucket"}, "", parent)
	if len(global) != 0 {
		t.Errorf("global = %v", global)
	}
	if value(env, "AWS_ACCESS_KEY_ID") != "id" {
		t.Error("AWS env was not passed through")
	}
}

func value(env []string, key string) string {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}

func fakeRestic(t *testing.T, lines string) *Service {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "restic")
	script := "#!/bin/sh\n" + lines + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return New(path, filepath.Join(dir, "cache"))
}

func TestBackupStreamsProgress(t *testing.T) {
	svc := fakeRestic(t, `echo '{"message_type":"status","percent_done":0.5,"files_done":1,"total_files":2,"total_bytes":100,"bytes_done":50,"current_file":"/tmp/a"}'
echo '{"message_type":"summary","data_added":123,"files_new":2}'`)
	local := t.TempDir()
	var events []Progress
	result, err := svc.Backup(context.Background(), Repository{Location: "/repo", Password: "x"}, BackupJob{LocalPath: local}, func(p Progress) {
		events = append(events, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BytesAdded != 123 || result.FilesNew != 2 {
		t.Errorf("result = %+v", result)
	}
	if len(events) != 2 || events[0].MessageType != "status" || events[1].MessageType != "summary" {
		t.Fatalf("events = %+v", events)
	}
	if events[0].CurrentFile != "/tmp/a" {
		t.Errorf("current file = %q", events[0].CurrentFile)
	}
}

func TestBackupReportsErrorEvent(t *testing.T) {
	svc := fakeRestic(t, `echo '{"message_type":"error","error":"disk full"}'`)
	_, err := svc.Backup(context.Background(), Repository{Location: "/repo"}, BackupJob{LocalPath: t.TempDir()}, nil)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v", err)
	}
}

func TestBackupMissingFolder(t *testing.T) {
	svc := fakeRestic(t, `exit 0`)
	_, err := svc.Backup(context.Background(), Repository{Location: "/repo"}, BackupJob{LocalPath: filepath.Join(t.TempDir(), "nope")}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestRestoreRepeatsInclude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	svc := fakeRestic(t, `: > "$CAPTURE"`+"\n"+`for a in "$@"; do printf '%s\n' "$a" >> "$CAPTURE"; done`)
	capture := filepath.Join(t.TempDir(), "args")
	svc.ParentEnv = append(os.Environ(), "CAPTURE="+capture)
	err := svc.Restore(context.Background(), Repository{Location: "/repo"}, "abc", "/target", []string{"/a", "/b c"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{"restore", "abc", "--target", "/target", "--include", "/a", "--include", "/b c"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("args = %q, want %q", got, want)
	}
}

func TestListContents(t *testing.T) {
	svc := fakeRestic(t, `echo '{"path":"/a"}'
echo '{"nodes":[{"path":"/b"},{"path":"/c"}]}'`)
	paths, err := svc.ListContents(context.Background(), Repository{Location: "/repo"}, "snap")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/a", "/b", "/c"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

func TestNodesKeepsTypesAndSizes(t *testing.T) {
	svc := fakeRestic(t, `echo '{"path":"/a","type":"dir"}'
echo '{"nodes":[{"path":"/a/b.txt","type":"file","size":12}]}'`)
	nodes, err := svc.Nodes(context.Background(), Repository{Location: "/repo"}, "snap")
	if err != nil {
		t.Fatal(err)
	}
	want := []Node{{Path: "/a", Type: "dir"}, {Path: "/a/b.txt", Type: "file", Size: 12}}
	if len(nodes) != len(want) {
		t.Fatalf("nodes = %+v, want %+v", nodes, want)
	}
	for i := range want {
		if nodes[i].Path != want[i].Path || nodes[i].Type != want[i].Type || nodes[i].Size != want[i].Size {
			t.Errorf("node %d = %+v, want %+v", i, nodes[i], want[i])
		}
	}
}

func TestDumpWritesFileContents(t *testing.T) {
	svc := fakeRestic(t, `printf 'hello'`)
	var out bytes.Buffer
	if err := svc.Dump(context.Background(), Repository{Location: "/repo"}, "snap", "/a.txt", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello" {
		t.Errorf("dump = %q, want hello", out.String())
	}
}

func TestBackendOf(t *testing.T) {
	tests := map[string]Backend{
		"rest:https://x/y": BackendREST,
		"sftp:u@h:/p":      BackendSFTP,
		"s3:bucket":        BackendS3,
		"rclone:remote:":   BackendRclone,
		"/srv/repo":        BackendLocal,
		"C:\\repo":         BackendLocal,
		"":                 BackendOther,
	}
	for loc, want := range tests {
		if got := BackendOf(loc); got != want {
			t.Errorf("BackendOf(%q) = %q, want %q", loc, got, want)
		}
	}
}

func TestBackupScannerFailureDoesNotHang(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	// More than the 4 MiB scanner limit on a single line; the child keeps
	// writing after the scanner stops, which used to deadlock Wait.
	svc := fakeRestic(t, `dd if=/dev/zero bs=1024 count=5000 2>/dev/null | tr '\0' a
echo`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := svc.Backup(ctx, Repository{Location: "/repo"}, BackupJob{LocalPath: t.TempDir()}, nil)
	if err == nil || !strings.Contains(err.Error(), "read restic progress") {
		t.Fatalf("err = %v", err)
	}
}

func TestBackupFallsBackToErrorEventWhenStderrEmpty(t *testing.T) {
	svc := fakeRestic(t, `echo '{"message_type":"error","error":"disk full"}'
exit 1`)
	_, err := svc.Backup(context.Background(), Repository{Location: "/repo"}, BackupJob{LocalPath: t.TempDir()}, nil)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v", err)
	}
}

func TestBackupCancellationReturnsContextError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	svc := fakeRestic(t, `sleep 30`)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := svc.Backup(ctx, Repository{Location: "/repo"}, BackupJob{LocalPath: t.TempDir()}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestCheckReportsFailureAndScannerError(t *testing.T) {
	svc := fakeRestic(t, `echo 'one problem' >&2
exit 1`)
	err := svc.Check(context.Background(), Repository{Location: "/repo"}, nil)
	if err == nil || !strings.Contains(err.Error(), "one problem") {
		t.Fatalf("err = %v", err)
	}

	svc = fakeRestic(t, `dd if=/dev/zero bs=1024 count=2000 2>/dev/null | tr '\0' a >&2
echo`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = svc.Check(ctx, Repository{Location: "/repo"}, nil)
	if err == nil || !strings.Contains(err.Error(), "read restic check output") {
		t.Fatalf("oversized line err = %v", err)
	}

	svc = fakeRestic(t, `sleep 30`)
	ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err = svc.Check(ctx, Repository{Location: "/repo"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel err = %v", err)
	}
}

func TestNodesReportsMalformedJSONAndFailure(t *testing.T) {
	svc := fakeRestic(t, `echo '{"path":"/a"}'
echo 'not json'`)
	_, err := svc.Nodes(context.Background(), Repository{Location: "/repo"}, "snap")
	if err == nil || !strings.Contains(err.Error(), "decode restic ls") {
		t.Fatalf("err = %v", err)
	}

	svc = fakeRestic(t, `echo 'ls broke' >&2
exit 1`)
	_, err = svc.Nodes(context.Background(), Repository{Location: "/repo"}, "snap")
	if err == nil || !strings.Contains(err.Error(), "ls broke") {
		t.Fatalf("err = %v", err)
	}

	svc = fakeRestic(t, `sleep 30`)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = svc.Nodes(ctx, Repository{Location: "/repo"}, "snap")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel err = %v", err)
	}
}

func TestCheckRepositoryClassifiesErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want RepoState
	}{
		{"existing", `echo '[]'`, RepoStateInitialized},
		{"missing local", `echo 'Fatal: unable to open config file: Stat: stat /repo/config: no such file or directory' >&2
exit 1`, RepoStateNotInitialized},
		{"missing remote", `echo 'Fatal: unable to open config file: 404 Not Found' >&2
exit 1`, RepoStateNotInitialized},
		{"bad password", `echo 'Fatal: wrong password or no key found' >&2
exit 1`, RepoStateAuth},
		{"rest auth", `echo 'Fatal: unable to open config file: 401 Unauthorized' >&2
exit 1`, RepoStateAuth},
		{"connection refused", `echo 'Fatal: unable to open config file: Get "http://127.0.0.1:18080/repo/config": dial tcp 127.0.0.1:18080: connect: connection refused' >&2
exit 1`, RepoStateUnreachable},
		{"tls", `echo 'Fatal: unable to open config file: Get "https://restic.example.com/repo/config": tls: failed to verify certificate: x509: certificate signed by unknown authority' >&2
exit 1`, RepoStateUnreachable},
		{"other", `echo 'Fatal: unexpected repository failure' >&2
exit 1`, RepoStateError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := fakeRestic(t, tt.body)
			check := svc.CheckRepository(context.Background(), Repository{Location: "/repo"})
			if check.State != tt.want {
				t.Fatalf("state = %q, message %q, want %q", check.State, check.Message, tt.want)
			}
			if tt.want != RepoStateInitialized && check.Message == "" {
				t.Error("failure had an empty message")
			}
		})
	}
}

func TestInitDoesNotRunAfterAuthOrConnectionError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stderr string
	}{
		{"auth", "Fatal: wrong password or no key found"},
		{"connection", "Fatal: unable to open config file: dial tcp 127.0.0.1:18080: connect: connection refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			capture := filepath.Join(dir, "args")
			svc := fakeRestic(t, `printf '%s\n' "$*" >> "$CAPTURE"
case "$1" in
  snapshots) echo '`+tc.stderr+`' >&2; exit 1;;
  init) echo "created restic repository";;
esac`)
			svc.ParentEnv = append(os.Environ(), "CAPTURE="+capture)
			_, err := svc.Init(context.Background(), Repository{Location: "/repo", Password: "pw"})
			if err == nil {
				t.Fatal("expected Init to fail")
			}
			data, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if strings.HasPrefix(line, "init") {
					t.Fatalf("init ran after %s error:\n%s", tc.name, data)
				}
			}
		})
	}
}
