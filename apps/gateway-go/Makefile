GO ?= go
BINARY := dist/gateway
# -s -w drops the symbol table and DWARF data: the Gateway is the hot path scaled
# by an HPA, so the smaller image is paid on every scale-out. `make build-debug`
# keeps symbols for a readable stack trace.
LDFLAGS := -s -w

.PHONY: build build-debug clean test vet

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/gateway

# The same build with symbols kept, for a stack trace that names functions.
build-debug:
	CGO_ENABLED=0 $(GO) build -o $(BINARY) ./cmd/gateway

clean:
	rm -rf dist/

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

check: vet test build
