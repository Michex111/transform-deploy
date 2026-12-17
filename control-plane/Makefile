export PATH := $(HOME)/.local/go/bin:$(HOME)/.local/node/bin:$(PATH)

.DEFAULT_GOAL := help
COMPOSE := docker compose -f deploy/compose.dev.yaml -p cp-dev


.PHONY: help gen build build-web web-test web-gen test test-docker vet lint check-layout fmt dev down clean-it

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/'

gen: ## regenerate code: protobuf (../proto), sqlc queries, OpenAPI server
	go tool buf generate ../proto --template buf.gen.yaml
	go tool sqlc generate
	go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml

build: ## build transform-cp into bin/ (the transform CLI is in ../cli)
	go build -o bin/ ./cmd/...

build-web: ## build the dashboard (needs Node 22) and embed it in bin/transform-cp
	cd ../web && npm ci && npm run build
	rm -rf internal/web/dist && cp -r ../web/dist internal/web/dist
	go build -tags webdist -o bin/ ./cmd/...

web-test: ## the dashboard's type check and unit tests (needs Node 22)
	cd ../web && npm ci && npm run typecheck && npm test

web-gen: ## regenerate the dashboard's API types from api/openapi.yaml
	cd ../web && npx openapi-typescript ../control-plane/api/openapi.yaml -o src/api/schema.d.ts

test: ## unit and integration tests that need no Docker
	go test ./...

test-docker: ## also run the Docker-backed tests (touches only cp-it-* containers)
	DOCKER_TESTS=1 go test -count=1 ./...

vet:
	go vet ./...

check-layout: ## project rule: every test lives under tests/, none inside internal/ or cmd/
	@bad=$$(find internal cmd gen -name '*_test.go' 2>/dev/null; find ../web/src \( -name '*.test.ts' -o -name '*.test.tsx' \) 2>/dev/null); \
	if [ -n "$$bad" ]; then echo "tests must live in tests/ (the dashboard's in ../web/tests/), found:"; echo "$$bad"; exit 1; fi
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
