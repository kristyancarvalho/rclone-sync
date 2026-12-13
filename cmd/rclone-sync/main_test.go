package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestParseSyncFlags(t *testing.T) {
	cfg, dryRun, err := parseSyncFlags([]string{
		"--dry-run",
		"--source", "/tmp/source folder",
		"--remote", "gdrive:archive",
		"--rclone", "/usr/bin/rclone",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !dryRun {
		t.Fatal("expected dry-run to be enabled")
	}
	if cfg.source != "/tmp/source folder" || cfg.remote != "gdrive:archive" || cfg.rclone != "/usr/bin/rclone" {
		t.Fatalf("unexpected configuration: %+v", cfg)
	}
}

func TestParseWatchFlagsRejectsInvalidDebounce(t *testing.T) {
	for _, value := range []string{"0s", "-1s"} {
		t.Run(value, func(t *testing.T) {
			_, err := parseWatchFlags([]string{"--debounce", value})
			if err == nil {
				t.Fatal("expected invalid debounce to fail")
			}
		})
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := expandHome("~/Documents/archive")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "Documents", "archive")
	if got != want {
		t.Fatalf("expandHome() = %q, want %q", got, want)
	}
}

func TestSyncArgs(t *testing.T) {
	cfg := config{source: "/home/user/Documentos", remote: "gdrive:Documentos-Arch"}
	standard := []string{"sync", "--log-level", "INFO", "--create-empty-src-dirs", cfg.source, cfg.remote}
	if got := syncArgs(cfg, false); !reflect.DeepEqual(got, standard) {
		t.Fatalf("syncArgs() = %#v, want %#v", got, standard)
	}
	dryRun := []string{"sync", "--log-level", "INFO", "--create-empty-src-dirs", "--dry-run", cfg.source, cfg.remote}
	if got := syncArgs(cfg, true); !reflect.DeepEqual(got, dryRun) {
		t.Fatalf("syncArgs(dry-run) = %#v, want %#v", got, dryRun)
	}
}

func TestAddTreeWatchesNestedDirectories(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "one", "two")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	if err := addTree(watcher, root); err != nil {
		t.Fatal(err)
	}
	got := watcher.WatchList()
	want := []string{root, filepath.Join(root, "one"), nested}
	if len(got) != len(want) {
		t.Fatalf("watch list = %#v, want %#v", got, want)
	}
	for _, path := range want {
		if !contains(got, path) {
			t.Errorf("watch list %#v does not contain %q", got, path)
		}
	}
}

func TestQuoteSystemd(t *testing.T) {
	values := []string{"/tmp/a b", `a"b`, "100%", "line\nbreak"}
	want := `"/tmp/a b" "a\"b" "100%%" "line\nbreak"`
	if got := quoteSystemd(values); got != want {
		t.Fatalf("quoteSystemd() = %q, want %q", got, want)
	}
}

func TestPrepareRejectsInvalidRemote(t *testing.T) {
	cfg := config{source: t.TempDir(), remote: "invalid", rclone: "/missing/rclone", debounce: 2 * time.Second}
	err := prepare(&cfg, false)
	if err == nil || !strings.Contains(err.Error(), "remote") {
		t.Fatalf("prepare() error = %v, want remote validation error", err)
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
