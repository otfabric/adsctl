# Makefile of adsctl (otfabric/engineering GO-006, GO-013, TEST-012).
# Local binaries go in root bin/, cross-compiled packaging in root release/ (GO-013).
.DEFAULT_GOAL := help
.PHONY: help check build build-all install fmt fmt-check vet lint lint-ci vuln test test-slow coverage coverage-pkg-check clean docs-check fuzz e2e interop image image-test

export GOWORK := off
BIN := adsctl
BIN_DIR := bin
RELEASE_DIR := release
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell git log -1 --format=%cI 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.tag=$(VERSION) -X main.commit=$(COMMIT) -X main.buildDate=$(DATE)
COVER_MIN := 85
FUZZTIME ?= 10s
# Per-package floor (TEST-012).
COVER_PKG_MIN := 70
# docsync release of docs-check (DOC-008).
DOCSYNC_VERSION := v0.4.0

help: ## This help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / {printf "\033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

check: fmt-check vet lint-ci vuln test coverage coverage-pkg-check docs-check ## Everything CI's PR gate runs

build: ## Build ./bin/adsctl
	@CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(BIN) .

build-all: ## Cross-compile release platforms into release/
	@for p in linux/amd64 linux/arm64 linux/arm darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do \
		CGO_ENABLED=0 GOOS=$${p%/*} GOARCH=$${p#*/} go build -trimpath -ldflags "$(LDFLAGS)" -o $(RELEASE_DIR)/$(BIN)-$${p%/*}-$${p#*/} . || exit 1; done

install: ## go install with version ldflags
	@go install -trimpath -ldflags "$(LDFLAGS)" .

fmt: ## gofmt
	@gofmt -w .
fmt-check: ## Fail if gofmt would change a file
	@out="$$(gofmt -l .)"; [ -z "$$out" ] || { echo "$$out"; exit 1; }
vet: ## go vet, also for a 32-bit platform and for Windows
	@go vet ./...
	@go vet -tags interop ./interop
	@GOOS=linux GOARCH=arm go vet ./...
	@GOOS=windows go vet ./...
lint: lint-ci ## Alias
lint-ci: ## golangci-lint
	@golangci-lint run ./...
vuln: ## govulncheck
	@govulncheck ./...
test: ## Tests (race), including cmd/
	@go test -count=1 -race ./...
# These keep a processor busy for seconds: on a quarter of one they only take longer.
COMPUTING := ^(TestCallResultTogether|TestLargeJSON|TestMethodsLargeValues|TestRegistryExportNames|TestRenderLimit|TestSnapshotLarge)$$

test-slow: ## Tests on a quarter of a processor, to find those that need a fast machine (Docker)
	@SLOW_ROOT=$(CURDIR) SLOW_MODCACHE=$$(go env GOMODCACHE) GOOS=linux CGO_ENABLED=0 go test -count=1 -p 8 -exec $(CURDIR)/internal/slow/exec.sh -parallel 4 -skip '$(COMPUTING)' ./cmd ./internal/...
fuzz: ## Run every Fuzz target for FUZZTIME (targets discovered, never listed)
	@for pkg in $$(go list ./...); do \
		for t in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "fuzz $$pkg $$t"; \
			go test -run '^$$' -fuzz "^$$t$$" -fuzztime $(FUZZTIME) $$pkg || exit 1; \
		done; \
	done
e2e: ## The binary itself: processes, signals, exit codes
	@go test -count=1 ./e2e
# Against the reference images of otfabric/ads-interop, pinned in interop/interop_test.go.
image: ## Build the container image for this machine as adsctl:local (Docker)
	@arch=$$(docker version -f '{{.Server.Arch}}'); ctx=$(RELEASE_DIR)/image; rm -rf $$ctx; mkdir -p $$ctx/$$arch; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o $$ctx/$$arch/$(BIN) . && \
		packaging/context.sh $$ctx && docker build -q -f packaging/Dockerfile -t adsctl:local $$ctx

image-test: build image ## Test what the image promises (Docker)
	@packaging/test-image.sh adsctl:local $(BIN_DIR)/$(BIN)

interop: ## Interoperability tests (Docker)
	@INTEROP_REQUIRED=1 go test -tags interop -count=1 -timeout 5m ./interop
coverage-pkg-check: coverage ## Fail when a package is below COVER_PKG_MIN
	@awk -v m="$(COVER_PKG_MIN)" 'NR > 1 { n[$$1] = $$2; if ($$3 > 0) h[$$1] = 1 } \
	END { for (k in n) { p = k; sub(/\/[^\/]*$$/, "", p); s[p] += n[k]; if (k in h) c[p] += n[k] } \
	for (p in s) { v = 100 * c[p] / s[p]; if (v < m) { printf "%s: %.1f%% < %s%%\n", p, v, m; bad = 1 } } exit bad }' coverage.out

coverage: ## Coverage over ./... with COVER_MIN gate
	@go test -count=1 -race -coverpkg=./... -coverprofile=coverage.out ./...
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {sub("%","",$$3); print $$3}'); \
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { if (t+0 < m+0) { printf "coverage %.1f%% < %s%%\n", t, m; exit 1 } else printf "coverage %.1f%%\n", t }'
clean: ## Remove build output
	@rm -rf $(BIN_DIR) $(RELEASE_DIR) coverage.out

# The documents against the code (DOC-008): docsync, as docs-check.yml runs it, and the
# table "Where each command is shown" of docs/commands.md, which `make test` checks too.
docs-check: ## Check that the documents agree with the code (docsync, and the table of commands)
	@go run github.com/otfabric/docsync@$(DOCSYNC_VERSION) check .
	@go test -count=1 -run '^TestCommandsShown$$' ./cmd
