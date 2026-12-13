package main

import (
	"context"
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
	copyArgs := []string{"copy", "--log-level", "INFO", "--create-empty-src-dirs", cfg.remote, cfg.source}
	if got := transferArgs("copy", cfg.remote, cfg.source, false); !reflect.DeepEqual(got, copyArgs) {
		t.Fatalf("transferArgs(copy) = %#v, want %#v", got, copyArgs)
	}
}

func TestChooseInitialMode(t *testing.T) {
	tests := []struct {
		name           string
		localHasFiles  bool
		remoteHasFiles bool
		want           string
	}{
		{name: "empty local", remoteHasFiles: true, want: stateBootstrapPull},
		{name: "empty remote", localHasFiles: true, want: stateBootstrapPush},
		{name: "both empty", want: stateInitialSync},
		{name: "both populated", localHasFiles: true, remoteHasFiles: true, want: stateInitialSync},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := chooseInitialMode(test.localHasFiles, test.remoteHasFiles)
			if got != test.want {
				t.Fatalf("chooseInitialMode() = %q, want %q", got, test.want)
			}
		})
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

func TestSyncStatePersistsBootstrapMode(t *testing.T) {
	cfg := config{source: "/tmp/source", remote: "gdrive:archive", stateDir: t.TempDir()}
	if err := writeSyncState(cfg, stateBootstrapPull); err != nil {
		t.Fatal(err)
	}
	got, err := readSyncState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got != stateBootstrapPull {
		t.Fatalf("readSyncState() = %q, want %q", got, stateBootstrapPull)
	}
	otherPair := cfg
	otherPair.remote = "gdrive:other"
	otherState, err := readSyncState(otherPair)
	if err != nil {
		t.Fatal(err)
	}
	if otherState != "" {
		t.Fatalf("unrelated pair has state %q", otherState)
	}
}

func TestSyncOnceBootstrapsFromThePopulatedSide(t *testing.T) {
	for _, test := range []struct {
		name           string
		localHasFiles  bool
		remoteCount    string
		wantSourceSide string
	}{
		{name: "local to empty remote", localHasFiles: true, remoteCount: "0", wantSourceSide: "local"},
		{name: "remote to empty local", remoteCount: "1", wantSourceSide: "remote"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			if err := os.MkdirAll(source, 0o755); err != nil {
				t.Fatal(err)
			}
			if test.localHasFiles {
				if err := os.WriteFile(filepath.Join(source, "notes.txt"), []byte("data"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			stub, logPath := writeRcloneStub(t)
			t.Setenv("RCLONE_TEST_LOG", logPath)
			t.Setenv("RCLONE_TEST_COUNT", test.remoteCount)
			cfg := config{source: source, remote: "gdrive:archive", rclone: stub, stateDir: filepath.Join(root, "state")}
			if err := syncOnce(context.Background(), cfg, false); err != nil {
				t.Fatal(err)
			}
			commands, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			wantTransfer := "copy --log-level INFO --create-empty-src-dirs " + source + " " + cfg.remote
			if test.wantSourceSide == "remote" {
				wantTransfer = "copy --log-level INFO --create-empty-src-dirs " + cfg.remote + " " + source
			}
			if !strings.Contains(string(commands), wantTransfer) {
				t.Fatalf("rclone commands %q do not contain %q", commands, wantTransfer)
			}
			state, err := readSyncState(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if state != stateInitialized {
				t.Fatalf("state = %q, want %q", state, stateInitialized)
			}
		})
	}
}

func TestSyncOnceResumesInterruptedBootstrapDirection(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	stub, logPath := writeRcloneStub(t)
	t.Setenv("RCLONE_TEST_LOG", logPath)
	t.Setenv("RCLONE_TEST_COUNT", "1")
	markerPath := filepath.Join(root, "fail-once")
	t.Setenv("RCLONE_TEST_FAIL_MARKER", markerPath)
	t.Setenv("RCLONE_TEST_FAIL_COPY_ONCE", "1")
	cfg := config{source: source, remote: "gdrive:archive", rclone: stub, stateDir: filepath.Join(root, "state")}
	if err := syncOnce(context.Background(), cfg, false); err == nil {
		t.Fatal("expected first copy attempt to fail")
	}
	state, err := readSyncState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if state != stateBootstrapPull {
		t.Fatalf("pending state = %q, want %q", state, stateBootstrapPull)
	}
	if err := syncOnce(context.Background(), cfg, false); err != nil {
		t.Fatal(err)
	}
	state, err = readSyncState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if state != stateInitialized {
		t.Fatalf("final state = %q, want %q", state, stateInitialized)
	}
	commands, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(commands), "size --json") != 1 || strings.Count(string(commands), "copy --log-level") != 2 {
		t.Fatalf("unexpected retry commands: %q", commands)
	}
}

func writeRcloneStub(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "rclone")
	logPath := filepath.Join(root, "commands.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$RCLONE_TEST_LOG\"\ncase \"$1\" in\nsize) printf '{\\\"count\\\":%s,\\\"bytes\\\":0}\\n' \"$RCLONE_TEST_COUNT\" ;;\ncopy) if [ \"${RCLONE_TEST_FAIL_COPY_ONCE:-0}\" = 1 ] && [ ! -e \"$RCLONE_TEST_FAIL_MARKER\" ]; then : > \"$RCLONE_TEST_FAIL_MARKER\"; exit 23; fi ;;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, logPath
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
