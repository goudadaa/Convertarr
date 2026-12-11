.PHONY: all web build build-linux build-windows test vet clean

CGO_ENABLED ?= 0
export CGO_ENABLED
VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "")
LDFLAGS := -s -w -X convertarr/internal/version.Version=$(VERSION) -X convertarr/internal/version.Commit=$(COMMIT)

all: build

web:
	cd web && npm ci && npm run build

build-linux:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/controller-linux-amd64 ./cmd/controller
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/node-linux-amd64 ./cmd/node

build-windows:
	mkdir -p dist
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/controller-windows-amd64.exe ./cmd/controller
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS) -H=windowsgui" -o dist/node-windows-amd64.exe ./cmd/node

build: web build-linux build-windows

test:
	go test -v ./...

vet:
	GOOS=windows GOARCH=amd64 go vet ./...
	GOOS=linux GOARCH=amd64 go vet ./...

clean:
	rm -rf dist web/dist
