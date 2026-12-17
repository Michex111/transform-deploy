export PATH := $(HOME)/.local/go/bin:$(PATH)

.DEFAULT_GOAL := help
.PHONY: help build test vet lint check-layout fmt

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/'

build: ## build the transform command into bin/
	go build -o bin/ ./cmd/...

test: ## all tests (they live in tests/)
	go test ./...

vet:
	go vet ./...

check-layout: ## project rule: every test lives under tests/, none beside the code
	@bad=$$(find . -path ./tests -prune -o -name '*_test.go' -print 2>/dev/null); \
	if [ -n "$$bad" ]; then echo "tests must live in tests/, found:"; echo "$$bad"; exit 1; fi
	@odd=$$(git ls-files . 2>/dev/null | grep -E '^"|(^|/)-' || true); \
	if [ -n "$$odd" ]; then echo "tracked files with odd names (did a command write its output as a path?):"; echo "$$odd"; exit 1; fi

lint: check-layout vet ## golangci-lint plus layout and vet checks
	go tool golangci-lint run ./...

fmt:
	gofmt -w .
