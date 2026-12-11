#   Copyright The containerd Authors.

#   Licensed under the Apache License, Version 2.0 (the "License");
#   you may not use this file except in compliance with the License.
#   You may obtain a copy of the License at

#       http://www.apache.org/licenses/LICENSE-2.0

#   Unless required by applicable law or agreed to in writing, software
#   distributed under the License is distributed on an "AS IS" BASIS,
#   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#   See the License for the specific language governing permissions and
#   limitations under the License.

# -----------------------------------------------------------------------------
# Portions from https://github.com/kubernetes-sigs/cri-tools/blob/v1.19.0/Makefile
# Copyright The Kubernetes Authors.
# Licensed under the Apache License, Version 2.0
# -----------------------------------------------------------------------------

##########################
# Configuration
##########################
PACKAGE := "github.com/containerd/nerdctl/v2"

DOCKER ?= docker
GO ?= go
CARGO ?= cargo
RUSTC ?= rustc
GOOS ?= $(shell $(GO) env GOOS)
GOARCH ?= $(shell $(GO) env GOARCH)
GOHOSTOS ?= $(shell $(GO) env GOHOSTOS)
ifeq ($(GOOS),windows)
	BIN_EXT := .exe
endif

# distro builders might want to override these
PREFIX  ?= /usr/local
BINDIR  ?= $(PREFIX)/bin
DATADIR ?= $(PREFIX)/share
DOCDIR  ?= $(DATADIR)/doc

BINARY ?= "nerdctl"
MAKEFILE_DIR := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))
VERSION ?= $(shell git -C $(MAKEFILE_DIR) describe --match 'v[0-9]*' --dirty='.m' --always --tags 2>/dev/null || echo no_git_information)
VERSION_TRIMMED := $(VERSION:v%=%)
REVISION ?= $(shell git -C $(MAKEFILE_DIR) rev-parse HEAD 2>/dev/null || echo no_git_information)$(shell if ! git -C $(MAKEFILE_DIR) diff --no-ext-diff --quiet --exit-code 2>/dev/null; then echo .m; fi)
LINT_COMMIT_RANGE ?= main..HEAD
GO_BUILD_LDFLAGS ?= -s -w
GO_BUILD_FLAGS ?=
GOSOCIALCHECK_FLAGS ?=

BUILDTAGS ?=
GO_TAGS=$(if $(BUILDTAGS),-tags "$(strip $(BUILDTAGS))",)

##########################
# Helpers
##########################
ifdef VERBOSE
	VERBOSE_FLAG := -v
	VERBOSE_FLAG_LONG := --verbose
endif

export GO_BUILD=CGO_ENABLED=0 GOOS=$(GOOS) $(GO) -C $(MAKEFILE_DIR) build $(GO_TAGS) -ldflags "$(GO_BUILD_LDFLAGS) $(VERBOSE_FLAG) -X $(PACKAGE)/pkg/version.Version=$(VERSION) -X $(PACKAGE)/pkg/version.Revision=$(REVISION)"

ifndef NO_COLOR
    NC := \033[0m
    GREEN := \033[1;32m
    ORANGE := \033[1;33m
endif

recursive_wildcard=$(wildcard $1$2) $(foreach e,$(wildcard $1*),$(call recursive_wildcard,$e/,$2))

define title
	@printf "$(GREEN)____________________________________________________________________________________________________\n"
	@printf "$(GREEN)%*s\n" $$(( ( $(shell echo "🤓$(1) 🤓" | wc -c ) + 100 ) / 2 )) "🤓$(1) 🤓"
	@printf "$(GREEN)____________________________________________________________________________________________________\n$(ORANGE)"
endef

define footer
	@printf "$(GREEN)> %s: done!\n" "$(1)"
	@printf "$(GREEN)____________________________________________________________________________________________________\n$(NC)"
endef

##########################
# High-level tasks definitions
##########################
all: binaries log-driver-binaries

lint: lint-go-all lint-yaml lint-shell lint-commits lint-mod lint-gomodjail-all lint-licenses-all

fix: fix-mod fix-gomodjail fix-go-all

# TODO: fix race task and add it
test: test-unit # test-unit-race test-unit-bench

help:
	@echo "Usage: make <target>"
	@echo
	@echo " * 'all' - Build nerdctl and the external log driver binaries (default)."
	@echo " * 'lint' - Run linters against codebase."
	@echo " * 'fix' - Automatically fixes imports, modules, and simple formatting."
	@echo " * 'test' - Run basic unit testing."
	@echo " * 'binaries' - Build nerdctl (does not need a Rust toolchain)."
	@echo " * 'log-driver-binaries' - Build the external log driver binaries from extras/ (requires cargo)."
	@echo " * 'install' - Install binaries to system locations."
	@echo " * 'install-log-driver-binaries' - Build and install the external log driver binaries only."
	@echo " * 'uninstall' - Remove installed binaries and documentation."
	@echo " * 'clean' - Clean artifacts."

##########################
# Building and installation tasks
##########################
# External log driver binaries (see docs/config.md, `log_driver_binaries`).
# They are built from extras/ with cargo, are part of the default `make` target
# and are linked statically (musl), so they can be installed on any Linux host
# and inside containers. `make binaries` still builds nerdctl alone, which keeps
# building nerdctl possible without a Rust toolchain.
LOG_DRIVER_BINARY ?= nerdctl-json-logger
LOG_DRIVER_DIR := $(MAKEFILE_DIR)/extras/nerdctl-json-logger
LOG_DRIVER_SOURCES = $(wildcard $(LOG_DRIVER_DIR)/Cargo.toml $(LOG_DRIVER_DIR)/Cargo.lock) \
	$(call recursive_wildcard,$(LOG_DRIVER_DIR)/src/,*.rs)
# Rust target triple: the musl variant of the host gives a fully static binary.
# Override it to cross-compile, e.g. LOG_DRIVER_TARGET=aarch64-unknown-linux-musl.
RUST_HOST_TRIPLE := $(shell $(RUSTC) -vV 2>/dev/null | sed -n 's/^host: //p')
LOG_DRIVER_TARGET ?= $(patsubst %-gnu,%-musl,$(RUST_HOST_TRIPLE))
# +crt-static embeds the C runtime and relocation-model=static produces a
# classic (non-PIE) static executable instead of a static-PIE one. They are only
# applied to musl targets; a glibc target (e.g. an explicit
# LOG_DRIVER_TARGET=x86_64-unknown-linux-gnu) is linked dynamically, which is
# what glibc supports best.
LOG_DRIVER_RUSTFLAGS ?= $(if $(findstring musl,$(LOG_DRIVER_TARGET)),-C target-feature=+crt-static -C relocation-model=static,)
CARGO_BUILD_FLAGS ?= --locked
LOG_DRIVER_TARGET_DIR = $(LOG_DRIVER_DIR)/target/$(LOG_DRIVER_TARGET)
# Records the triple of the last build: cargo keeps the artifacts of each triple
# in its own directory, so a change of LOG_DRIVER_TARGET has to force a rebuild.
LOG_DRIVER_STAMP = $(LOG_DRIVER_DIR)/target/.$(LOG_DRIVER_BINARY).target

binaries: $(CURDIR)/_output/$(BINARY)$(BIN_EXT)

$(CURDIR)/_output/$(BINARY)$(BIN_EXT):
	$(call title, $@: $(GOOS)/$(GOARCH))
	$(GO_BUILD) $(GO_BUILD_FLAGS) $(VERBOSE_FLAG) -o $(CURDIR)/_output/$(BINARY)$(BIN_EXT) ./cmd/nerdctl
	$(call footer, $@)

# Always-run prerequisite, used to compare a file against a variable's value.
.PHONY: FORCE
FORCE:

log-driver-binaries: $(CURDIR)/_output/$(LOG_DRIVER_BINARY)

$(LOG_DRIVER_STAMP): FORCE
	@mkdir -p $(dir $@)
	@echo '$(LOG_DRIVER_TARGET)' | cmp -s - $@ || echo '$(LOG_DRIVER_TARGET)' > $@

$(CURDIR)/_output/$(LOG_DRIVER_BINARY): $(LOG_DRIVER_SOURCES) $(LOG_DRIVER_STAMP)
	$(call title, $@: $(LOG_DRIVER_TARGET))
	@command -v $(CARGO) >/dev/null 2>&1 || { \
		echo "cargo not found: install Rust from https://rustup.org, or run 'make binaries' to build nerdctl only"; \
		exit 1; \
	}
	@test -n "$(LOG_DRIVER_TARGET)" || { \
		echo "could not determine the Rust target triple: is rustc installed? (run 'make binaries' to build nerdctl only)"; \
		exit 1; \
	}
	@if command -v rustup >/dev/null 2>&1 && ! rustup target list --installed | grep -qx '$(LOG_DRIVER_TARGET)'; then \
		echo "Rust target $(LOG_DRIVER_TARGET) is not installed: run 'rustup target add $(LOG_DRIVER_TARGET)'"; \
		exit 1; \
	fi
	RUSTFLAGS="$(LOG_DRIVER_RUSTFLAGS)" $(CARGO) build --release $(CARGO_BUILD_FLAGS) \
		--target $(LOG_DRIVER_TARGET) --manifest-path $(LOG_DRIVER_DIR)/Cargo.toml
	install -D -m 755 $(LOG_DRIVER_TARGET_DIR)/release/$(LOG_DRIVER_BINARY) $@
	$(call footer, $@)

install:
	$(call title, $@)
	install -D -m 755 $(CURDIR)/_output/$(BINARY) $(DESTDIR)$(BINDIR)/$(BINARY)
	install -D -m 755 $(MAKEFILE_DIR)/extras/rootless/containerd-rootless.sh $(DESTDIR)$(BINDIR)/containerd-rootless.sh
	install -D -m 755 $(MAKEFILE_DIR)/extras/rootless/containerd-rootless-setuptool.sh $(DESTDIR)$(BINDIR)/containerd-rootless-setuptool.sh
	@if [ -f $(CURDIR)/_output/$(LOG_DRIVER_BINARY) ]; then \
		install -D -m 755 $(CURDIR)/_output/$(LOG_DRIVER_BINARY) $(DESTDIR)$(BINDIR)/$(LOG_DRIVER_BINARY); \
	else \
		echo "Skipping $(LOG_DRIVER_BINARY): not built (run 'make log-driver-binaries' to build it)"; \
	fi
	install -D -m 644 -t $(DESTDIR)$(DOCDIR)/nerdctl $(MAKEFILE_DIR)/docs/*.md
	$(call footer, $@)

# Build and install only the external log driver binaries.
install-log-driver-binaries: log-driver-binaries
	$(call title, $@)
	install -D -m 755 $(CURDIR)/_output/$(LOG_DRIVER_BINARY) $(DESTDIR)$(BINDIR)/$(LOG_DRIVER_BINARY)
	$(call footer, $@)

uninstall:
	$(call title, $@)
	rm -f $(DESTDIR)$(BINDIR)/$(BINARY)
	rm -f $(DESTDIR)$(BINDIR)/containerd-rootless.sh
	rm -f $(DESTDIR)$(BINDIR)/containerd-rootless-setuptool.sh
	rm -f $(DESTDIR)$(BINDIR)/$(LOG_DRIVER_BINARY)
	rm -rf $(DESTDIR)$(DOCDIR)/nerdctl
	$(call footer, $@)

clean:
	$(call title, $@)
	find . -name \*~ -delete
	find . -name \#\* -delete
	rm -rf $(CURDIR)/_output/* $(MAKEFILE_DIR)/vendor
	rm -rf $(LOG_DRIVER_DIR)/target
	$(call footer, $@)

##########################
# Linting tasks
##########################
lint-go:
	$(call title, $@: $(GOOS))
	@cd $(MAKEFILE_DIR) \
		&& golangci-lint run $(VERBOSE_FLAG_LONG) ./...
	$(call footer, $@)

lint-go-all:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& GOOS=linux make lint-go \
		&& GOOS=windows make lint-go \
		&& GOOS=freebsd make lint-go \
		&& GOOS=darwin make lint-go
	$(call footer, $@)

lint-yaml:
	$(call title, $@)
	cd $(MAKEFILE_DIR) \
		&& yamllint .
	$(call footer, $@)

lint-shell: $(call recursive_wildcard,$(MAKEFILE_DIR)/,*.sh)
	$(call title, $@)
	shellcheck -a -x $^
	$(call footer, $@)

lint-commits:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& git-validation $(VERBOSE_FLAG) -run DCO,short-subject,dangling-whitespace -range "$(LINT_COMMIT_RANGE)"
	$(call footer, $@)

lint-mod:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& go mod tidy --diff
	$(call footer, $@)

# gomodjail statically verifies that the modules annotated `gomodjail:confined` in go.mod
# cannot reach a denied capability (filesystem, network, exec, raw syscalls, ...).
# https://github.com/AkihiroSuda/gomodjail
lint-gomodjail:
	$(call title, $@: $(GOOS)/$(GOARCH))
ifeq ($(GOHOSTOS),windows)
	@echo "Skipped: gomodjail does not support Windows hosts"
else
	@cd $(MAKEFILE_DIR) \
		&& gomodjail analyze --goos=$(GOOS) --goarch=$(GOARCH) ./...
endif
	$(call footer, $@)

# The confinement is only enforced for linux/amd64 and linux/arm64, as these are the only
# platforms for which the gomodjail-packed binary is built (see Dockerfile), and the only
# ones supported by the gomodjail dynamic mode. The verdicts are platform-dependent, hence
# both architectures have to be analyzed.
lint-gomodjail-all:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& GOOS=linux GOARCH=amd64 make lint-gomodjail \
		&& GOOS=linux GOARCH=arm64 make lint-gomodjail
	$(call footer, $@)

# gosocialcheck reports dependencies that do not appear to be adopted by a trusted project
# (CNCF Graduated). Modules that are trusted anyway are annotated `gosocialcheck:trusted` in go.mod.
# https://github.com/AkihiroSuda/gosocialcheck
# Not part of `make lint`: the verdict is advisory, and CI runs it with GOSOCIALCHECK_FLAGS=--gha,
# which reports findings as workflow annotations and always exits 0.
lint-gosocialcheck:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& gosocialcheck run $(GOSOCIALCHECK_FLAGS) ./...
	$(call footer, $@)

# FIXME: go-licenses cannot find LICENSE from root of repo when submodule is imported:
# https://github.com/google/go-licenses/issues/186
# This is impacting gotest.tools
# FIXME: go-base36 is multi-license (MIT/Apache), using a custom boilerplate file that go-licenses fails to understand
# filepath-securejoin is MPL-2.0, which is not in the allowed list, but is explicitly allowed by CNCF:
# https://github.com/cncf/foundation/issues/1154
# It is a transitive dependency (pulled in by go-selinux) that cannot currently be removed.
lint-licenses:
	$(call title, $@: $(GOOS))
	@cd $(MAKEFILE_DIR) \
		&& go-licenses check --include_tests --allowed_licenses=Apache-2.0,BSD-2-Clause,BSD-2-Clause-FreeBSD,BSD-3-Clause,MIT,ISC,Python-2.0,PostgreSQL,X11,Zlib \
		  --ignore gotest.tools \
		  --ignore github.com/multiformats/go-base36 \
		  --ignore github.com/cyphar/filepath-securejoin \
		  ./...
	$(call footer, $@)

lint-licenses-all:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& GOOS=linux make lint-licenses \
		&& GOOS=windows make lint-licenses \
		&& GOOS=freebsd make lint-licenses \
		&& GOOS=darwin make lint-licenses
	$(call footer, $@)

##########################
# Automated fixing tasks
##########################
fix-go:
	$(call title, $@: $(GOOS))
	@cd $(MAKEFILE_DIR) \
		&& golangci-lint run --fix
	$(call footer, $@)

fix-go-all:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& GOOS=linux make fix-go \
		&& GOOS=windows make fix-go \
		&& GOOS=freebsd make fix-go \
		&& GOOS=darwin make fix-go
	$(call footer, $@)

fix-mod:
	$(call title, $@)
	@cd $(MAKEFILE_DIR) \
		&& go mod tidy
	$(call footer, $@)

# Downgrades the `gomodjail:confined` annotation of the modules that fail `make lint-gomodjail-all`
# to `gomodjail:unconfined`, so that the annotations in go.mod stay reviewable.
fix-gomodjail:
	$(call title, $@)
ifeq ($(GOHOSTOS),windows)
	@echo "Skipped: gomodjail does not support Windows hosts"
else
	@cd $(MAKEFILE_DIR) \
		&& gomodjail fix --goos=linux --goarch=amd64 ./... \
		&& gomodjail fix --goos=linux --goarch=arm64 ./...
endif
	$(call footer, $@)

##########################
# Development tools installation
##########################
install-dev-tools:
	$(call title, $@)
	# golangci: v2.15.0 (2026-10-16)
	# git-validation: v1.2.2 (2025-02-26)
	# ltag: v0.3.0 (2025-03-04)
	# gotestsum: v1.13.0 (2025-09-11)
	# go-licenses: v2.0.1 (2025-09-08)
	# gosocialcheck: v0.2.2 (2026-11-15)
	@cd $(MAKEFILE_DIR) \
	        && go install github.com/google/go-licenses/v2@3e084b0caf710f7bfead967567539214f598c0a2 \
		&& go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@25c5369a93aacb8cccea0d46e1569ca4a194564d \
		&& go install github.com/vbatts/git-validation@7b60e35b055dd2eab5844202ffffad51d9c93922 \
		&& go install github.com/containerd/ltag@66e6a514664ee2d11a470735519fa22b1a9eaabd \
		&& go install gotest.tools/gotestsum@c4a0df2e75a225d979a444342dd3db752b53619f \
		&& go install github.com/AkihiroSuda/gosocialcheck/cmd/gosocialcheck@d40a0fb36f8e544be40d0b6e15d9c91858006f95
	# gomodjail: v2.0.1 (2026-09-09)
	# Not installed on Windows hosts: gomodjail does not build there, as its dynamic mode
	# is compiled in unconditionally (https://github.com/AkihiroSuda/gomodjail)
ifneq ($(GOHOSTOS),windows)
	@cd $(MAKEFILE_DIR) \
		&& go install github.com/AkihiroSuda/gomodjail/v2/cmd/gomodjail@5924a4079d0f70459a10973f715238dc336478ea
endif
	@echo "Remember to add \$$HOME/go/bin to your path"
	$(call footer, $@)

##########################
# Testing tasks
##########################
test-unit:
	$(call title, $@)
	@go test $(VERBOSE_FLAG) $(MAKEFILE_DIR)/pkg/...
	$(call footer, $@)

test-unit-bench:
	$(call title, $@)
	@go test $(VERBOSE_FLAG) $(MAKEFILE_DIR)/pkg/... -bench=.
	$(call footer, $@)

test-unit-race:
	$(call title, $@)
	@go test $(VERBOSE_FLAG) $(MAKEFILE_DIR)/pkg/... -race
	$(call footer, $@)

##########################
# Release tasks
##########################
# Note that these options will not work on macOS - unless you use gnu-tar instead of tar
TAR_OWNER0_FLAGS=--owner=0 --group=0
TAR_FLATTEN_FLAGS=--transform 's/.*\///g'

define make_artifact_full_linux
	$(DOCKER) build --secret id=github_token,env=GITHUB_TOKEN --output type=tar,dest=$(CURDIR)/_output/nerdctl-full-$(VERSION_TRIMMED)-linux-$(1).tar --target out-full --platform $(1) --build-arg GO_VERSION -f $(MAKEFILE_DIR)/Dockerfile $(MAKEFILE_DIR)
	gzip -9 $(CURDIR)/_output/nerdctl-full-$(VERSION_TRIMMED)-linux-$(1).tar
endef

artifacts: clean
	$(call title, $@)
	GOOS=linux GOARCH=amd64       make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-amd64.tar.gz   $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=linux GOARCH=arm64       make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-arm64.tar.gz   $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=linux GOARCH=arm GOARM=7 make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-arm-v7.tar.gz  $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=linux GOARCH=loong64     make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-loong64.tar.gz   $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=linux GOARCH=ppc64le     make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-ppc64le.tar.gz $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=linux GOARCH=riscv64     make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-riscv64.tar.gz $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=linux GOARCH=s390x       make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-linux-s390x.tar.gz   $(CURDIR)/_output/nerdctl $(MAKEFILE_DIR)/extras/rootless/*

	GOOS=windows GOARCH=amd64     make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-windows-amd64.tar.gz $(CURDIR)/_output/nerdctl.exe

	GOOS=freebsd GOARCH=amd64     make -C $(CURDIR) -f $(MAKEFILE_DIR)/Makefile binaries
	tar $(TAR_OWNER0_FLAGS) $(TAR_FLATTEN_FLAGS) -czvf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-freebsd-amd64.tar.gz $(CURDIR)/_output/nerdctl

	rm -f $(CURDIR)/_output/nerdctl $(CURDIR)/_output/nerdctl.exe

	$(call make_artifact_full_linux,amd64)
	$(call make_artifact_full_linux,arm64)

	$(GO) -C $(MAKEFILE_DIR) mod vendor
	tar $(TAR_OWNER0_FLAGS) -czf $(CURDIR)/_output/nerdctl-$(VERSION_TRIMMED)-go-mod-vendor.tar.gz $(MAKEFILE_DIR)/go.mod $(MAKEFILE_DIR)/go.sum $(MAKEFILE_DIR)/vendor
	$(call footer, $@)

.PHONY: \
	all \
	lint \
	fix \
	test \
	help \
	binaries \
	log-driver-binaries \
	install \
	install-log-driver-binaries \
	uninstall \
	clean \
	lint-go lint-go-all lint-yaml lint-shell lint-commits lint-mod lint-gomodjail lint-gomodjail-all lint-gosocialcheck lint-licenses lint-licenses-all \
	fix-go fix-go-all fix-mod fix-gomodjail \
	install-dev-tools \
	test-unit test-unit-race test-unit-bench \
	artifacts
