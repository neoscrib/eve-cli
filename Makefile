BINARY ?= eve
VERSION ?= 0.1.0-dev

.PHONY: build test vet race check spec-update release package docs docs-dev clean
build:
	go build -trimpath -ldflags '-X github.com/neoscrib/eve-cli/internal/cli.Version=$(VERSION)' -o bin/$(BINARY) ./cmd/eve
test:
	go test ./...
vet:
	go vet ./...
race:
	go test -race ./...
check: test vet race
spec-update:
	go run ./scripts/update-spec
release:
	GOOS=linux GOARCH=amd64 $(MAKE) build BINARY=$(BINARY)-linux-amd64
	GOOS=darwin GOARCH=arm64 $(MAKE) build BINARY=$(BINARY)-darwin-arm64
	GOOS=windows GOARCH=amd64 $(MAKE) build BINARY=$(BINARY)-windows-amd64.exe
package:
	go run ./scripts/package-release -version "$(VERSION)"
docs:
	npm run docs:build
docs-dev:
	npm run docs:dev
clean:
	rm -rf bin
