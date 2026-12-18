export PATH := $(HOME)/.local/go/bin:$(PATH)

.DEFAULT_GOAL := help
COMPOSE := docker compose -f deploy/compose.dev.yaml -p cp-dev

.PHONY: help gen build microvm-image test test-builders test-docker vet lint check-layout fmt dev down clean-it

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/'

gen: ## regenerate code: protobuf (../proto), sqlc queries, OpenAPI server
	go tool buf generate ../proto --template buf.gen.yaml
	go tool sqlc generate
	go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml

build: ## build transform-cp into bin/ (the transform CLI is in ../cli)
	go build -o bin/ ./cmd/...

VM_IMAGE ?= transform-vmrunner:dev

microvm-image: ## build the Firecracker builder image ($(VM_IMAGE)); needs Docker and network access
	mkdir -p deploy/microvm/build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '-s -w' -o deploy/microvm/build/transform-vmguest ./cmd/transform-vmguest
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '-s -w' -o deploy/microvm/build/transform-vmrun ./cmd/transform-vmrun
	docker build -t $(VM_IMAGE) deploy/microvm

test: ## unit and integration tests that need no Docker
	go test ./...

test-builders: ## the builder suite on both sandboxes (the microVM one needs /dev/kvm and `make microvm-image`)
	DOCKER_TESTS=1 go test ./tests/integration/builder/ -count=1 -timeout 30m
	DOCKER_TESTS=1 FIRECRACKER_TESTS=1 BUILD_SANDBOX=firecracker go test ./tests/integration/builder/ -count=1 -timeout 30m

test-docker: ## also run the Docker-backed tests (touches only cp-it-* containers)
	DOCKER_TESTS=1 go test -count=1 -timeout 30m ./...

vet:
	go vet ./...

check-layout: ## project rule: every test lives under tests/, none inside internal/ or cmd/
	@bad=$$(find internal cmd gen -name '*_test.go' 2>/dev/null); \
	if [ -n "$$bad" ]; then echo "tests must live in tests/, found:"; echo "$$bad"; exit 1; fi
	@odd=$$(git ls-files . 2>/dev/null | grep -E '^"|(^|/)-' || true); \
	if [ -n "$$odd" ]; then echo "tracked files with odd names (did a command write its output as a path?):"; echo "$$odd"; exit 1; fi

lint: check-layout vet ## golangci-lint plus layout and vet checks
	go tool golangci-lint run ./...

fmt:
	gofmt -w cmd internal tests

dev: ## start Postgres, registry, S3 mock and BuildKit on 127.0.0.1 (see deploy/compose.dev.yaml)
	$(COMPOSE) up -d --wait

down: ## stop the dev stack (keeps volumes)
	$(COMPOSE) down

clean-it: ## remove containers left behind by interrupted Docker tests
	docker ps -aq --filter label=cp-it=true | xargs -r docker rm -f
