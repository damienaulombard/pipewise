VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test cover cover-gate cover-eval mutate lint fmt tidy-check check dist

build:
	go build -ldflags "$(LDFLAGS)" -o bin/pipewise ./cmd/pipewise

test:
	go test -race ./...

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

# The packages held at 100 % statement coverage: an untested branch fails the build.
# - internal/eval decides every verdict.
# - internal/rules holds every finding.
# - internal/fix rewrites the user's file.
# - internal/actions parses the GitHub Actions workflows.
# - internal/report prints what other tools read.
# - internal/gitlab talks to the GitLab API for fetch.
# - the root package is the public Go interface.
COVER_PKGS := ./internal/eval/ ./internal/rules/ ./internal/fix/ ./internal/actions/ ./internal/report/ ./internal/gitlab/ .

# Runs every package of COVER_PKGS and prints every total, then fails if any
# is not at 100.0 %, so one run shows every package to fix.
cover-gate:
	@status=0; \
	for pkg in $(COVER_PKGS); do \
		name=$$(echo "$$pkg" | sed -e 's|^\./||' -e 's|/*$$||' -e 's|/|-|g'); \
		if [ -z "$$name" ] || [ "$$name" = . ]; then name=root; fi; \
		go test -coverprofile=coverage-$$name.out $$pkg || { status=1; continue; }; \
		total=$$(go tool cover -func=coverage-$$name.out | awk '/^total:/ { print $$3 }'); \
		echo "$$pkg coverage: $$total"; \
		[ "$$total" = 100.0% ] || status=1; \
	done; \
	exit $$status

# Only internal/eval, for the quick check of verify.test_full.
cover-eval: ; $(MAKE) cover-gate COVER_PKGS=./internal/eval/

# The packages under mutation testing, each with the number of mutants its
# tests let survive today. One more fails the build, and so does one fewer:
# lower the number then, or a later survivor would go unseen.
MUTATE_BASELINE := ./internal/eval:20 ./internal/rules:15 ./internal/actions:4

# gremlins needs a newer Go than go.mod asks for: GOTOOLCHAIN=auto downloads it.
GREMLINS_VERSION := v0.10.2
GREMLINS := GOTOOLCHAIN=auto go run github.com/go-gremlins/gremlins/cmd/gremlins@$(GREMLINS_VERSION)

# Changes operators and conditions in the code (mutants), runs the tests on
# each change, and fails when the surviving mutants do not match MUTATE_BASELINE.
# The full output of gremlins is shown only when gremlins itself fails. It goes
# to a new temporary directory, not here: a file that changes in the module
# during the run makes gremlins test one mutant at a time, three times slower.
mutate:
	@out=$$(mktemp -d) || exit 1; \
	$(GREMLINS) unleash $(foreach b,$(MUTATE_BASELINE),$(firstword $(subst :, ,$(b)))) \
		--schemata --output "$$out/report.json" > "$$out/log" 2>&1 || { cat "$$out/log"; exit 1; }; \
	go run ./tools/mutate -report "$$out/report.json" $(MUTATE_BASELINE)

lint:
	golangci-lint run

fmt:
	golangci-lint fmt

# Fails when go.mod or go.sum is not what `go mod tidy` would write.
tidy-check:
	go mod tidy -diff

check: tidy-check lint test cover-gate mutate

PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

# One archive per platform, with the license and the README, and their
# checksums in dist/SHA256SUMS. The release workflow runs exactly this.
dist:
	rm -rf dist && mkdir -p dist
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; \
		if [ "$$os" = windows ]; then ext=.exe; fi; \
		name=pipewise_$(VERSION)_$${os}_$${arch}; \
		echo "build $$name"; \
		mkdir -p dist/$$name || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" \
			-o dist/$$name/pipewise$$ext ./cmd/pipewise || exit 1; \
		cp LICENSE README.md dist/$$name/ || exit 1; \
		if [ "$$os" = windows ]; then \
			(cd dist && zip -qr $$name.zip $$name) || exit 1; \
		else \
			tar -C dist -czf dist/$$name.tar.gz $$name || exit 1; \
		fi; \
		rm -rf dist/$$name; \
	done
	cd dist && shasum -a 256 *.tar.gz *.zip > SHA256SUMS
