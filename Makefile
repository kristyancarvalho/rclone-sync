SHELL := /bin/sh

SOURCE ?= $(HOME)/Documentos
REMOTE ?= gdrive:Documentos-Arch
RCLONE ?= rclone
DEBOUNCE ?= 2s
INTERVAL ?= 30s
RESYNC ?=
FORCE ?=
SYNC_FLAGS = $(if $(RESYNC),--resync) $(if $(FORCE),--force)
STATE_DIR ?= $(if $(XDG_STATE_HOME),$(XDG_STATE_HOME)/rclone-sync,$(HOME)/.local/state/rclone-sync)
BIN_DIR ?= $(HOME)/.local/bin
SYSTEMD_USER_DIR ?= $(HOME)/.config/systemd/user

APP := rclone-sync
BUILD_DIR := bin
BUILD_BIN := $(BUILD_DIR)/$(APP)
INSTALL_BIN := $(BIN_DIR)/$(APP)
SERVICE_FILE := $(SYSTEMD_USER_DIR)/$(APP).service

.DEFAULT_GOAL := help

.PHONY: help build format-check vet test check sync dry-run run service-install service-start service-stop service-status service-logs service-uninstall clean

help:
	@printf '%s\n' 'Available targets:' '  build              Build the lightweight binary' '  format-check       Check Go formatting' '  vet                Run go vet' '  test               Run Go tests' '  check              Run formatting, vet, tests, and build' '  sync               Run a two-way sync' '  dry-run            Preview a two-way sync' '  run                Sync once, then monitor changes' '  service-install    Install and enable the user service' '  service-start      Start the user service' '  service-stop       Stop the user service' '  service-status     Show the user service status' '  service-logs       Follow the user service logs' '  service-uninstall  Stop and remove the user service'

build:
	@mkdir -p "$(BUILD_DIR)"
	@CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$(BUILD_BIN)" ./cmd/rclone-sync

format-check:
	@unformatted="$$(gofmt -l $$(find . -name '*.go' -not -path './.git/*'))"; \
	  if [ -n "$$unformatted" ]; then printf '%s\n' "$$unformatted"; exit 1; fi

vet:
	@go vet ./...

test:
	@go test ./...

check: format-check vet test build

sync: build
	@"./$(BUILD_BIN)" sync $(SYNC_FLAGS) --source "$(SOURCE)" --remote "$(REMOTE)" --rclone "$(RCLONE)" --state-dir "$(STATE_DIR)"

dry-run: build
	@"./$(BUILD_BIN)" sync --dry-run $(SYNC_FLAGS) --source "$(SOURCE)" --remote "$(REMOTE)" --rclone "$(RCLONE)" --state-dir "$(STATE_DIR)"

run: build
	@"./$(BUILD_BIN)" watch --source "$(SOURCE)" --remote "$(REMOTE)" --rclone "$(RCLONE)" --debounce "$(DEBOUNCE)" --interval "$(INTERVAL)" --state-dir "$(STATE_DIR)"

service-install: build
	@command -v systemctl >/dev/null 2>&1 || { printf '%s\n' 'systemctl is required' >&2; exit 1; }
	@command -v "$(RCLONE)" >/dev/null 2>&1 || { printf '%s\n' 'rclone is required and must be available on PATH' >&2; exit 1; }
	@mkdir -p "$(BIN_DIR)" "$(SYSTEMD_USER_DIR)"
	@install -m 755 "$(BUILD_BIN)" "$(INSTALL_BIN)"
	@rclone_path="$$(command -v "$(RCLONE)")"; \
	  "$(INSTALL_BIN)" service-unit --binary "$(INSTALL_BIN)" --source "$(SOURCE)" --remote "$(REMOTE)" --rclone "$$rclone_path" --debounce "$(DEBOUNCE)" --interval "$(INTERVAL)" --state-dir "$(STATE_DIR)" > "$(SERVICE_FILE).tmp"
	@mv "$(SERVICE_FILE).tmp" "$(SERVICE_FILE)"
	@systemctl --user daemon-reload
	@systemctl --user enable $(APP).service

service-start:
	@systemctl --user start $(APP).service

service-stop:
	@systemctl --user stop $(APP).service

service-status:
	@systemctl --user status $(APP).service

service-logs:
	@journalctl --user -u $(APP).service -f

service-uninstall:
	@systemctl --user disable --now $(APP).service 2>/dev/null || true
	@rm -f "$(SERVICE_FILE)" "$(SERVICE_FILE).tmp" "$(INSTALL_BIN)"
	@systemctl --user daemon-reload

clean:
	@rm -rf "$(BUILD_DIR)"
