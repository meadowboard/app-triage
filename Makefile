GO ?= go

.PHONY: all specs test vet lint build

all: vet test

## specs: download specs/ at the ref pinned in SPECS_VERSION into .specs/
specs:
	./scripts/fetch-specs.sh

## test: run every test; the contract tests need `make specs` first
test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

## lint: run golangci-lint, which also checks formatting
lint:
	golangci-lint run

build:
	$(GO) build -trimpath -o meadowboard-triage ./cmd/meadowboard-triage
