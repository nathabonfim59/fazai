# Command line

Everything the keys and the window do is also a command, so you can bind keys in any compositor or script fazai.

```
fazai daemon [--demo] [--headless]   run the daemon (also what plain `fazai` does)
fazai ctl talk                       start listening, or stop and send if listening
fazai ctl talk start|stop|cancel     start, stop and send, or drop the recording
fazai ctl ask <text>                 send a typed request
fazai ctl show [hud|window|settings] open the capsule's text field, the window, or its settings
fazai ctl show conversations         open the past conversations
fazai ctl cancel                     cancel the current turn
fazai ctl resume                     continue after a pause
fazai ctl new                        start a new conversation
fazai ctl approve | deny             answer the pending approval
fazai ctl yolo on|off|toggle         toggle approvals between yolo (ask for almost nothing) and the default
fazai ctl status                     print the daemon's state as JSON
fazai plugin <command>               install and manage plugins
fazai voice <command>                list voices, get the local voice model or try it
fazai doctor                         check the setup and print fixes
fazai mcp                            the MCP server fazai starts for the selected agent (not for you)
fazai version
```

## The daemon

`fazai daemon` must run inside your Wayland session. It refuses to start without `WAYLAND_DISPLAY`, except with `--demo`.

- `--demo` plays a scripted session with no Hex, agent or compositor protocols needed. Good for seeing the capsule.
- `--headless` prints events as JSON lines instead of drawing the capsule. On macOS it only works together with `--demo`.

Only one daemon runs per user. `fazai ctl` talks to it over `$XDG_RUNTIME_DIR/fazai/fazai.sock`, which only your user can open; set `FAZAI_SOCKET` to use another path.

## Hold to talk

niri can't bind a key release, so the suggested binding is a toggle. sway and Hyprland can bind releases, so there you can hold the keys while you talk. Use these in place of the line that runs `fazai ctl talk`.

sway:

```
bindsym Mod4+Mod1+space exec fazai ctl talk start
bindsym --release Mod4+Mod1+space exec fazai ctl talk stop
```

Hyprland, in `hyprland.lua`:

```lua
hl.bind("SUPER + ALT + space", hl.dsp.exec_cmd("fazai ctl talk start"))
hl.bind("SUPER + ALT + space", hl.dsp.exec_cmd("fazai ctl talk stop"), { release = true })
```

Hyprland up to 0.56, in `hyprland.conf`:

```
bind = SUPER ALT, space, exec, fazai ctl talk start
bindr = SUPER ALT, space, exec, fazai ctl talk stop
```

Up to Hyprland 0.56, let go of Space before Super and Alt. Otherwise Hyprland doesn't run the second command, and fazai goes on listening until you run `fazai ctl talk stop`.

## Status

`fazai ctl status` prints the current state, the conversation, any approval waiting for an answer, the setup checks and the settings as JSON, for status bars and scripts.

## Doctor

`fazai doctor` reads your settings and checks the selected agent CLI. Claude Code is the default. Its doctor check is a login check and does not enforce a minimum version. Codex must be a stable 0.177.4 or newer with a ChatGPT login in its file credential store. OpenCode must be a stable 2.2.6 or newer with a provider account stored by `opencode auth login`. Codex runtime validates strict configuration and fails closed on unsupported options. The accessibility bus, the browser extension and, while it is on, speech are optional warnings. Doctor makes no model call.

## Plugins

`fazai plugin` lists, installs, turns on and off, and removes [plugins](./plugins.md). It also stores their secrets, and sends a message to one from a script. Run it alone to see every command.

## Voice

fazai can read its steps aloud, with a small model on your computer or with the voices of your system. Turn that on in Settings; these commands look after the voices:

```
fazai voice list                     show the voices on this computer
fazai voice download                 get the local voice model
fazai voice remove                   delete it
fazai voice test "text"              say something with it
fazai voice test "text" --wav a.wav  write it to a sound file instead
```

The local model is [Phonon 31M](https://huggingface.co/gradium/phonon-31m-en): 65 MB, English only, Apache 2.0 licence. It comes from huggingface.co, and only when you ask for it. fazai checks every file against a checksum it carries. After that nothing you hear leaves your computer: the program that speaks, `fazai-voice`, has no network code.

The model is kept in `~/.local/share/fazai/voices` (macOS: `~/Library/Application Support/fazai/voices`, Windows: `%LOCALAPPDATA%\fazai\voices`). On Intel and AMD it needs a processor with AVX2, which nearly all since 2015 have. The Linux package, the Windows zip and the macOS app include `fazai-voice`. If you build fazai another way, [build it too](./development.md#voice).

## Yolo

`fazai ctl yolo on` turns approvals off: the agent's steps run without asking, shell commands included. Only what stays after the request still asks: installing a plugin, or giving one a folder. `fazai ctl yolo off` goes back to the default (important steps), and `toggle` flips between the two. The command prints the resulting mode. Taking over still pauses and Esc still cancels; the setting is kept in `settings.json` like any other. When a command that fazai runs asks for `on`, you are [asked in the capsule](./safety.md#commands-that-turn-to-fazai), and Yolo comes on after the request.

While it is on, the capsule stays on screen to remind you.

![The idle capsule with the words Yolo mode](./images/yolo.webp)
