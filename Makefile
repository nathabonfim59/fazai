GO ?= go
# One set of build flags for every target: -trimpath is part of Go's cache key, so vet, test and
# build share the cached gotk4 objects instead of compiling them twice (issue #1).
export GOFLAGS += -trimpath
# The oldest macOS fazai supports, as in scripts/macos/build.sh. Other systems ignore it.
export MACOSX_DEPLOYMENT_TARGET ?= 14.0
PKGS := ./...
RACE_PKGS := ./internal/core/... ./internal/ipc/... ./internal/ownproc/... ./internal/proctree/... ./internal/config/... ./internal/takeover/... ./internal/orchestrator/... ./internal/agent/... ./internal/hexapi/... ./internal/tools/... ./internal/mcp/... ./internal/desktop/atspi/... ./internal/desktop/ax/... ./internal/desktop/macos/... ./internal/health/... ./internal/desktop/wayland/... ./internal/browser/... ./internal/lua/... ./internal/plugin/... ./plugins/... ./internal/speech/... ./internal/ui/stage/kit/... ./internal/ui/winhud/...

.PHONY: check fmt vet cross test race build run-demo js voice voice-check

check: fmt vet cross test race build

fmt:
	@out=$$(gofmt -l cmd internal plugins docs); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	$(GO) vet $(PKGS)

# Windows and macOS share most packages with Linux, so a change here must still compile there.
# Pure Go (no cgo): it needs neither toolchain, and it keeps the exported GOFLAGS above. That skips
# the files that call macOS, so typecheck reads those with cgo on.
cross:
	GOOS=windows CGO_ENABLED=0 $(GO) vet $(PKGS)
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 $(GO) vet $(PKGS)
	$(GO) run ./scripts/macos/typecheck

test:
	$(GO) test -count=1 $(PKGS)

race:
	@pats=""; for p in $(RACE_PKGS); do if [ -d "$${p%/...}" ]; then pats="$$pats $$p"; fi; done; \
	pk=$$($(GO) list $$pats) || exit 1; \
	if [ -z "$$pk" ]; then echo "race: no packages"; exit 1; fi; \
	CGO_ENABLED=1 $(GO) test -race -count=1 $$pk

build:
	$(GO) build -ldflags "-s -w -X main.version=$$(git describe --tags --always --dirty 2>/dev/null || echo dev)" -o bin/fazai ./cmd/fazai
	if [ "$$($(GO) env GOOS)" = linux ]; then CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w" -o bin/fazai-keeper ./cmd/fazai-keeper; fi

run-demo: build
	./bin/fazai --demo

# The browser extension's unit tests (pure Node, no browser).
js:
	node --test extension/*.test.js

# fazai-voice, the program behind the local voice model, needs Rust (and alsa-lib on Linux). Nothing
# above needs it: without it fazai works and says that the program isn't installed.
CARGO ?= cargo
# Cargo's own folder must be the current one, so that it reads voice/.cargo/config.toml. The remapped
# paths would otherwise carry the name of whoever builds it, as -trimpath prevents for Go.
VOICE_FLAGS = --release --locked --config "target.'cfg(all())'.rustflags=['--remap-path-prefix=$(or $(CARGO_HOME),$(HOME)/.cargo)=cargo', '--remap-path-prefix=$(CURDIR)=fazai']"
VOICE_TARGET = $(or $(CARGO_TARGET_DIR),target)

voice:
	cd voice && $(CARGO) build $(VOICE_FLAGS)
	mkdir -p bin
	cd voice && install -m755 "$(VOICE_TARGET)/release/fazai-voice" "$(CURDIR)/bin/fazai-voice"

voice-check: voice
	cd voice && $(CARGO) fmt --check
	cd voice && $(CARGO) clippy $(VOICE_FLAGS) --all-targets -- -D warnings
	cd voice && $(CARGO) test $(VOICE_FLAGS)
	python3 -I scripts/notices.py --check
	@if grep -aqF -- "$(HOME)/" bin/fazai-voice; then echo "bin/fazai-voice contains a local path"; exit 1; fi
	go run ./internal/voicecheck bin/fazai-voice
