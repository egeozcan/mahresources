.DEFAULT_GOAL := help

PREFIX ?= /usr/local
BINDIR ?= $(PREFIX)/bin
DESTDIR ?=
BUILD_TAGS ?= json1 fts5
GO_TEST_SHARDS ?= 3
GO_TEST_TIMEOUT ?= 30m
SERVER_BIN ?= mahresources
CLI_BIN ?= mr

DEFAULT_BUILD_TAGS := json1 fts5

.PHONY: help bootstrap bootstrap-e2e build build-css build-js build-server cli \
	install install-server install-cli docs docs-cli docs-lint docs-site docs-serve \
	docs-fresh test test-go test-go-sharded test-go-postgres test-ui test-e2e test-cli-e2e test-cli-doctest \
	test-a11y test-e2e-all lint ci openapi openapi-validate dev clean

help:
	@printf '%s\n' \
		'Usage: make <target> [VAR=value]' \
		'' \
		'Common targets:' \
		'  help               Show this help message' \
		'  bootstrap          Install root, docs-site, and e2e npm dependencies' \
		'  bootstrap-e2e      Run bootstrap and install Playwright Chromium for e2e' \
		'  build              Build the app (CSS + JS + Go server binary)' \
		'  build-css          Build Tailwind CSS' \
		'  build-js           Build the Vite bundle' \
		'  build-server       Build the Go server binary with BUILD_TAGS' \
		'  cli                Build the mr CLI binary' \
		'  install            Install both binaries into BINDIR' \
		'  install-server     Install the server binary into BINDIR' \
		'  install-cli        Install the CLI binary into BINDIR' \
		'  docs               Regenerate CLI docs and build the docs site' \
		'  docs-cli           Regenerate docs-site/docs/cli/ from mr help text' \
		'  docs-lint          Validate embedded mr help text' \
		'  docs-site          Build the Docusaurus docs site' \
		'  docs-serve         Build and serve the Docusaurus docs site locally' \
		'  docs-fresh         Regenerate CLI docs and fail if committed output is stale' \
		'  test               Run the fast local checks (Go tests + frontend unit tests)' \
		'  test-go            Run Go tests with BUILD_TAGS' \
		'  test-go-sharded    Run Go tests as GO_TEST_SHARDS concurrent shards (faster on many cores)' \
		'  test-go-postgres   Run the postgres-tagged Go tests with the CI tag sets (needs Docker)' \
		'  test-ui            Run frontend unit tests' \
		'  test-e2e           Run browser e2e tests against an ephemeral server' \
		'  test-cli-e2e       Run CLI e2e tests against an ephemeral server' \
		'  test-cli-doctest   Run CLI doctests against an ephemeral server' \
		'  test-a11y          Run accessibility e2e tests against an ephemeral server' \
		'  test-e2e-all       Run browser and CLI e2e suites in parallel' \
		'  lint               Run staticcheck over every tag set and check gofmt (requires staticcheck in PATH)' \
		'  ci                 Run the main local CI checks' \
		'  openapi            Generate openapi.yaml from code' \
		'  openapi-validate   Validate openapi.yaml' \
		'  dev                Run the existing watch workflow (requires CompileDaemon)' \
		'  clean              Remove local binaries and transient test/docs artifacts' \
		'' \
		'Variables (override like: make install BINDIR=/tmp/bin):' \
		'  PREFIX=$(PREFIX)' \
		'  BINDIR=$(BINDIR)' \
		'  DESTDIR=$(DESTDIR)' \
		'  BUILD_TAGS=$(BUILD_TAGS)' \
		'  GO_TEST_SHARDS=$(GO_TEST_SHARDS)' \
		'  GO_TEST_TIMEOUT=$(GO_TEST_TIMEOUT)' \
		'  SERVER_BIN=$(SERVER_BIN)' \
		'  CLI_BIN=$(CLI_BIN)'

bootstrap:
	npm ci
	cd docs-site && npm ci
	cd e2e && npm ci

bootstrap-e2e: bootstrap
	cd e2e && npx playwright install chromium

build:
	@set -e; \
	if [ "$(SERVER_BIN)" = "mahresources" ] && [ "$(strip $(BUILD_TAGS))" = "$(DEFAULT_BUILD_TAGS)" ]; then \
		npm run build; \
	else \
		$(MAKE) build-css; \
		$(MAKE) build-js; \
		npm run build-plugins; \
		$(MAKE) build-server; \
	fi

build-css:
	npm run build-css

build-js:
	npm run build-js

build-server:
	@mkdir -p "$(dir $(SERVER_BIN))"
	go build --tags '$(BUILD_TAGS)' -o "$(SERVER_BIN)" .

cli:
	@set -e; \
	if [ "$(CLI_BIN)" = "mr" ]; then \
		npm run build-cli; \
	else \
		mkdir -p "$(dir $(CLI_BIN))"; \
		go build -o "$(CLI_BIN)" ./cmd/mr/; \
	fi

install:
	@set -e; \
	$(MAKE) install-server; \
	$(MAKE) install-cli

install-server: build-server
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 755 "$(SERVER_BIN)" "$(DESTDIR)$(BINDIR)/$(notdir $(SERVER_BIN))"

install-cli: cli
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 755 "$(CLI_BIN)" "$(DESTDIR)$(BINDIR)/$(notdir $(CLI_BIN))"

docs:
	@set -e; \
	$(MAKE) docs-cli; \
	$(MAKE) docs-site

docs-cli: cli
	@set -e; \
	if [ "$(CLI_BIN)" = "mr" ]; then \
		npm run docs-gen; \
	else \
		cli_path="$(CLI_BIN)"; \
		case "$$cli_path" in \
			*/*) ;; \
			*) cli_path="./$$cli_path" ;; \
		esac; \
		"$$cli_path" docs dump --format markdown --output docs-site/docs/cli/; \
	fi

docs-lint: cli
	@set -e; \
	if [ "$(CLI_BIN)" = "mr" ]; then \
		npm run docs-lint; \
	else \
		cli_path="$(CLI_BIN)"; \
		case "$$cli_path" in \
			*/*) ;; \
			*) cli_path="./$$cli_path" ;; \
		esac; \
		"$$cli_path" docs lint; \
	fi

docs-site:
	cd docs-site && npm run build

docs-serve:
	@set -e; \
	$(MAKE) docs-site; \
	cd docs-site && npm run serve

docs-fresh:
	@set -e; \
	$(MAKE) docs-cli; \
	if ! git diff --quiet -- docs-site/docs/cli/; then \
		echo "docs-site/docs/cli/ is out of sync with CLI help text."; \
		echo "Run 'make docs-cli' locally and commit the result."; \
		git diff --stat -- docs-site/docs/cli/; \
		exit 1; \
	fi

test:
	@set -e; \
	$(MAKE) test-go; \
	$(MAKE) test-ui

# -timeout: go test's 10-minute default per package is within reach of
# application_context and server/api_tests on a loaded machine.
test-go:
	go test --tags '$(BUILD_TAGS)' -timeout '$(GO_TEST_TIMEOUT)' ./...

# The CI shards (scripts/go-test-shard.sh), all at once on this machine, sharing
# its cores. `go test ./...` is bounded by its slowest package however many cores
# there are; this splits inside packages.
test-go-sharded:
	@set -e; \
	jobs=$$(( $$(getconf _NPROCESSORS_ONLN) / $(GO_TEST_SHARDS) )); \
	[ "$$jobs" -ge 1 ] || jobs=1; \
	pids=; \
	for i in $$(seq 1 $(GO_TEST_SHARDS)); do \
		GO_TEST_TAGS='$(BUILD_TAGS)' GO_TEST_TIMEOUT='$(GO_TEST_TIMEOUT)' GO_TEST_JOBS=$$jobs scripts/go-test-shard.sh $$i $(GO_TEST_SHARDS) & \
		pids="$$pids $$!"; \
	done; \
	status=0; \
	for p in $$pids; do wait $$p || status=1; done; \
	exit $$status

# Only the tests the postgres tag adds (the SQLite ones are test-go's), against
# a testcontainers Postgres per package. The CI postgres job runs the same set,
# so this uses CI's tag sets (DEFAULT_BUILD_TAGS, plus postgres) and ignores
# BUILD_TAGS: an override would break the base subtraction or the tag list.
test-go-postgres:
	GO_TEST_TIMEOUT='$(GO_TEST_TIMEOUT)' GO_TEST_TAGS='$(DEFAULT_BUILD_TAGS) postgres' GO_TEST_BASE_TAGS='$(DEFAULT_BUILD_TAGS)' scripts/go-test-shard.sh 1 1

test-ui:
	npm run test:unit

test-e2e:
	cd e2e && npm run test:with-server

test-cli-e2e:
	cd e2e && npm run test:with-server:cli

test-cli-doctest:
	cd e2e && npm run test:with-server:cli-doctest

test-a11y:
	cd e2e && npm run test:with-server:a11y

test-e2e-all:
	cd e2e && npm run test:with-server:all

lint:
	@if command -v staticcheck >/dev/null 2>&1; then \
		printf 'untagged:\nsqlite: -tags=json1,fts5\npostgres: -tags=json1,fts5,postgres\ntemplateeval: -tags=json1,fts5,templateeval\n' | staticcheck -matrix ./...; \
	else \
		echo "staticcheck is required for 'make lint'."; \
		echo "Install the version CI pins: go install honnef.co/go/tools/cmd/staticcheck@2026.2.2"; \
		exit 1; \
	fi
	@scripts/check-gofmt.sh

ci:
	@set -e; \
	$(MAKE) test-go; \
	$(MAKE) lint; \
	$(MAKE) docs-lint; \
	$(MAKE) docs-fresh; \
	$(MAKE) test-cli-doctest

openapi:
	go run ./cmd/openapi-gen

openapi-validate:
	go run ./cmd/openapi-gen/validate.go openapi.yaml

dev:
	@if command -v CompileDaemon >/dev/null 2>&1; then \
		npm run watch; \
	else \
		echo "CompileDaemon is required for 'make dev'."; \
		echo "Install it first and re-run the target."; \
		exit 1; \
	fi

clean:
	rm -f -- "$(SERVER_BIN)" "$(CLI_BIN)"
	rm -rf -- docs-site/build docs-site/.docusaurus test-results \
		e2e/playwright-report e2e/test-results e2e/.playwright
