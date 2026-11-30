GO ?= go

.PHONY: build test check bench
build:
	$(GO) build -trimpath -ldflags="-s -w" -o bin/harness ./cmd/harness

test:
	$(GO) test ./...

check:
	$(GO) vet ./...
	$(GO) test -race ./...

bench:
	$(GO) test ./internal/session -run '^$$' -bench . -benchmem
