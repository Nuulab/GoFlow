.PHONY: help build test vet fmt tidy ui sdk workflow-kit docs desktop check clean-appledouble

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

build: ## Build all Go packages and binaries
	go build ./...

test: ## Run Go race-enabled tests across root and desktop modules
	go test -race -count=1 ./...
	cd desktop && go test -race -count=1 ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Format Go sources
	go fmt ./...
	cd desktop && go fmt ./...
	cd bench/goflow && go fmt ./...

tidy: ## Tidy all Go modules
	go mod tidy
	cd desktop && go mod tidy
	cd bench/goflow && go mod tidy

ui: workflow-kit ## Build and test the embedded Console UI (pnpm)
	cd ui && pnpm install --frozen-lockfile && pnpm run build && pnpm test

sdk: ## Typecheck, test, and build @nuulab/goflow (pnpm)
	cd sdk/js && pnpm install --frozen-lockfile && pnpm run typecheck && pnpm run test:run && pnpm run build

workflow-kit: ## Typecheck, test, and build @nuulab/workflow-kit (pnpm)
	cd sdk/workflow-kit && pnpm install --frozen-lockfile && pnpm run typecheck && pnpm run test:run && pnpm run build

docs: ## Validate, typecheck, and build docs (pnpm)
	cd docs && pnpm install --frozen-lockfile && node scripts/sync-changelog.mjs && pnpm run check && pnpm run typecheck && pnpm run build

desktop: ## Run desktop module tests
	cd desktop && go test -race -count=1 ./...

clean-appledouble: ## Remove macOS ._ AppleDouble metadata files
	find . -name '._*' -delete

check: vet test ui sdk workflow-kit docs rust ## Run full repository verification

.PHONY: openapi rust
openapi: ## Regenerate the OpenAPI contract and TypeScript types
	go run ./internal/openapi
	cd sdk/js && pnpm exec openapi-typescript ../openapi.json -o src/openapi.ts

rust: ## Run the Rust SDK tests
	cd sdk/rust && cargo test --locked
