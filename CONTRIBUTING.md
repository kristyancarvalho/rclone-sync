# Contributing to rclone-sync

Thanks for your interest in contributing to rclone-sync.

## Branches

- `master`: stable releases.
- `dev`: development integration.

Create your branch from `dev` and open a pull request back to `dev`.
Only merge changes from `dev` into `master`.

## Commits

Format: `type(scope): summary`

Example: `chore(repo): add readme`

Accepted types: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`.

## Specifications

The `specs/` directory is local and is not versioned.

## Development

Use Go 1.27.5 and run `make check` before opening a pull request. Keep Go source files comment-free and write project documentation in English.
