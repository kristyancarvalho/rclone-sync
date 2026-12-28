<div align="center">
  <h1>rclone-sync</h1>
  <p>Keep a local folder and a Google Drive folder in sync with rclone.</p>
  <p>
    <a href="https://github.com/kristyancarvalho/rclone-sync/actions/workflows/ci.yml"><img src="https://github.com/kristyancarvalho/rclone-sync/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go" alt="Go 1.27.5"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="MIT License"></a>
  </p>
</div>

`rclone-sync` is a small Linux program that monitors `~/Documentos` and synchronizes it to `gdrive:Documentos-Arch`. It uses `rclone bisync` for two-way synchronization, a Go filesystem watcher for local changes, and periodic checks for Drive changes. It requires rclone 1.66 or newer.

Files created, edited, renamed, or deleted on either side are applied to the other. The first run merges both sides without deleting anything. Run `make dry-run` first to preview the planned changes.

## Contents

- [Quick start](#quick-start)
- [Setup guide](docs/setup.md)
- [Commands](#commands)
- [Configuration](#configuration)
- [Behavior](#behavior)
- [CI](#ci)

## Quick start

See the [step-by-step setup guide](docs/setup.md) for Go, rclone, Google Drive authorization, and service installation.

```sh
rclone config
rclone mkdir gdrive:Documentos-Arch
mkdir -p "$HOME/Documentos"
make dry-run
make sync
make service-install
make service-start
```

Configure an rclone remote named `gdrive` before running these commands. Review the dry-run output before applying changes.

## Commands

| Command | Description |
| --- | --- |
| `make build` | Build the stripped, CGO-free binary in `bin/`. |
| `make dry-run` | Preview changes without modifying Google Drive. |
| `make sync` | Run one sync immediately. |
| `make run` | Sync once, then keep both sides in sync in the foreground. |
| `make service-install` | Install and enable a systemd user service. |
| `make service-start` | Start the service. |
| `make service-status` | Show service status. |
| `make service-logs` | Follow service logs. |
| `make service-stop` | Stop the service. |
| `make service-uninstall` | Stop and remove the service and installed binary. |
| `make check` | Check formatting, run `go vet` and tests, and build. |

## Configuration

Override Makefile variables for a command:

```sh
make sync SOURCE="$HOME/Documentos" REMOTE="gdrive:Documentos-Arch" RCLONE="/usr/bin/rclone"
```

`SOURCE`, `REMOTE`, `RCLONE`, `DEBOUNCE`, `INTERVAL`, and `STATE_DIR` default to `$HOME/Documentos`, `gdrive:Documentos-Arch`, `rclone`, `2s`, `30s`, and `${XDG_STATE_HOME:-$HOME/.local/state}/rclone-sync`. Re-run `make service-install` to update the values stored in the service unit.

## Behavior

Local changes are synchronized two seconds after they happen. Drive changes are picked up within 30 seconds (`INTERVAL`).

- **First run:** both sides are merged. A file present on only one side is copied to the other; when both sides have the same file, the newer one wins. Nothing is deleted.
- **Conflicts:** if a file changes on both sides between two runs, the newer version keeps the name and the other is renamed with a `.conflict1` suffix.
- **Backups:** local files that a sync overwrites or deletes are kept in `STATE_DIR/backups`. Files deleted from Drive go to the Drive trash. Backups are not pruned automatically.
- **Marker file:** `.rclone-sync` is created on both sides so that deleting your last document or editing every document still synchronizes. Keep it.
- **Safety checks:** a run that would delete more than half of the files, or that finds a side completely empty, is refused. If a mass deletion is intended, run `make sync FORCE=1`.
- **Recovery:** if the log asks for a resync, run `make sync RESYNC=1`. It merges both sides again, so previously deleted files that still exist on one side come back.
- **Google Docs, Sheets, and Slides:** native Google files are ignored because they cannot round-trip without loss. Uploaded files such as `.docx`, `.xlsx`, `.pdf`, and `.odt` are synchronized.
- **Symbolic links** are not copied.

The systemd user service starts with the user's systemd session and does not require root privileges. It does not stay active after logout unless user lingering is enabled separately.

## CI

GitHub Actions runs `make check` on pushes and pull requests.
