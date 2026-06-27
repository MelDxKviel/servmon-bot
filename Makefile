BINARY      := servmon
PKG         := ./cmd/servmon
DIST        := dist
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
GOFLAGS     := -trimpath

.PHONY: all build run test vet lint fmt tidy clean cross

all: vet test build

## build: compile a binary for the current platform
build:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(BINARY) $(PKG)

## run: build and run locally (loads .env if present)
run:
	go run $(PKG)

## test: run unit tests
test:
	go test ./...

## vet: run go vet
vet:
	go vet ./...

## lint: run golangci-lint (must be installed)
lint:
	golangci-lint run ./...

## fmt: format the code
fmt:
	go fmt ./...

## tidy: tidy go.mod/go.sum
tidy:
	go mod tidy

## cross: build static binaries for linux amd64 + arm64
cross:
	mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-amd64 $(PKG)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-arm64 $(PKG)

## clean: remove build artifacts
clean:
	rm -rf $(BINARY) $(DIST)
