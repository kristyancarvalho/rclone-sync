# Setup Guide

This guide configures the local source, rclone's Google Drive remote, and the optional systemd user service.

## 1. Install prerequisites

Install Go 1.27.5 and rclone. Follow the [official rclone installation guide](https://rclone.org/install/) for your Linux distribution, then check both tools:

```sh
go version
rclone version
```

The Go version must satisfy the version in `go.mod`. The sync service uses the same rclone configuration as your user account.

## 2. Create Google Drive credentials

The rclone Google Drive guide recommends creating your own OAuth client ID. Its shared client ID is being retired during 2026, and rclone warns that it may stop working. Follow the [rclone Google Drive client ID instructions](https://rclone.org/drive/#making-your-own-client-id):

1. Create or select a project in the [Google API Console](https://console.developers.google.com/).
2. Enable the Google Drive API.
3. Configure the OAuth consent screen and add your Google account as a test user if the app is in testing mode.
4. Create an OAuth client with application type **Desktop app**.
5. Keep the client ID and secret available for the rclone setup. Do not add them to this repository.

The `drive` scope allows rclone to read, create, update, and delete Drive files. It provides full Drive access, so use the account and scope you intend to sync.

## 3. Configure the `gdrive` remote

Start the interactive setup:

```sh
rclone config
```

Choose `n` to create a remote, enter `gdrive` as its name, and select `drive` as the storage type. Enter the OAuth client ID and secret created in the previous step. Select the `drive` scope, accept browser authorization, and finish the configuration. For a personal Google Drive, answer `n` when asked whether this is a Shared Drive.

While the OAuth consent screen has the publishing status **Testing**, Google expires the authorization after 7 days and synchronization stops with `invalid_grant`. Set the status to **In production** in the Google Cloud console, then run `rclone config reconnect gdrive:`.

Check that the remote is available:

```sh
rclone listremotes
rclone lsd gdrive:
```

Create the destination folder if it does not exist yet:

```sh
rclone mkdir gdrive:Documentos-Arch
rclone lsd gdrive:
```

The `rclone config` command stores the remote and its authorization in your user configuration directory. Keep that configuration private; it contains credentials for your Drive account.

## 4. Prepare the local source and build

Create the source folder if needed, then build the binary:

```sh
mkdir -p "$HOME/Documentos"
make build
```

The build uses `CGO_ENABLED=0` and strips debug symbols. The resulting binary is `bin/rclone-sync`.

## 5. Preview and run the first sync

Preview the changes before allowing the sync to change either side:

```sh
make dry-run
```

Review the output carefully. The first run merges the local folder and the Drive folder: files present on only one side are copied to the other, the newer version of a shared file wins, and nothing is deleted. Afterwards, creations, edits, and deletions are applied in both directions. See [Behavior](../README.md#behavior) for conflicts, backups, and safety checks.

When the preview is correct, run:

```sh
make sync
```

Rclone sends deleted Drive files to the Drive trash by default. See the [rclone bisync documentation](https://rclone.org/bisync/) for details.

## 6. Run the change monitor

To run in the foreground while setting it up:

```sh
make run
```

The monitor performs an initial sync, watches the source recursively, groups changes for two seconds before syncing, and checks Drive every 30 seconds. Stop it with `Ctrl+C`.

## 7. Install the systemd user service

Install and enable the user service, then start it:

```sh
make service-install
make service-start
```

Check its state and logs:

```sh
make service-status
make service-logs
```

The service starts with your systemd user session. It does not require `sudo`; by default, it stops when your user session ends. User lingering can keep the user manager active after logout if that is desired.

To stop or remove it:

```sh
make service-stop
make service-uninstall
```

## 8. Change paths or timing

Pass Make variables to override the source, remote, rclone executable, debounce interval, Drive check interval, or state directory:

```sh
make dry-run SOURCE="$HOME/Documents" REMOTE="gdrive:Archive" RCLONE="/usr/bin/rclone"
make service-install SOURCE="$HOME/Documents" REMOTE="gdrive:Archive" RCLONE="/usr/bin/rclone" DEBOUNCE="3s" STATE_DIR="$HOME/.local/state/rclone-sync"
```

Re-run `make service-install` after changing service settings so the unit file is regenerated. The defaults are `SOURCE=$HOME/Documentos`, `REMOTE=gdrive:Documentos-Arch`, `RCLONE=rclone`, `DEBOUNCE=2s`, `INTERVAL=30s`, and `STATE_DIR=${XDG_STATE_HOME:-$HOME/.local/state}/rclone-sync`.

## Troubleshooting

- If rclone cannot find the remote, run `rclone listremotes` and confirm it prints `gdrive:`.
- If the log shows `invalid_grant`, run `rclone config reconnect gdrive:`. If it returns every week, publish the OAuth app as described in step 3.
- If the service fails, inspect it with `make service-status` and `make service-logs`.
- If no files appear in the preview, confirm that `SOURCE` exists and contains the expected files.
