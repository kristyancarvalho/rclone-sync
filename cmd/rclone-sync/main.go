package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	defaultRemote   = "gdrive:Documentos-Arch"
	defaultRclone   = "rclone"
	defaultDebounce = 2 * time.Second
	defaultInterval = 30 * time.Second
	initialRetry    = 2 * time.Second
	maxRetry        = time.Minute
	stateBisync     = "bisync"
	markerName      = ".rclone-sync"
	markerContent   = "Keep this file. rclone-sync uses it to synchronize safely.\n"
	criticalExit    = 7
)

type config struct {
	source   string
	remote   string
	rclone   string
	stateDir string
	debounce time.Duration
	interval time.Duration
	resync   bool
	force    bool
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected one of: sync, watch, service-unit")
	}

	switch args[0] {
	case "sync":
		cfg, dryRun, err := parseSyncFlags(args[1:])
		if err != nil {
			return err
		}
		if err := prepare(&cfg, false); err != nil {
			return err
		}
		return syncOnce(context.Background(), cfg, dryRun)
	case "watch":
		cfg, err := parseWatchFlags(args[1:])
		if err != nil {
			return err
		}
		if err := prepare(&cfg, true); err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return watch(ctx, cfg)
	case "service-unit":
		return writeServiceUnit(args[1:])
	default:
		return fmt.Errorf("unknown command %q; expected one of: sync, watch, service-unit", args[0])
	}
}

func parseSyncFlags(args []string) (config, bool, error) {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := configFlags(fs)
	dryRun := fs.Bool("dry-run", false, "show planned changes without applying them")
	fs.BoolVar(&cfg.resync, "resync", false, "merge both sides again without deleting files")
	fs.BoolVar(&cfg.force, "force", false, "apply changes that the safety checks would refuse")
	if err := fs.Parse(args); err != nil {
		return config{}, false, err
	}
	if fs.NArg() != 0 {
		return config{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return *cfg, *dryRun, nil
}

func parseWatchFlags(args []string) (config, error) {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := configFlags(fs)
	debounce := fs.Duration("debounce", defaultDebounce, "delay after filesystem changes before syncing")
	interval := fs.Duration("interval", defaultInterval, "how often to check the remote for changes")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() != 0 {
		return config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	cfg.debounce = *debounce
	if cfg.debounce <= 0 {
		return config{}, errors.New("debounce must be greater than zero")
	}
	cfg.interval = *interval
	if cfg.interval <= 0 {
		return config{}, errors.New("interval must be greater than zero")
	}
	return *cfg, nil
}

func configFlags(fs *flag.FlagSet) *config {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	cfg := &config{}
	fs.StringVar(&cfg.source, "source", filepath.Join(home, "Documentos"), "local source directory")
	fs.StringVar(&cfg.remote, "remote", defaultRemote, "rclone destination")
	fs.StringVar(&cfg.rclone, "rclone", defaultRclone, "rclone executable")
	fs.StringVar(&cfg.stateDir, "state-dir", defaultStateDir(), "directory for per-pair synchronization state")
	return cfg
}

func defaultStateDir() string {
	if stateHome := os.Getenv("XDG_STATE_HOME"); stateHome != "" {
		return filepath.Join(stateHome, "rclone-sync")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".local", "state", "rclone-sync")
	}
	return filepath.Join(home, ".local", "state", "rclone-sync")
}

func prepare(cfg *config, requireDebounce bool) error {
	source, err := expandHome(cfg.source)
	if err != nil {
		return err
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return fmt.Errorf("resolve source path: %w", err)
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return fmt.Errorf("resolve source directory: %w", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("inspect source directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source %q is not a directory", source)
	}
	if strings.TrimSpace(cfg.remote) == "" || !strings.Contains(cfg.remote, ":") {
		return fmt.Errorf("remote %q must use rclone remote:path syntax", cfg.remote)
	}
	rclone, err := exec.LookPath(cfg.rclone)
	if err != nil {
		return fmt.Errorf("find rclone executable %q: %w", cfg.rclone, err)
	}
	cfg.source = source
	cfg.rclone = rclone
	stateDir, err := expandHome(cfg.stateDir)
	if err != nil {
		return err
	}
	stateDir, err = filepath.Abs(stateDir)
	if err != nil {
		return fmt.Errorf("resolve state directory: %w", err)
	}
	cfg.stateDir = stateDir
	if relative, err := filepath.Rel(source, stateDir); err == nil && filepath.IsLocal(relative) {
		return fmt.Errorf("state directory %q must be outside the source directory", stateDir)
	}
	if requireDebounce && cfg.debounce <= 0 {
		return errors.New("debounce must be greater than zero")
	}
	return nil
}

func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
}

func syncOnce(ctx context.Context, cfg config, dryRun bool) error {
	state, err := readSyncState(cfg)
	if err != nil {
		return err
	}
	resync := cfg.resync || state != stateBisync
	if resync && !dryRun {
		if err := runRclone(ctx, cfg, "mkdir", cfg.remote); err != nil {
			return fmt.Errorf("create remote destination: %w", err)
		}
	}
	if !dryRun {
		if err := ensureMarker(cfg.source, resync); err != nil {
			return err
		}
	}
	log.Printf("starting bisync between %s and %s (resync: %t)", cfg.source, cfg.remote, resync)
	if err := runRcloneArgs(ctx, cfg, bisyncArgs(cfg, resync, dryRun, time.Now())); err != nil {
		return err
	}
	if !resync || dryRun {
		return nil
	}
	return writeSyncState(cfg, stateBisync)
}

func ensureMarker(source string, resync bool) error {
	path := filepath.Join(source, markerName)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !resync {
		hasFiles, err := localHasFiles(source)
		if err != nil {
			return fmt.Errorf("inspect local source: %w", err)
		}
		if !hasFiles {
			return nil
		}
	}
	if err := os.WriteFile(path, []byte(markerContent), 0o600); err != nil {
		return fmt.Errorf("create marker file: %w", err)
	}
	return nil
}

func runRclone(ctx context.Context, cfg config, command string, args ...string) error {
	return runRcloneArgs(ctx, cfg, append([]string{command}, args...))
}

func runRcloneArgs(ctx context.Context, cfg config, args []string) error {
	detector := &authDetector{}
	cmd := exec.CommandContext(ctx, cfg.rclone, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, detector)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 30 * time.Second
	if err := cmd.Run(); err != nil {
		if detector.expired {
			remote, _, _ := strings.Cut(cfg.remote, ":")
			return fmt.Errorf("rclone authorization expired, run \"rclone config reconnect %s:\": %w", remote, err)
		}
		if detector.refused {
			return fmt.Errorf("safety check refused the changes, review the log and run \"rclone-sync sync --force\" if they are intended: %w", err)
		}
		var exitErr *exec.ExitError
		if args[0] == "bisync" && errors.As(err, &exitErr) && exitErr.ExitCode() == criticalExit {
			return fmt.Errorf("rclone bisync aborted, review the log and run \"rclone-sync sync --resync\": %w", err)
		}
		return fmt.Errorf("rclone %s failed: %w", args[0], err)
	}
	log.Printf("rclone %s completed", args[0])
	return nil
}

type authDetector struct {
	expired bool
	refused bool
}

func (d *authDetector) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "invalid_grant") {
		d.expired = true
	}
	if strings.Contains(string(data), "Safety abort") {
		d.refused = true
	}
	return len(data), nil
}

func bisyncArgs(cfg config, resync, dryRun bool, now time.Time) []string {
	args := []string{
		"bisync", cfg.source, cfg.remote,
		"--log-level", "INFO",
		"--workdir", filepath.Join(cfg.stateDir, "bisync"),
		"--backup-dir1", filepath.Join(cfg.stateDir, "backups", now.Format("20060102-150405.000")),
		"--create-empty-src-dirs",
		"--drive-skip-gdocs",
		"--resilient",
		"--recover",
		"--max-lock", "2m",
		"--conflict-resolve", "newer",
		"--conflict-loser", "num",
	}
	if resync {
		args = append(args, "--resync-mode", "newer")
	}
	if cfg.force {
		args = append(args, "--force")
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	return args
}

func localHasFiles(root string) (bool, error) {
	hasFiles := false
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type().IsRegular() {
			hasFiles = true
			return filepath.SkipAll
		}
		return nil
	})
	return hasFiles, err
}

func readSyncState(cfg config) (string, error) {
	path := syncStatePath(cfg)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read synchronization state: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func writeSyncState(cfg config, state string) error {
	if err := os.MkdirAll(cfg.stateDir, 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	temp, err := os.CreateTemp(cfg.stateDir, ".sync-state-*")
	if err != nil {
		return fmt.Errorf("create temporary synchronization state: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := fmt.Fprintln(temp, state); err != nil {
		temp.Close()
		return fmt.Errorf("write synchronization state: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("flush synchronization state: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close synchronization state: %w", err)
	}
	if err := os.Rename(tempPath, syncStatePath(cfg)); err != nil {
		return fmt.Errorf("save synchronization state: %w", err)
	}
	return nil
}

func syncStatePath(cfg config) string {
	key := sha256.Sum256([]byte(cfg.source + "\x00" + cfg.remote))
	return filepath.Join(cfg.stateDir, hex.EncodeToString(key[:])+".state")
}

func watch(ctx context.Context, cfg config) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create filesystem watcher: %w", err)
	}
	defer watcher.Close()
	if err := addTree(watcher, cfg.source); err != nil {
		return fmt.Errorf("watch source directory: %w", err)
	}
	log.Printf("watching %s and checking %s every %s", cfg.source, cfg.remote, cfg.interval)
	poll := time.NewTicker(cfg.interval)
	defer poll.Stop()

	results := make(chan error, 1)
	var timer *time.Timer
	var timerC <-chan time.Time
	running := false
	pending := true

	startSync := func() {
		if running || !pending {
			return
		}
		pending = false
		running = true
		go func() {
			results <- syncWithRetry(ctx, cfg)
		}()
	}

	schedule := func() {
		if timer == nil {
			timer = time.NewTimer(cfg.debounce)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(cfg.debounce)
		}
		timerC = timer.C
	}

	startSync()
	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return nil
		case err := <-results:
			running = false
			if err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
			startSync()
		case event, ok := <-watcher.Events:
			if !ok {
				return errors.New("filesystem event stream closed")
			}
			if event.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
				if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
					if err := addTree(watcher, event.Name); err != nil {
						return fmt.Errorf("watch new directory %q: %w", event.Name, err)
					}
				}
			}
			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
				schedule()
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return errors.New("filesystem error stream closed")
			}
			log.Printf("filesystem watcher error: %v", err)
			if err := addTree(watcher, cfg.source); err != nil {
				return fmt.Errorf("refresh source watches: %w", err)
			}
			schedule()
		case <-poll.C:
			pending = true
			startSync()
		case <-timerC:
			timerC = nil
			pending = true
			startSync()
		}
	}
}

func syncWithRetry(ctx context.Context, cfg config) error {
	delay := initialRetry
	for {
		if err := syncOnce(ctx, cfg, false); err == nil {
			return nil
		} else {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("sync failed: %v; retrying in %s", err, delay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay < maxRetry {
			delay *= 2
			if delay > maxRetry {
				delay = maxRetry
			}
		}
	}
}

func addTree(watcher *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		if err := watcher.Add(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		return nil
	})
}

func writeServiceUnit(args []string) error {
	fs := flag.NewFlagSet("service-unit", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := configFlags(fs)
	binary := fs.String("binary", "", "installed binary path")
	debounce := fs.Duration("debounce", defaultDebounce, "delay after filesystem changes before syncing")
	interval := fs.Duration("interval", defaultInterval, "how often to check the remote for changes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *binary == "" {
		return errors.New("binary path is required")
	}
	if *debounce <= 0 {
		return errors.New("debounce must be greater than zero")
	}
	if *interval <= 0 {
		return errors.New("interval must be greater than zero")
	}
	if strings.TrimSpace(cfg.remote) == "" || !strings.Contains(cfg.remote, ":") {
		return fmt.Errorf("remote %q must use rclone remote:path syntax", cfg.remote)
	}
	if strings.TrimSpace(cfg.rclone) == "" {
		return errors.New("rclone executable is required")
	}
	values := []string{*binary, "watch", "--source", cfg.source, "--remote", cfg.remote, "--rclone", cfg.rclone, "--debounce", debounce.String(), "--interval", interval.String(), "--state-dir", cfg.stateDir}
	if _, err := io.WriteString(os.Stdout, "[Unit]\nDescription=rclone-sync\n\n[Service]\nType=simple\nExecStart="+quoteSystemd(values)+"\nRestart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n"); err != nil {
		return fmt.Errorf("write service unit: %w", err)
	}
	return nil
}

func quoteSystemd(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%", "\n", "\\n", "\r", "\\r", "\t", "\\t").Replace(value)
		quoted[i] = "\"" + escaped + "\""
	}
	return strings.Join(quoted, " ")
}
