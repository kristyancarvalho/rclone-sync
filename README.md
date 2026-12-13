# rclone-sync

`rclone-sync` watches `~/Documentos` and mirrors its contents to `gdrive:Documentos-Arch` on Google Drive. It uses the installed rclone executable for transfers and a small Go program for filesystem monitoring.

The sync is one-way. Files removed from `~/Documentos` are removed from the remote destination. Use `make dry-run` to preview a sync before applying it.

## Requirements

- Linux with systemd user services
- Go 1.27.5
- rclone installed and configured with a `gdrive` remote
- A Google Drive folder available as `gdrive:Documentos-Arch`

Configure the remote with `rclone config` before running the sync. The Makefile uses `rclone` from `PATH` by default.

## Commands

```sh
make build
make dry-run
make sync
make run
```

`make run` performs an initial sync, then monitors the source directory. Changes are grouped for two seconds before a sync starts. Transient rclone failures are retried with increasing delays up to one minute.

To install and manage the user service:

```sh
make service-install
make service-start
make service-status
make service-logs
make service-stop
make service-uninstall
```

The service is enabled to start with the user's systemd session. It does not require root privileges and does not stay active after logout unless user lingering is enabled separately.

## Configuration

Override Makefile variables when invoking a target:

```sh
make sync SOURCE="$HOME/Documentos" REMOTE="gdrive:Documentos-Arch" RCLONE="/usr/bin/rclone"
```

Available variables are `SOURCE`, `REMOTE`, `RCLONE`, and `DEBOUNCE`. The defaults are `$HOME/Documentos`, `gdrive:Documentos-Arch`, `rclone`, and `2s`. These values are written into the systemd unit when `make service-install` runs.

The monitor watches directories recursively, including newly created directories. Symbolic links are not copied by rclone's default sync behavior.
