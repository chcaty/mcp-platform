GO ?= go
BINARY := dist/manager
# -s -w drops the symbol table and DWARF data. The release image is distroless
# and only runs the binary, so the ~30% smaller file is paid on every pull; use
# `make build-debug` when a stack trace needs symbols.
LDFLAGS := -s -w
CONSOLE_DIR := ../console
WEBAPP_DIR := internal/server/webapp

.PHONY: build build-debug clean test vet check console console-clean

# Build the Manager binary. The Console bundle is whatever is currently in
# $(WEBAPP_DIR); run `make console` first for a full build.
build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/manager

# The same build with symbols kept, for a stack trace that names functions.
build-debug:
	CGO_ENABLED=0 $(GO) build -o $(BINARY) ./cmd/manager

# Copy the built Console SPA into the embed directory so the Manager serves the
# frontend from its own binary. Requires `npm run console:build` at repo root first.
console:
	@test -f $(CONSOLE_DIR)/dist/index.html || { \
		echo "console bundle missing; run: npm run console:build (at repo root)" >&2; exit 1; }
	rm -rf $(WEBAPP_DIR)/assets
	cp -R $(CONSOLE_DIR)/dist/. $(WEBAPP_DIR)/
	@echo "copied console bundle into $(WEBAPP_DIR)"

# Restore the placeholder shell so a clean checkout still builds.
console-clean:
	rm -rf $(WEBAPP_DIR)/assets $(WEBAPP_DIR)/*.svg
	git checkout -- $(WEBAPP_DIR)/index.html 2>/dev/null || true

clean:
	rm -rf dist/

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

check: vet test build
