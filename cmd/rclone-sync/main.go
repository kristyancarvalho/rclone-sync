package main

import (
	"context"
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
	initialRetry    = 2 * time.Second
	maxRetry        = time.Minute
)

type config struct {
	source   string
	remote   string
	rclone   string
	debounce time.Duration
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
	return cfg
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
	args := syncArgs(cfg, dryRun)
	log.Printf("starting sync from %s to %s", cfg.source, cfg.remote)
	cmd := exec.CommandContext(ctx, cfg.rclone, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rclone sync failed: %w", err)
	}
	log.Printf("sync completed")
	return nil
}

func syncArgs(cfg config, dryRun bool) []string {
	args := []string{"sync", "--log-level", "INFO", "--create-empty-src-dirs"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, cfg.source, cfg.remote)
	return args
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
	log.Printf("watching %s and syncing to %s", cfg.source, cfg.remote)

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
			if event.Op&fsnotify.Create != 0 {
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
	if strings.TrimSpace(cfg.remote) == "" || !strings.Contains(cfg.remote, ":") {
		return fmt.Errorf("remote %q must use rclone remote:path syntax", cfg.remote)
	}
	if strings.TrimSpace(cfg.rclone) == "" {
		return errors.New("rclone executable is required")
	}
	values := []string{*binary, "watch", "--source", cfg.source, "--remote", cfg.remote, "--rclone", cfg.rclone, "--debounce", debounce.String()}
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
