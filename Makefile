# do not rely on /bin/sh, it can be a symlink to anything (sh/bash/dash/busybox/etc).
SHELL := bash
.ONESHELL:
.SHELLFLAGS := -eu -o pipefail -c

# The binary is copied into the container, so it must be static.
export CGO_ENABLED := 0

GO_OS   := $(shell go env GOOS)
GO_ARCH := $(shell go env GOARCH)

# On macOS the darwin binary embeds the linux/arm64 guest binary, so one
# file is installed. Apple container requires Apple silicon. Branch with make
# conditionals rather than shell: macOS's make 3.81 ignores .ONESHELL.
ifeq ($(GO_OS),darwin)
BUILD_TAGS := -tags asb_embed
endif

.PHONY: install
install: guest ## Install the binary to $GOBIN.
	go install $(BUILD_TAGS) ./cmd/agent-sandbox

.PHONY: guest
guest: ## macOS: build the linux/arm64 guest binary that build and install embed.
ifeq ($(GO_OS)/$(GO_ARCH),darwin/arm64)
	GOOS=linux GOARCH=arm64 go build -o internal/selfbin/embedded/agent-sandbox-linux-arm64 ./cmd/agent-sandbox
else ifeq ($(GO_OS),darwin)
	@echo "agent-sandbox: darwin/$(GO_ARCH) is unsupported: Apple container needs Apple silicon (darwin/arm64)" >&2; exit 1
endif

.PHONY: build
build: guest ## Build dist/agent-sandbox.
	go build $(BUILD_TAGS) -o dist/agent-sandbox ./cmd/agent-sandbox

.PHONY: test
test: ## Run unit tests.
	go test ./...

# Needs the real runtime (rootless podman on Linux, Apple container on macOS); the first run builds the base image.
integration: ## Run integration tests (rootless podman on Linux, Apple container on macOS).
	go test -tags integration -count=1 -timeout 30m ./test/...

lint:
	gofmt -l . | (! grep .)
	go vet ./...
	GOOS=linux go vet ./...
	GOOS=darwin go vet ./...
	go vet -tags integration ./...
	GOOS=linux go vet -tags integration ./...
	GOOS=darwin go vet -tags integration ./...
	golangci-lint run --verbose ./...

govulncheck: ## Check dependencies for known vulnerabilities.
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# The desktop app (desktop/README.md) is a module of its own. It needs cgo, Node 24 and, on Linux, WebKitGTK.
desktop-build desktop-lint: export CGO_ENABLED := 1

# The oldest macOS the app is built for, the same as Apple container's. Wails asks the linker for an older version, so
# this one goes into -extldflags, which come last and win.
ifeq ($(GO_OS),darwin)
MACOS_MIN := -mmacosx-version-min=26.0
desktop-build: export CGO_CFLAGS := -g -O2 $(MACOS_MIN)
DESKTOP_LDFLAGS := -ldflags '-extldflags=$(MACOS_MIN)'
endif

.PHONY: desktop-build
desktop-build: ## Build desktop/dist/agent-sandbox-desktop.
	(cd desktop/frontend && npm ci --ignore-scripts && npm run build)
	(cd desktop && go build -trimpath $(DESKTOP_LDFLAGS) -o dist/agent-sandbox-desktop .)

# Packages with the app and the CLI. Set VERSION and CLI to package a released CLI. macOS gets an unsigned development
# build, since there are no certificates yet. Build Linux packages on a distribution that is not newer than the ones
# they are for: the app is linked against the C library it is built with.
VERSION ?= 0.0.0-dev
CLI     ?= dist/agent-sandbox
NFPM    := github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2

.PHONY: desktop-packages
desktop-packages: build desktop-build ## Build an RPM and a DEB, or on macOS an unsigned PKG, in desktop/dist.
ifeq ($(GO_OS),darwin)
	desktop/packaging/macos.sh "$(VERSION)" "$(abspath $(CLI))"
else
	for p in deb rpm; do
	  VERSION="$(VERSION)" CLI="$(CLI)" ARCH="$(GO_ARCH)" go run $(NFPM) package -f desktop/packaging/nfpm.yaml -p $$p -t desktop/dist
	done
endif

.PHONY: desktop-test
desktop-test: ## Run the desktop app's unit tests.
	(cd desktop && go test ./internal/...)
	(cd desktop/frontend && npm ci --ignore-scripts && npm test)

# The variables are described in the script. It needs podman; without KVM it takes about half an hour.
.PHONY: desktop-vm-test
desktop-vm-test: build ## Test the desktop app's remote hosts with a Linux VM.
	desktop/test/vm/vm.sh test

.PHONY: desktop-lint
desktop-lint: ## Lint the desktop app.
	(cd desktop && go vet ./... && go vet -tags integration ./test)
	(! grep -rn '"k8c.io/agent-sandbox/\(internal\|cmd\)' desktop --include='*.go')
	(! grep -rn 'dangerouslySetInnerHTML' desktop/frontend/src)
	(cd desktop/lint && npm ci --ignore-scripts)
	(cd desktop/frontend && ../lint/node_modules/.bin/eslint -c ../lint/eslint.config.js src)
