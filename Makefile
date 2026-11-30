PREFIX ?= $(HOME)/.local
GO ?= go
# A static binary: one linked against /nix/store's glibc stops starting after nix garbage collection,
# because Nix does not know that a copy outside the store still needs it.
STATIC = CGO_ENABLED=0

.PHONY: build install uninstall check flake-check vendor-patch

build:           ## build the Go binary into bin/vmgen (uses nix-shell -p go when Go is not in PATH)
	@if command -v $(GO) >/dev/null 2>&1; then \
	  $(GO) vet ./... && $(STATIC) $(GO) build -o bin/vmgen ./cmd/vmgen; \
	elif command -v nix-shell >/dev/null 2>&1; then \
	  echo "vmgen: Go is not in PATH, using nix-shell -p go"; \
	  nix-shell -p go --run 'go vet ./... && $(STATIC) go build -o bin/vmgen ./cmd/vmgen'; \
	else \
	  echo "vmgen: Go is not installed; install it or run: nix-shell -p go --run 'make build'" >&2; \
	  exit 1; \
	fi

install: build   ## install the native Go vmgen
	install -d $(PREFIX)/share/vmgen $(PREFIX)/bin
	rm -rf $(PREFIX)/share/vmgen/vmgen $(PREFIX)/share/vmgen/dotfiles-vmgen $(PREFIX)/share/vmgen/archive
	install -m 755 bin/vmgen $(PREFIX)/share/vmgen/vmgen
	cp -rL dotfiles-vmgen $(PREFIX)/share/vmgen/
	ln -sf $(PREFIX)/share/vmgen/vmgen $(PREFIX)/bin/vmgen
	rm -f $(PREFIX)/bin/vmgen-go

uninstall:
	rm -rf $(PREFIX)/share/vmgen $(PREFIX)/bin/vmgen

check:           ## vet and test
	$(GO) vet ./... && $(GO) test ./...

flake-check:     ## nix flake check
	nix flake check path:.

# re-vendor the terminal UI libraries (needs network and a tuideps-style go.mod), then re-apply our patches
vendor-patch:
	printf 'package tea\n\n// vmgen patch: see vendor/PATCHES.md\n' > vendor/github.com/charmbracelet/bubbletea/tea_init.go
