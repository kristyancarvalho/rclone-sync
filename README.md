<div align="center">
  <h1>rclone-sync</h1>
  <p>Watch a local folder and mirror it to Google Drive with rclone.</p>
  <p>
    <a href="https://github.com/kristyancarvalho/rclone-sync/actions/workflows/ci.yml"><img src="https://github.com/kristyancarvalho/rclone-sync/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go" alt="Go 1.27.5"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="MIT License"></a>
  </p>
</div>

`rclone-sync` is a small Linux program that monitors `~/Documentos` and synchronizes it to `gdrive:Documentos-Arch`. It uses rclone for Google Drive access and a Go filesystem watcher for change detection.

The sync is one-way. Items deleted from the local source are removed from the remote destination. Run `make dry-run` first to preview the planned changes.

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
mkdir -p "$HOME/Documentos"
make dry-run
make sync
make service-install
make service-start
```

Configure an rclone remote named `gdrive` before running these commands. Review the dry-run output because sync also removes remote-only items.

## Commands

| Command | Description |
| --- | --- |
| `make build` | Build the stripped, CGO-free binary in `bin/`. |
| `make dry-run` | Preview changes without modifying Google Drive. |
| `make sync` | Run one sync immediately. |
| `make run` | Sync once, then watch for changes in the foreground. |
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

`SOURCE`, `REMOTE`, `RCLONE`, and `DEBOUNCE` default to `$HOME/Documentos`, `gdrive:Documentos-Arch`, `rclone`, and `2s`. Re-run `make service-install` to update the values stored in the service unit.

## Behavior

The monitor performs an initial sync, recursively watches existing and new directories, and groups file changes for two seconds. Failed rclone operations are retried with increasing delays up to one minute. Symbolic links are not copied by rclone's default sync behavior.

The systemd user service starts with the user's systemd session and does not require root privileges. It does not stay active after logout unless user lingering is enabled separately.

## CI

GitHub Actions runs `make check` on pushes and pull requests.
