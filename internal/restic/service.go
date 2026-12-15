package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/bethaniae/backup-daemon/internal/pathutil"
)

// Service runs the restic CLI. Its settings may change while the scheduler
// is using it (the user can edit the restic path in Settings).
type Service struct {
	// ParentEnv overrides the inherited environment. Tests use it; the app
	// leaves it nil to inherit its own.
	ParentEnv []string

	mu         sync.RWMutex
	binaryName string
	cacheDir   string
	strictSFTP bool
}

// BackupJob is the job-specific part of a backup.
type BackupJob struct {
	LocalPath string
	Excludes  []string
	Tags      []string
}

// New returns a service for a restic binary and cache directory.
func New(binary, cacheDir string) *Service {
	return &Service{binaryName: normalizeBinary(binary), cacheDir: cacheDir}
}

// SetBinary changes the restic executable used for later commands.
func (s *Service) SetBinary(binary string) {
	binary = normalizeBinary(binary)
	s.mu.Lock()
	s.binaryName = binary
	s.mu.Unlock()
}

func normalizeBinary(binary string) string {
	binary = strings.TrimSpace(binary)
	if binary == "" {
		return "restic"
	}
	return binary
}

// SetCacheDir changes the RESTIC_CACHE_DIR used for later commands.
func (s *Service) SetCacheDir(dir string) {
	s.mu.Lock()
	s.cacheDir = dir
	s.mu.Unlock()
}

// Binary returns the restic executable.
func (s *Service) binary() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.binaryName
}

func (s *Service) cacheDirValue() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cacheDir
}

// SetStrictSFTPHostKeys makes sftp: connections verify hosts against the
// user's known_hosts files. It remains non-interactive (BatchMode=yes), so a
// scheduled run fails instead of prompting when a host key is unknown.
func (s *Service) SetStrictSFTPHostKeys(strict bool) {
	s.mu.Lock()
	s.strictSFTP = strict
	s.mu.Unlock()
}

func (s *Service) strictSFTPHostKeys() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.strictSFTP
}

func (s *Service) parentEnv() []string {
	if s.ParentEnv != nil {
		return s.ParentEnv
	}
	return os.Environ()
}

// Version returns the output of `restic version`.
func (s *Service) Version(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, s.binary(), "version")
	cmd.Env = s.parentEnv()
	configureProcess(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runCommand(cmd); err != nil {
		return "", fmt.Errorf("restic version: %s", normalizeError(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// RepoState classifies the result of checking a repository.
type RepoState string

const (
	RepoStateInitialized    RepoState = "initialized"
	RepoStateNotInitialized RepoState = "not_initialized"
	RepoStateAuth           RepoState = "auth_error"
	RepoStateUnreachable    RepoState = "unreachable"
	RepoStateError          RepoState = "error"
)

// RepoCheck is the classified result of checking whether a repository exists.
type RepoCheck struct {
	State   RepoState
	Message string
}

// Err returns a non-nil error for any state other than initialized.
func (c RepoCheck) Err() error {
	if c.State == RepoStateInitialized {
		return nil
	}
	return errors.New(c.Message)
}

// prepareRepo normalizes configured paths and validates optional files before
// a restic command runs. Relative paths and ~ are resolved once here so
// terminal and autostart launches behave the same.
func (s *Service) prepareRepo(repo Repository) (Repository, error) {
	if strings.TrimSpace(repo.CACertPath) != "" {
		ca, err := pathutil.RequireFile(repo.CACertPath, "CA certificate")
		if err != nil {
			return repo, err
		}
		repo.CACertPath = ca
	} else {
		repo.CACertPath = ""
	}
	if strings.TrimSpace(repo.LocalPath) != "" {
		local, err := pathutil.Absolute(repo.LocalPath)
		if err != nil {
			return repo, fmt.Errorf("local copy folder: %w", err)
		}
		repo.LocalPath = local
	}
	return repo, nil
}

// CheckRepository probes a repository and classifies failures instead of
// collapsing them into a bool.
func (s *Service) CheckRepository(ctx context.Context, repo Repository) RepoCheck {
	prepared, err := s.prepareRepo(repo)
	if err != nil {
		return RepoCheck{State: RepoStateError, Message: err.Error()}
	}
	repo = prepared
	cmd, _ := s.command(ctx, repo, "snapshots", "--json", "--last", "1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runCommand(cmd); err != nil {
		if ctx.Err() != nil {
			return RepoCheck{State: RepoStateError, Message: ctx.Err().Error()}
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return RepoCheck{State: classifyRepositoryError(msg), Message: msg}
	}
	return RepoCheck{State: RepoStateInitialized}
}

func classifyRepositoryError(message string) RepoState {
	lower := strings.ToLower(message)
	if containsAny(lower,
		"wrong password", "no key found", "invalid password", "bad password",
		"password is incorrect", "authentication failed", "authentication required",
		"unauthorized", "forbidden", "access denied", "permission denied (publickey)",
	) {
		return RepoStateAuth
	}
	if containsAny(lower,
		"connection refused", "connection reset", "connection timed out", "i/o timeout",
		"no such host", "network is unreachable", "host is unreachable", "dial tcp",
		"tls:", "x509:", "certificate", "tls handshake", "handshake failed",
		"server misbehaving", "temporary failure in name resolution", "proxyconnect",
		"unexpected eof", "ssh: connect",
	) {
		return RepoStateUnreachable
	}
	if containsAny(lower,
		"unable to open config file", "repository does not exist", "does not exist",
		"no such file or directory", "specified key does not exist", "404 not found",
		"is there a repository", "not initialized",
	) {
		return RepoStateNotInitialized
	}
	return RepoStateError
}

func containsAny(s string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// Init initializes a repository without ever overwriting an existing one.
func (s *Service) Init(ctx context.Context, repo Repository) (InitResult, error) {
	if strings.TrimSpace(repo.Location) == "" || strings.TrimSpace(repo.Password) == "" {
		return InitResult{}, errors.New("source location and password are required")
	}
	check := s.CheckRepository(ctx, repo)
	switch check.State {
	case RepoStateInitialized:
		return InitResult{Success: true, AlreadyExists: true, Message: "A source already exists at this location. Nothing was changed."}, nil
	case RepoStateNotInitialized:
		// Only initialize after confirming the repository is absent. Auth,
		// network and TLS errors must be shown without attempting init.
	default:
		return InitResult{Success: false, Message: check.Message}, check.Err()
	}
	if _, err := s.output(ctx, repo, "init"); err != nil {
		return InitResult{Success: false, Message: err.Error()}, err
	}
	return InitResult{Success: true, Message: "Source initialized."}, nil
}

// IsInitialized reports whether a repository already exists. Prefer
// CheckRepository when the failure reason matters.
func (s *Service) IsInitialized(ctx context.Context, repo Repository) bool {
	return s.CheckRepository(ctx, repo).State == RepoStateInitialized
}

// Snapshots lists the repository's snapshots.
func (s *Service) Snapshots(ctx context.Context, repo Repository) ([]Snapshot, error) {
	out, err := s.output(ctx, repo, "snapshots", "--json")
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return []Snapshot{}, nil
	}
	var snapshots []Snapshot
	if err := json.Unmarshal(out, &snapshots); err != nil {
		return nil, fmt.Errorf("decode snapshots: %w", err)
	}
	if snapshots == nil {
		snapshots = []Snapshot{}
	}
	return snapshots, nil
}

// Backup runs a backup and streams JSON progress. progress may be nil.
func (s *Service) Backup(ctx context.Context, repo Repository, job BackupJob, progress func(Progress)) (BackupResult, error) {
	if strings.TrimSpace(job.LocalPath) == "" {
		return BackupResult{}, errors.New("the local copy folder is missing or not set on the source")
	}
	local, err := pathutil.RequireDir(job.LocalPath, "local copy folder")
	if err != nil {
		return BackupResult{}, err
	}
	job.LocalPath = local
	prepared, err := s.prepareRepo(repo)
	if err != nil {
		return BackupResult{}, err
	}
	repo = prepared

	args := []string{"backup", "--json", job.LocalPath}
	for _, e := range job.Excludes {
		if strings.TrimSpace(e) == "" {
			continue
		}
		args = append(args, "--exclude", e)
	}
	for _, t := range job.Tags {
		if strings.TrimSpace(t) == "" {
			continue
		}
		args = append(args, "--tag", t)
	}

	cmd, all := s.command(ctx, repo, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return BackupResult{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := startCommand(cmd); err != nil {
		return BackupResult{}, fmt.Errorf("start restic: %w", err)
	}
	defer func() {
		_ = stdout.Close()
	}()

	var result BackupResult
	var eventErr string
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var p Progress
		if err := json.Unmarshal(line, &p); err != nil {
			continue // restic may print a non-JSON line; ignore it
		}
		switch p.MessageType {
		case "status":
			if progress != nil {
				progress(p)
			}
		case "summary":
			result.BytesAdded = p.DataAdded
			result.FilesNew = p.FilesNew
			if progress != nil {
				progress(p)
			}
		case "error":
			eventErr = p.Error
			if progress != nil {
				progress(p)
			}
		}
	}
	scanErr := scanner.Err()
	if scanErr != nil {
		// Stop the child before Wait: it may still be writing to stdout and
		// would otherwise block forever on the full pipe.
		terminateCommand(cmd)
	}
	waitErr := cmd.Wait()
	cleanupCommand(cmd)
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if scanErr != nil {
		return result, fmt.Errorf("read restic progress: %w", scanErr)
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = eventErr
		}
		return result, fmt.Errorf("restic backup (%s): %s", strings.Join(all, " "), normalizeError(msg))
	}
	if eventErr != "" {
		return result, errors.New(eventErr)
	}
	return result, nil
}

// Restore restores a snapshot to targetDir. When paths is non-empty, each
// path is passed as its own --include flag.
func (s *Service) Restore(ctx context.Context, repo Repository, snapshotID, targetDir string, paths []string) error {
	if strings.TrimSpace(snapshotID) == "" {
		return errors.New("snapshot ID is required")
	}
	if strings.TrimSpace(targetDir) == "" {
		return errors.New("restore target is required")
	}
	args := []string{"restore", snapshotID, "--target", targetDir}
	for _, p := range paths {
		if p != "" {
			args = append(args, "--include", p)
		}
	}
	_, err := s.output(ctx, repo, args...)
	return err
}

// Check verifies repository integrity, reporting restic's progress lines.
func (s *Service) Check(ctx context.Context, repo Repository, progress func(string)) error {
	prepared, err := s.prepareRepo(repo)
	if err != nil {
		return err
	}
	repo = prepared
	cmd, all := s.command(ctx, repo, "check")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := startCommand(cmd); err != nil {
		return fmt.Errorf("start restic: %w", err)
	}
	scanner := bufio.NewScanner(stderr)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var last []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		last = append(last, line)
		if len(last) > 50 {
			last = last[len(last)-50:]
		}
		if progress != nil {
			progress(line)
		}
	}
	scanErr := scanner.Err()
	if scanErr != nil {
		terminateCommand(cmd)
	}
	err = cmd.Wait()
	cleanupCommand(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanErr != nil {
		return fmt.Errorf("read restic check output: %w", scanErr)
	}
	if err != nil {
		msg := strings.Join(last, "\n")
		if msg == "" {
			msg = stdout.String()
		}
		return fmt.Errorf("restic check (%s): %s", strings.Join(all, " "), normalizeError(msg))
	}
	return nil
}

// Nodes lists the entries of a snapshot with their types and sizes.
func (s *Service) Nodes(ctx context.Context, repo Repository, snapshotID string) ([]Node, error) {
	prepared, err := s.prepareRepo(repo)
	if err != nil {
		return nil, err
	}
	repo = prepared
	cmd, _ := s.command(ctx, repo, "ls", "--json", snapshotID)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := startCommand(cmd); err != nil {
		return nil, fmt.Errorf("start restic: %w", err)
	}
	var nodes []Node
	seen := map[string]struct{}{}
	add := func(n Node) {
		if n.Path == "" {
			return
		}
		if _, ok := seen[n.Path]; ok {
			return
		}
		seen[n.Path] = struct{}{}
		nodes = append(nodes, n)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var scanErr error
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var node Node
		if err := json.Unmarshal(line, &node); err != nil {
			if scanErr == nil {
				scanErr = fmt.Errorf("decode restic ls line %q: %w", line, err)
				terminateCommand(cmd)
			}
			break
		}
		if len(node.Nodes) > 0 {
			for _, n := range node.Nodes {
				add(n)
			}
		} else {
			add(node)
		}
	}
	if scanErr == nil {
		scanErr = scanner.Err()
		if scanErr != nil {
			terminateCommand(cmd)
		}
	}
	waitErr := cmd.Wait()
	cleanupCommand(cmd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if scanErr != nil {
		return nil, fmt.Errorf("read restic ls: %w", scanErr)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("restic ls: %s", normalizeError(stderr.String()))
	}
	return nodes, nil
}

// ListContents lists the paths in a snapshot.
func (s *Service) ListContents(ctx context.Context, repo Repository, snapshotID string) ([]string, error) {
	nodes, err := s.Nodes(ctx, repo, snapshotID)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(nodes))
	for i, n := range nodes {
		paths[i] = n.Path
	}
	return paths, nil
}

// Dump writes the contents of a file in a snapshot to w.
func (s *Service) Dump(ctx context.Context, repo Repository, snapshotID, path string, w io.Writer) error {
	if strings.TrimSpace(snapshotID) == "" {
		return errors.New("snapshot ID is required")
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("path is required")
	}
	prepared, err := s.prepareRepo(repo)
	if err != nil {
		return err
	}
	repo = prepared
	cmd, all := s.command(ctx, repo, "dump", snapshotID, path)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = w, &stderr
	if err := runCommand(cmd); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("restic %s: %s", strings.Join(all, " "), normalizeError(stderr.String()))
	}
	return nil
}

// sftpSSHOptions is passed to restic as -o sftp.args=... and becomes the
// option list of the ssh restic runs for sftp: locations. Nothing here may
// ever block on user input, and nothing may depend on remembered host keys:
// the host machine is personal, its address may change, and a scheduled run
// has nobody to answer a prompt.
var sftpSSHOptions = strings.Join([]string{
	"-oBatchMode=yes",                      // no password, passphrase or host-key prompts
	"-oStrictHostKeyChecking=no",           // accept unknown and changed host keys
	"-oUserKnownHostsFile=" + os.DevNull,   // never read or write known_hosts
	"-oGlobalKnownHostsFile=" + os.DevNull, // ignore system known_hosts too
	"-oLogLevel=ERROR",                     // silence "Permanently added ..." noise on stderr
	"-oConnectTimeout=10",                  // fail fast when the host is unreachable
	"-oConnectionAttempts=1",
	"-oServerAliveInterval=30", // spot a dead connection within ~90s
	"-oServerAliveCountMax=3",  // instead of stalling mid-transfer
}, " ")

// strictSFTPSSHOptions keeps the headless-safe BatchMode/timeouts but lets ssh
// verify host keys against the user's known_hosts instead of disabling the
// check.
var strictSFTPSSHOptions = strings.Join([]string{
	"-oBatchMode=yes",
	"-oStrictHostKeyChecking=yes",
	"-oLogLevel=ERROR",
	"-oConnectTimeout=10",
	"-oConnectionAttempts=1",
	"-oServerAliveInterval=30",
	"-oServerAliveCountMax=3",
}, " ")

// buildCmdArgs returns the environment and global flags for a repository.
// Passwords never appear in argv.
func buildCmdArgs(repo Repository, cacheDir string, parent []string) (env, global []string) {
	return buildCmdArgsWithSFTP(repo, cacheDir, parent, false)
}

func buildCmdArgsWithSFTP(repo Repository, cacheDir string, parent []string, strictSFTP bool) (env, global []string) {
	creds, err := ParseRESTCredentials(repo.Location)
	if err != nil {
		// Not a rest: location, or one without embedded credentials: pass it
		// through untouched. A malformed rest URL that still carries embedded
		// credentials is redacted so its password never reaches restic or an
		// error message.
		location := repo.Location
		if hasPrefixFold(location, "rest:") && HasEmbeddedCredentials(location) {
			location = redactUserInfo(location)
		}
		creds = Credentials{RepoUrl: location}
	}
	env = append([]string(nil), parent...)
	env = setEnv(env, "RESTIC_REPOSITORY", creds.RepoUrl)
	env = setEnv(env, "RESTIC_PASSWORD", repo.Password)
	if cacheDir != "" && envValue(env, "RESTIC_CACHE_DIR") == "" {
		env = setEnv(env, "RESTIC_CACHE_DIR", cacheDir)
	}

	switch BackendOf(repo.Location) {
	case BackendREST:
		user := repo.RESTUsername
		if user == "" {
			user = creds.Username
		}
		if user != "" {
			env = setEnv(env, "RESTIC_REST_USERNAME", user)
		}
		pass := repo.RESTPassword
		if pass == "" {
			pass = creds.Password
		}
		if pass != "" {
			env = setEnv(env, "RESTIC_REST_PASSWORD", pass)
		}
		if repo.CACertPath != "" {
			global = append(global, "--cacert", repo.CACertPath)
		}
	case BackendSFTP:
		// Scheduled runs must never block on a prompt or hang on a dead
		// connection. Both ends are the user's own machines, so this app
		// deliberately has no host-key management at all: ssh accepts any
		// host key without consulting or writing known_hosts.
		//
		// restic rejects sftp.args together with sftp.command, so leave a
		// user-supplied RESTIC_SFTP_COMMAND alone.
		if envValue(env, "RESTIC_SFTP_COMMAND") == "" {
			options := sftpSSHOptions
			if strictSFTP {
				options = strictSFTPSSHOptions
			}
			global = append(global, "-o", "sftp.args="+options)
		}
	}
	return env, global
}

func envValue(env []string, key string) string {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func setEnv(env []string, key, value string) []string {
	for i, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, key) {
			env[i] = key + "=" + value
			return env
		}
	}
	return append(env, key+"="+value)
}

func (s *Service) command(ctx context.Context, repo Repository, args ...string) (*exec.Cmd, []string) {
	env, global := buildCmdArgsWithSFTP(repo, s.cacheDirValue(), s.parentEnv(), s.strictSFTPHostKeys())
	all := make([]string, 0, len(global)+len(args))
	all = append(all, global...)
	all = append(all, args...)
	cmd := exec.CommandContext(ctx, s.binary(), all...)
	cmd.Env = env
	configureProcess(cmd)
	return cmd, all
}

// output runs restic and returns stdout.
func (s *Service) output(ctx context.Context, repo Repository, args ...string) ([]byte, error) {
	prepared, err := s.prepareRepo(repo)
	if err != nil {
		return nil, err
	}
	repo = prepared
	cmd, all := s.command(ctx, repo, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runCommand(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("restic %s: %s", strings.Join(all, " "), normalizeError(stderr.String()))
	}
	return stdout.Bytes(), nil
}
