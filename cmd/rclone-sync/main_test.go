package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

func TestBisyncArgs(t *testing.T) {
	cfg := config{source: "/home/user/Documentos", remote: "gdrive:Documentos-Arch", stateDir: "/state"}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	normal := strings.Join(bisyncArgs(cfg, false, false, now), " ")
	for _, want := range []string{"bisync " + cfg.source + " " + cfg.remote, "--backup-dir1 /state/backups/20260102-030405.000", "--drive-skip-gdocs", "--conflict-resolve newer"} {
		if !strings.Contains(normal, want) {
			t.Errorf("bisyncArgs() = %q, missing %q", normal, want)
		}
	}
	for _, unwanted := range []string{"--resync", "--force", "--dry-run"} {
		if strings.Contains(normal, unwanted) {
			t.Errorf("bisyncArgs() = %q, unexpected %q", normal, unwanted)
		}
	}
	cfg.force = true
	full := strings.Join(bisyncArgs(cfg, true, true, now), " ")
	for _, want := range []string{"--resync-mode newer", "--force", "--dry-run"} {
		if !strings.Contains(full, want) {
			t.Errorf("bisyncArgs() = %q, missing %q", full, want)
		}
	}
}

type pair struct {
	t      *testing.T
	cfg    config
	local  string
	remote string
}

func newPair(t *testing.T) pair {
	t.Helper()
	rclone, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	root := t.TempDir()
	t.Setenv("RCLONE_CONFIG", filepath.Join(root, "rclone.conf"))
	local := filepath.Join(root, "local")
	remote := filepath.Join(root, "remote")
	for _, dir := range []string{local, remote} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config{source: local, remote: ":local:" + remote, rclone: rclone, stateDir: filepath.Join(root, "state")}
	return pair{t: t, cfg: cfg, local: local, remote: remote}
}

func (p pair) write(root, name, content string) {
	p.t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p pair) remove(root, name string) {
	p.t.Helper()
	if err := os.Remove(filepath.Join(root, name)); err != nil {
		p.t.Fatal(err)
	}
}

func (p pair) sync() {
	p.t.Helper()
	if err := syncOnce(context.Background(), p.cfg, false); err != nil {
		p.t.Fatal(err)
	}
}

func (p pair) expect(name, content string) {
	p.t.Helper()
	for _, root := range []string{p.local, p.remote} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if content == "" {
			if !errors.Is(err, os.ErrNotExist) {
				p.t.Errorf("%s still exists in %s", name, filepath.Base(root))
			}
			continue
		}
		if string(data) != content {
			p.t.Errorf("%s in %s = %q (%v), want %q", name, filepath.Base(root), data, err, content)
		}
	}
}

func TestBisyncPropagatesChangesFromBothSides(t *testing.T) {
	p := newPair(t)
	p.write(p.local, "local.txt", "local")
	p.write(p.remote, "remote.txt", "remote")
	p.write(p.local, "keep/a.txt", "a")
	p.write(p.local, "keep/b.txt", "b")
	p.sync()
	p.expect("local.txt", "local")
	p.expect("remote.txt", "remote")

	p.write(p.local, "new-local.txt", "one")
	p.write(p.remote, "folder/new-remote.txt", "two")
	p.sync()
	p.expect("new-local.txt", "one")
	p.expect("folder/new-remote.txt", "two")

	p.write(p.local, "local.txt", "edited locally")
	p.write(p.remote, "remote.txt", "edited remotely")
	p.sync()
	p.expect("local.txt", "edited locally")
	p.expect("remote.txt", "edited remotely")

	p.remove(p.local, "new-local.txt")
	p.remove(p.remote, "folder/new-remote.txt")
	p.sync()
	p.expect("new-local.txt", "")
	p.expect("folder/new-remote.txt", "")
	p.sync()
	p.expect("keep/a.txt", "a")

	backups, err := filepath.Glob(filepath.Join(p.cfg.stateDir, "backups", "*", "folder", "new-remote.txt"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups of the remotely deleted file = %v (%v), want one", backups, err)
	}
}

func TestBisyncKeepsBothVersionsOfAConflict(t *testing.T) {
	p := newPair(t)
	p.write(p.local, "notes.txt", "base")
	p.write(p.local, "other.txt", "other")
	p.sync()
	p.write(p.local, "notes.txt", "local version")
	p.write(p.remote, "notes.txt", "remote version, newer")
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(p.remote, "notes.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	p.sync()
	p.expect("notes.txt", "remote version, newer")
	p.expect("notes.txt.conflict1", "local version")
}

func TestBisyncRefusesMassDeletionUnlessForced(t *testing.T) {
	p := newPair(t)
	for _, name := range []string{"a", "b", "c", "d"} {
		p.write(p.local, name, name)
	}
	p.sync()
	for _, name := range []string{"a", "b", "c"} {
		p.remove(p.local, name)
	}
	if err := syncOnce(context.Background(), p.cfg, false); err == nil {
		t.Fatal("expected the safety check to refuse the deletion")
	}
	p.cfg.force = true
	p.sync()
	p.expect("a", "")
	p.expect("d", "d")
}

func TestBisyncHandlesTheOnlyFile(t *testing.T) {
	p := newPair(t)
	p.sync()
	p.write(p.remote, "only.txt", "first")
	p.sync()
	p.expect("only.txt", "first")
	p.write(p.local, "only.txt", "every file changed")
	p.sync()
	p.expect("only.txt", "every file changed")
	p.remove(p.local, "only.txt")
	p.sync()
	p.expect("only.txt", "")
}

func TestBisyncRefusesAnEmptiedSource(t *testing.T) {
	p := newPair(t)
	p.write(p.local, "a.txt", "a")
	p.sync()
	p.remove(p.local, "a.txt")
	p.remove(p.local, markerName)
	if err := syncOnce(context.Background(), p.cfg, false); err == nil {
		t.Fatal("expected an emptied source to be refused")
	}
	if _, err := os.Stat(filepath.Join(p.remote, "a.txt")); err != nil {
		t.Fatalf("remote file was lost: %v", err)
	}
}

func TestLocalHasFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty-subdirectory"), 0o755); err != nil {
		t.Fatal(err)
	}
	hasFiles, err := localHasFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasFiles {
		t.Fatal("empty directory tree reported files")
	}
	if err := os.WriteFile(filepath.Join(root, "empty-subdirectory", "sheet.xlsx"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	hasFiles, err = localHasFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasFiles {
		t.Fatal("nested editable file was not detected")
	}
}

func TestSyncStateIsPerPair(t *testing.T) {
	cfg := config{source: "/tmp/source", remote: "gdrive:archive", stateDir: t.TempDir()}
	if err := writeSyncState(cfg, stateBisync); err != nil {
		t.Fatal(err)
	}
	got, err := readSyncState(cfg)
	if err != nil || got != stateBisync {
		t.Fatalf("readSyncState() = %q, %v", got, err)
	}
	cfg.remote = "gdrive:other"
	got, err = readSyncState(cfg)
	if err != nil || got != "" {
		t.Fatalf("unrelated pair has state %q, %v", got, err)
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
