# Building and testing

fazai is Go 1.27 with GTK 4 through [gotk4](https://github.com/diamondburned/gotk4) and gtk4-layer-shell through a small cgo bridge. [AGENTS.md](../AGENTS.md) has the full layout, the contracts and the style rules; this page is the short version.

## Build

```bash
make build            # bin/fazai, and on Linux bin/fazai-keeper, which runs each command
./bin/fazai --demo    # the capsule with a scripted controller: no Hex, Claude or protocols needed
```

The first build compiles gotk4, which takes several minutes on one core. Later builds reuse the Go cache.

## Check

```bash
make check            # gofmt, vet, tests, the race set, build
```

`make check` must pass before a change is merged. Every Make target builds with `-trimpath`, so vet, test and build share one set of cached objects.

The tests run against fakes: a fake compositor speaking the Wayland wire protocol, a fake `claude` that emits stream-json, a fake Hex API and a scripted controller. They need no display.

`scripts/ci.sh` runs any command in the Arch Linux container CI uses, with GTK 4, gtk4-layer-shell, sway, niri and Hyprland:

```bash
scripts/ci.sh make check
```

## Live tests

Live tests are opt-in with `FAZAI_LIVE_*` variables and must **never** inject input into your real desktop. Run them in a nested niri window a headless sway or a headless Hyprland:

```bash
niri -c test.kdl &                     # a nested niri on your desktop, its own WAYLAND_DISPLAY
WAYLAND_DISPLAY=wayland-2 NIRI_SOCKET=... FAZAI_SOCKET=/tmp/fz.sock ./bin/fazai daemon
```

The UI's live scripts live in `internal/ui/testdata/` (`live-capture.sh`, `live-focus.sh`, `live-outputs.sh`, `live-niri.sh`, `live-hyprland.sh`). `live-outputs.sh windows` tests the window and element tools with real windows in sway, and `live-hyprland.sh windows` in Hyprland.

Hyprland needs a graphics card, so its tests run on a throwaway virtual machine that gets a virtual one:

```bash
internal/ui/testdata/hyprland-card.sh    # once, on the virtual machine itself
FAZAI_CI_DRI=1 scripts/ci.sh env FAZAI_LIVE_UI=1 internal/ui/testdata/live-hyprland.sh windows
```

## Voice

The local voice model runs in `fazai-voice`, a small Rust program in `voice/`. fazai builds and passes `make check` without it.

```bash
make voice            # bin/fazai-voice, beside bin/fazai, where fazai looks first
make voice-check      # formatting, lints, tests, licences, and no network code
```

It needs Rust and, on Linux, alsa-lib. The Windows and macOS build scripts build it themselves and put it beside fazai. `internal/voicecheck` reads what the finished program imports, on all three: it fails when that includes sockets, a library the system lacks, or a function newer than macOS 14.0. fazai looks for the program beside its own, then in `../lib/fazai`, then in `PATH`. The two talk in JSON lines, described at the top of `voice/src/main.rs`.

The model library is pinned to an exact version, as is the model in `internal/speech/local/model.go`: change either on purpose, and listen to the result. After a change of `voice/Cargo.lock`, run `python3 scripts/notices.py` to update the licence list.

This speaks with the real model into a file and plays nothing:

```bash
./bin/fazai voice download
FAZAI_LIVE_SPEECH=1 FAZAI_VOICE_HELPER=$PWD/bin/fazai-voice FAZAI_VOICE_DIR=$HOME/.local/share/fazai/voices \
  go test -trimpath -count=1 -v -run Live ./internal/speech/local
```

## SVG on Windows and macOS

fazai draws a plugin's SVG pictures there with [resvg](https://github.com/linebender/resvg), built as a WebAssembly program from `internal/ui/svg/resvg` and run by wazero. The program is in the repository as `internal/ui/svg/resvg.wasm.gz`, so nobody needs Rust to build fazai. To rebuild it after a change, with rustup:

```bash
internal/ui/svg/resvg/build.sh           # build it and write its hash down
internal/ui/svg/resvg/build.sh --check   # build it and compare it with the one in the repository
python3 scripts/notices.py               # update the licence lists
```

It is built with Rust 1.99.1, set in `rust-toolchain.toml`, and the same source gives the same bytes in any folder. The unpacked program's SHA-256 is in `resvg.wasm.sha256`, now `0c03198ab0f6097ddc698011eb0416b3243b73a9638d97ed06134422214bf7d6`. A test fails when the program, that file or this line differ.

## How a turn works

1. `fazai ctl talk` reaches the daemon over its socket. The daemon asks Hex's local API to record, and streams the words into the capsule.
2. On send, the daemon starts `claude -p` with stream-json in and out, no tools of its own, and an MCP configuration that runs `fazai mcp`.
3. `fazai mcp` is a thin stdio proxy back to the daemon, which runs each tool: Wayland screencopy for screenshots, virtual pointer and keyboard for input, niri, sway or Hyprland IPC for windows, AT-SPI for elements.
4. Every step goes on the daemon's event bus; the capsule, the overlay and the history all follow the same events.

## Releases

Pushing a `v*` tag runs `make check`, builds the Arch package and a tarball with `scripts/package-arch.sh` and a zip for Windows with `scripts/windows/build.ps1`, and publishes a GitHub release. Versions before 1.0 are marked as pre-releases.

## Design

The capsule, window and site follow the [design system](./design.md).
