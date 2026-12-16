SHELL := bash

# Build output is ignored scratch state. The Makefile, the workflows and the
# release scripts all take this one name; change the default in all of them.
DIST ?= dist

# --match keeps the stamp inside the release tag namespace, the same one
# cliff.toml selects with tag_pattern (C6.2). Without it `git describe`
# also picks up milestone tags like `phase-1`, and a build stamps
# `phase-1-10-gabc1234` — a version string that matches no release.
# The glob 'v[0-9]*.[0-9]*.[0-9]*' wants three dotted parts, and --exclude
# 'v*[!0-9.]*' drops any tag with a character other than a digit or a dot,
# so rc tags (v1.2.3-rc1) never become the stamp; bin-vX.Y.Z never matched
# the v glob. It differs from the cliff regex only for extra dot segments
# (v1.2.3.4); contrib/release cuts only regex-valid tags.
# contrib/release and contrib/publish-unstable use this same pair; keep them
# in step (contrib/promote-stable runs no describe; its comment names it).
# There is no --always: on an untagged repo describe fails and VERSION is
# `dev`, not a bare commit sha (the commit is stamped separately, in COMMIT).
VERSION := $(shell git describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude 'v*[!0-9.]*' --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

# Every shell script the repo carries. The pre-commit hook checks only the
# files a commit touches; this list is what `make lint`, and so CI's lint
# job, checks in full. -x follows the `source` in contrib/promote-stable and
# contrib/publish-unstable.
SHELLCHECK_FILES := .envrc contrib/check-commit-msg contrib/check-gofumpt contrib/lib/binary-flake.sh contrib/promote-stable contrib/publish-unstable contrib/release contrib/update-vendor-hash scripts/install.sh

.PHONY: deps fmt lint test race check hooks build cross-compile changelog release-notes

fmt:
	gofumpt -w .

deps:
	go mod tidy
	contrib/update-vendor-hash || [ $$? -eq 1 ]

lint:
	shellcheck -x $(SHELLCHECK_FILES)
	golangci-lint run

test:
	go test ./...

# -race needs cgo, so set it here: CI may export CGO_ENABLED=0 for every job.
race:
	CGO_ENABLED=1 go test -race ./...

check: lint test

# Both hook types on purpose (C6.6): the commit-msg hook does not install
# with the default stage.
hooks:
	pre-commit install --hook-type pre-commit --hook-type commit-msg

# CGO_ENABLED=0 everywhere in this file (and in CI, and in the Nix package)
# is load-bearing, not a default we happened to keep (C1.1): it's what
# makes the single-static-binary/cross-compile promise hold regardless of
# later dependency choices. In particular it constrains any future SQLite
# dependency to a pure-Go driver (modernc.org/sqlite), never
# mattn/go-sqlite3.
build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/clast ./cmd/clast

cross-compile:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(DIST)/clast-darwin-arm64 ./cmd/clast
	CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST)/clast-linux-amd64  ./cmd/clast

# CHANGELOG.md is generated per-release, never committed (C6.3): the tag is
# the only human action, and git-cliff derives everything else from the
# conventional-commit history. `changelog` writes the full history for
# attachment as a release asset; `release-notes` writes just the slice
# belonging to TAG, header-stripped, for the GitHub release body.
changelog:
	@mkdir -p $(DIST)
	git-cliff --output $(DIST)/CHANGELOG.md

# TAG may name a tag that already exists (CI, where the push of the tag is
# what started us) or one about to be cut (a local dry run before tagging).
# Those need different git-cliff selections, so probe for the ref first.
release-notes:
	@test -n "$(TAG)" || { echo "error: TAG is required, e.g. make release-notes TAG=v0.1.0" >&2; exit 1; }
	@mkdir -p $(DIST)
	@if git rev-parse -q --verify "refs/tags/$(TAG)" >/dev/null; then \
		git-cliff --current --strip header --output $(DIST)/RELEASE_NOTES.md; \
	else \
		git-cliff --unreleased --tag "$(TAG)" --strip header --output $(DIST)/RELEASE_NOTES.md; \
	fi
