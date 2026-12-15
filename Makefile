BINARY := ncmpv
PREFIX ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/shawnfeng0/ncmpv/internal/config.Version=$(VERSION)

.PHONY: build install test vet clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) .

install: build
	install -Dm755 $(BINARY) $(PREFIX)/bin/$(BINARY)

test:
	go test -race ./...

vet:
	go vet ./...

clean:
	rm -f $(BINARY)
	rm -rf dist
