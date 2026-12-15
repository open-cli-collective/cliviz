BINARY  := cliviz
PKG     := github.com/open-cli-collective/cliviz
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -ldflags "-s -w -X $(PKG)/internal/version.Version=$(VERSION)"

.PHONY: all build test test-cover lint fmt tidy deps check install clean

all: build

build:
	go build $(LDFLAGS) -o bin/$(BINARY) ./cmd/$(BINARY)

test:
	go test -race ./...

test-cover:
	go test -race -coverprofile=coverage.out ./...

lint:
	golangci-lint run

fmt:
	golangci-lint fmt

tidy:
	go mod tidy

deps:
	go mod download

# check is the gate to run before pushing. Some files build only on one system,
# so it lints as each of them.
check:
	go mod tidy -diff
	GOOS=darwin golangci-lint run
	GOOS=linux golangci-lint run
	GOOS=windows golangci-lint run
	CLIVIZ_REQUIRE_SANDBOX=1 $(MAKE) test
	$(MAKE) build

install:
	go install $(LDFLAGS) ./cmd/$(BINARY)

clean:
	rm -rf bin dist cliviz-out coverage.out
