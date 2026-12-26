#!/bin/bash
# Live tests in a private Hyprland with three headless monitors, on a throwaway VM (Boat) only.
#
#   internal/ui/testdata/hyprland-card.sh        # once per VM, outside the container
#   FAZAI_CI_DRI=1 scripts/ci.sh env FAZAI_LIVE_UI=1 internal/ui/testdata/live-hyprland.sh \
#       [windows|binds|permissions|overlay|pointer|passthrough|ime|reading]
#
# Hyprland draws on a GPU only, so hyprland-card.sh gives the VM a virtual one; the drawing is done
# by Mesa in software. Hyprland takes that card through its own seatd, without any input device, and
# lives in a fresh /tmp/fazai-live.*/xdg runtime: nothing of a user's desktop is reachable. The
# card's own screen is switched off and three headless ones take its place, laid out as in
# live-outputs.sh, except that HEADLESS-2 stands on its side (800x1280 pixels, rotated by 90
# degrees):
#
#   HEADLESS-3  -1024,0,1024,768 @1   HEADLESS-1  0,0,800,500 @2   HEADLESS-2  800,0,1280,800 @1
#
# Modes:
#   windows      ./cmd/fazai                         ^TestLiveWindows$
#   binds        ./cmd/fazai                         ^TestLiveHyprlandBinds$ (packaging's shortcuts)
#   permissions  ./cmd/fazai                         ^TestLiveHyprlandRefuses$, once with a rule that
#                refuses the test the screen and once with a question that nobody answers
#   overlay      ./internal/ui                       ^TestLiveOverlay$
#   pointer      ./internal/ui/hud                   ^TestLiveHUDPointerRestore$
#   passthrough  ./internal/ui                       ^TestLiveHyprlandPassThrough$
#   ime          ./internal/ui/hud                   ^TestLiveIME$
#   reading      ./internal/ui/hud                   ^TestLiveReading$
#
# The tests get the same environment as in live-outputs.sh, with HYPRLAND_INSTANCE_SIGNATURE in the
# place of SWAYSOCK, and their pictures leave the same way, as marked blocks on stdout. FAZAI_HYPR_CARD
# names another card than the virtual one that is found.
set -euo pipefail

log=""
die() {
	echo "live-hyprland: $*" >&2
	if [[ -n $log && -s $log ]]; then cat "$log" >&2 || true; fi
	log=""
	exit 1
}

[[ ${FAZAI_LIVE_UI:-} == 1 ]] || die "set FAZAI_LIVE_UI=1 to run the live Hyprland tests"
dir=$(cd -- "$(dirname -- "$0")" && pwd -P)
if [[ -z ${FAZAI_HYPR_BOUND:-} ]]; then
	export FAZAI_HYPR_BOUND=1
	# A cold build of GTK's bindings alone can take half an hour on a small VM.
	exec timeout --signal=TERM --kill-after=10s 3600s "$dir/live-hyprland.sh" "$@"
fi
mode=${1:-windows}
gaps=20
(($# <= 1)) || die "one mode at a time"
case "$mode" in
	windows) pkg=./cmd/fazai runs=(TestLiveWindows) pngs=9 ;;
	binds) pkg=./cmd/fazai runs=(TestLiveHyprlandBinds) pngs=0 ;;
	permissions) pkg=./cmd/fazai runs=(TestLiveHyprlandRefuses/refused TestLiveHyprlandRefuses/asked) pngs=0 ;;
	overlay) pkg=./internal/ui runs=(TestLiveOverlay) pngs=9 ;;
	pointer) pkg=./internal/ui/hud runs=(TestLiveHUDPointerRestore) pngs=0 ;;
	passthrough) pkg=./internal/ui runs=(TestLiveHyprlandPassThrough) pngs=1 gaps=0 ;; # the window below has to reach under the capsule
	ime) pkg=./internal/ui/hud runs=(TestLiveIME) pngs=2 ;;
	reading) pkg=./internal/ui/hud runs=(TestLiveReading) pngs=5 ;;
	*) die "usage: live-hyprland.sh [windows|binds|permissions|overlay|pointer|passthrough|ime|reading]" ;;
esac
cd "$dir/../../.."

unset SWAYSOCK I3SOCK DISPLAY WAYLAND_DISPLAY WAYLAND_SOCKET NIRI_SOCKET HYPRLAND_INSTANCE_SIGNATURE FAZAI_SOCKET FAZAI_LIVE_DIR
for tool in Hyprland hyprctl seatd Xwayland dbus-run-session grim python3 base64; do
	command -v "$tool" >/dev/null || die "$tool isn't installed"
done

# Only a virtual card, never a real one that shows somebody's desktop.
card=${FAZAI_HYPR_CARD:-}
if [[ -z $card ]]; then
	for c in /dev/dri/card*; do
		if [[ $(readlink -f "/sys/class/drm/${c##*/}/device") == */faux/vkms ]]; then card=$c; fi
	done
fi
[[ -n $card && $(readlink -f "/sys/class/drm/${card##*/}/device") == */faux/* ]] ||
	die "no virtual graphics card: run hyprland-card.sh on the VM, and the container with FAZAI_CI_DRI=1"
[[ -r $card && -w $card ]] || die "$card can't be opened"

work=$(mktemp -d /tmp/fazai-live-build.XXXXXX)
kids=()
sess=""
stop_session() {
	kill "${kids[@]}" 2>/dev/null || true
	for _ in $(seq 25); do
		kill -0 "${kids[@]}" 2>/dev/null || break
		sleep 0.2
	done
	kill -9 "${kids[@]}" 2>/dev/null || true
	wait "${kids[@]}" 2>/dev/null || true
	kids=()
	if [[ -n $sess ]]; then rm -rf "$sess"; fi
	sess=""
}
cleanup() {
	trap - EXIT
	set +e
	if [[ -n $log && -s $log ]]; then cat "$log" >&2; fi
	stop_session
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 143' TERM INT

# Hyprland has its configuration in Lua since 0.55, and nothing else since 0.57.
lua=1
version=$(XDG_RUNTIME_DIR=$work Hyprland --version) || die "Hyprland doesn't tell its version"
[[ $version =~ 0\.5[34]\. ]] && lua=""
# The first monitor. Older ones keep the name HEADLESS-1 for a monitor of their own.
one=HEADLESS-1
if [[ -z $lua ]]; then one=HEADLESS-4; fi

config() { # enforce or not, what a rule says about the test or ""
	local rule=""
	if [[ -n ${2:-} && -n $lua ]]; then
		rule="hl.permission(\"$work/.*\", \"screencopy\", \"$2\")"
	elif [[ -n ${2:-} ]]; then
		rule="permission = $work/.*, screencopy, $2"
	fi
	# Headless monitors have no hardware pointer, so Hyprland would draw it into every picture.
	if [[ -n $lua ]]; then
		cat <<-LUA
			hl.config({ misc = { disable_hyprland_logo = true, disable_splash_rendering = true, disable_watchdog_warning = true, disable_hyprland_guiutils_check = true }, input = { follow_mouse = 0 },
			  animations = { enabled = false },
			  cursor = { invisible = true },
			  general = { gaps_out = $gaps },
			  ecosystem = { enforce_permissions = $1, no_update_news = true, no_donation_nag = true } })
			hl.monitor({ output = "Virtual-1", disabled = true })
			hl.monitor({ output = "Virtual-2", disabled = true })
			hl.monitor({ output = "$one", mode = "1600x1000@60", position = "0x0", scale = 2 })
			hl.monitor({ output = "HEADLESS-2", mode = "800x1280@60", position = "800x0", scale = 1, transform = 1 })
			hl.monitor({ output = "HEADLESS-3", mode = "1024x768@60", position = "-1024x0", scale = 1 })
			$rule
		LUA
	else
		cat <<-CONF
			misc {
			  disable_hyprland_logo = true
			  disable_watchdog_warning = true
			  disable_hyprland_guiutils_check = true
			  disable_splash_rendering = true
			}
			input {
			  follow_mouse = 0
			}
			cursor {
			  invisible = true
			}
			animations {
			  enabled = false
			}
			general {
			  gaps_out = $gaps
			}
			ecosystem {
			  enforce_permissions = $1
			  no_update_news = true
			  no_donation_nag = true
			}
			monitor = Virtual-1, disable
			monitor = Virtual-2, disable
			monitor = $one, 1600x1000@60, 0x0, 2
			monitor = HEADLESS-2, 800x1280@60, 800x0, 1, transform, 1
			monitor = HEADLESS-3, 1024x768@60, -1024x0, 1
			$rule
		CONF
	fi
}

wait_for() { # seconds, what, command...
	local end=$((SECONDS + $1)) what=$2
	shift 2
	until "$@" >/dev/null 2>&1; do
		((SECONDS < end)) || {
			tail -n 40 "$sess"/*.out >&2 || true
			"$@" >&2 || true
			die "$what never appeared"
		}
		sleep 0.2
	done
}

layout="$one=0,0,800,500@2 HEADLESS-2=800,0,1280,800@1 HEADLESS-3=-1024,0,1024,768@1"
check_layout() {
	hyprctl -j monitors | python3 -I -c '
import json, sys
got = sorted((m["name"], m["x"], m["y"], m["width"], m["height"], m["scale"], m["transform"]) for m in json.load(sys.stdin))
want = sorted([(sys.argv[1], 0, 0, 1600, 1000, 2, 0), ("HEADLESS-2", 800, 0, 800, 1280, 1, 1), ("HEADLESS-3", -1024, 0, 1024, 768, 1, 0)])
sys.exit(got != want and f"the monitors are {got}")' "$one"
}

start_session() { # as config
	# Short, because Hyprland's sockets lie 90 characters deeper and a path has 107 at most.
	sess=$(mktemp -d /tmp/fazai-live.XXX)
	export XDG_RUNTIME_DIR="$sess/xdg" HOME="$sess/home" LIBSEAT_BACKEND=seatd
	mkdir -m 0700 -p "$XDG_RUNTIME_DIR" "$sess/captures" "$HOME/.config/hypr" "$HOME/.cache/hyprland"
	unset WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE DISPLAY
	local ext=conf
	if [[ -n $lua ]]; then ext=lua; fi
	config "$@" >"$HOME/.config/hypr/hyprland.$ext"
	# A private copy leaves the file capability behind, which containers refuse to give.
	install -m 0700 "$(command -v Hyprland)" "$sess/Hyprland"
	# What the shortcuts run: a fazai that writes down what it was asked.
	mkdir "$sess/bin"
	export FAZAI_LIVE_COMMANDS="$sess/commands"
	printf '#!/bin/sh\necho "$*" >>"%s"\n' "$FAZAI_LIVE_COMMANDS" >"$sess/bin/fazai"
	chmod +x "$sess/bin/fazai"

	rm -f /run/seatd.sock
	SEATD_VTBOUND=0 seatd -l info >"$sess/seatd.out" 2>&1 &
	kids+=("$!")
	wait_for 10 "seatd's socket" test -S /run/seatd.sock
	PATH="$sess/bin:$PATH" AQ_DRM_DEVICES="$card" "$sess/Hyprland" >"$sess/hyprland.out" 2>&1 &
	kids+=("$!")
	wait_for 30 "Hyprland's socket" compgen -G "$XDG_RUNTIME_DIR/hypr/*/.socket.sock"
	local s
	s=$(compgen -G "$XDG_RUNTIME_DIR/hypr/*/.socket.sock")
	s=${s%/.socket.sock}
	export HYPRLAND_INSTANCE_SIGNATURE=${s##*/}
	wait_for 10 "the Wayland socket" compgen -G "$XDG_RUNTIME_DIR/wayland-?"
	WAYLAND_DISPLAY=$(basename "$(compgen -G "$XDG_RUNTIME_DIR/wayland-?" | head -1)")
	export WAYLAND_DISPLAY
	wait_for 10 "Hyprland's answer" hyprctl -j monitors all
	for name in "$one" HEADLESS-2 HEADLESS-3; do
		[[ $(hyprctl output create headless "$name") == ok ]] || die "creating $name failed"
	done
	hyprctl configerrors | grep -v "^no errors$" | grep . >&2 && die "Hyprland doesn't accept the configuration"
	wait_for 10 "the layout of the monitors" check_layout
	if [[ -n $lua ]]; then
		hyprctl dispatch 'hl.dsp.focus({ monitor = "'"$one"'" })' >/dev/null
	else
		hyprctl dispatch focusmonitor "$one" >/dev/null
	fi
	sleep 1
}

export_pngs() {
	local f name count=0 scale
	for f in "$sess"/captures/*.png; do
		[[ -s $f ]] || continue
		name=${f##*/}
		name=${name%.png}
		[[ $name =~ ^(.+)\.(HEADLESS-[1-4])$ && $(head -c 4 "$f") == $'\x89PNG' ]] || die "$f isn't a picture named <scene>.HEADLESS-N.png"
		scale=1
		if [[ ${BASH_REMATCH[2]} == "$one" ]]; then scale=2; fi
		printf '### FAZAI-PNG-BEGIN scene=%s output=%s scale=%s\n%s\n### FAZAI-PNG-END\n' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "$scale" "$(base64 -w0 "$f")"
		count=$((count + 1))
	done
	((count >= pngs)) || die "$1 made $count pictures, want at least $pngs"
}

if [[ -n ${FAZAI_HYPR_TEST_BIN:-} ]]; then
	cp "$FAZAI_HYPR_TEST_BIN" "$work/live.test" # built elsewhere, for an older Hyprland's system
else
	go test -c -o "$work/live.test" "$pkg" || die "compiling $pkg failed"
fi

for test in "${runs[@]}"; do
	case "$test" in
		*/refused) start_session true deny ;;
		*/asked) start_session true ;;
		*) start_session false ;;
	esac
	hyprctl version | head -1 >&2
	log="$sess/test.log"
	status=0
	(
		cd "$pkg"
		FAZAI_LIVE_UI=1 FAZAI_LIVE_PRIVATE=1 FAZAI_LIVE_DIR="$sess/captures" FAZAI_TEST_CAPTURE_DIR="$sess/captures" \
			FAZAI_LIVE_LAYOUT="$layout" FAZAI_LIVE_OUTPUT="$one" GSK_RENDERER=cairo \
			exec timeout --signal=TERM --kill-after=10s 270s dbus-run-session -- \
			"$work/live.test" -test.v -test.count=1 -test.timeout=240s -test.run "^${test/\//\$/^}\$"
	) >"$log" 2>&1 || status=$?
	cat "$log"
	((status == 0)) || { log=""; pngs=0; export_pngs "$test"; die "$test failed (exit $status)"; }
	grep -q -- "--- PASS: $test " "$log" || die "$test did not run and pass"
	log=""
	export_pngs "$test"
	stop_session
	echo "live-hyprland: $test done" >&2
done
