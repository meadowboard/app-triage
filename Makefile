GO ?= go

.PHONY: all specs test e2e vet lint build

all: vet test

## specs: download specs/ at the ref pinned in SPECS_VERSION into .specs/
specs:
	./scripts/fetch-specs.sh

## test: run every test; the contract tests need `make specs` first
test:
	$(GO) test -race ./...

## e2e: run the app against a real server (needs Docker; see scripts/e2e.sh)
e2e:
	./scripts/e2e.sh

vet:
	$(GO) vet ./...

## lint: run golangci-lint, which also checks formatting
lint:
	golangci-lint run

build:
	$(GO) build -trimpath -o meadowboard-triage ./cmd/meadowboard-triage
