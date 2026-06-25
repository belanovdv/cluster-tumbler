VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo dev)
COMMIT     := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG        := cluster-tumbler/internal/version

LDFLAGS := -X $(PKG).Version=$(VERSION) \
            -X $(PKG).Commit=$(COMMIT) \
            -X $(PKG).BuildTime=$(BUILD_TIME)

BUILD_FLAGS := -trimpath -ldflags "$(LDFLAGS)"

DIST := dist
BIN  := bin

.PHONY: build build-all run clean test

# Быстрая сборка для локальной разработки (текущая платформа, без CGO)
build:
	CGO_ENABLED=0 go build $(BUILD_FLAGS) -o $(BIN)/cluster-tumbler ./cmd

# CI-сборка: только linux/amd64, бинарник без суффиксов
build-all:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		go build $(BUILD_FLAGS) \
		-o $(DIST)/cluster-tumbler ./cmd

run:
	go run -ldflags "$(LDFLAGS)" ./cmd -config config.yaml

test:
	go test ./...

clean:
	rm -rf $(BIN) $(DIST)
