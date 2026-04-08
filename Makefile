BIN     ?= pomo
PREFIX  ?= $(HOME)/.local
BINDIR  ?= $(PREFIX)/bin
UNITDIR ?= $(HOME)/.config/systemd/user

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X github.com/wakeupfern/pomo/internal/version.Version=$(VERSION) \
           -X github.com/wakeupfern/pomo/internal/version.Commit=$(COMMIT)

.PHONY: build install uninstall service enable clean vet

build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/pomo

install: build
	install -Dm755 $(BIN) $(BINDIR)/$(BIN)

uninstall:
	rm -f $(BINDIR)/$(BIN)

service:
	install -Dm644 contrib/systemd/pomo.service $(UNITDIR)/pomo.service
	systemctl --user daemon-reload

enable: service
	systemctl --user enable --now pomo.service

disable:
	systemctl --user disable --now pomo.service || true

vet:
	go vet ./...

clean:
	rm -f $(BIN)
