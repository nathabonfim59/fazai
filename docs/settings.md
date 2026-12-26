# Settings

Change settings on the Settings page of the fazai window (`fazai ctl show window`). Edits are a draft until you press **Save**; then they apply at once, including the capsule's position. **Discard changes** goes back to what was saved.

![The Settings page, with agent, model and effort](./images/settings-dark.webp "The top of the Settings page. Approvals, dictation and screen settings are below.")

![The Approvals settings: ask before, and require takeover detection](./images/approvals-dark.webp "When fazai asks, and whether it needs to notice you taking over.")

## What you can set

| setting | default | what it does |
|---|---|---|
| **Agent** | Claude Code | Which agent CLI does the work: Claude Code, Codex or OpenCode. Empty or `claude` means Claude Code. |
| **Model** | The default model | A model name for the selected agent. Empty uses the default described in [Agent, model and effort](#agent-model-and-effort). OpenCode model names are `provider/model`. An explicit effort variant can be written `provider/model#variant`. |
| **Effort** | Default | How long the agent thinks before acting: Low, Medium, High, X-high or Max. Empty uses the CLI default. |
| **Ask before** | Important steps | When to stop for your OK. See [Approvals](./using.md#approvals). Commands always ask, unless yolo is on (`fazai ctl yolo on`). |
| **Require takeover detection** | on | Act only while fazai can tell when you touch the mouse or keyboard. Turn off only if you can't join the `input` group. On macOS it is always on. |
| **Language hint** | Hex's setting | Passed to Hex for dictation, like `pt-BR`. |
| **Follow-up window** | 3m | Requests within this time continue the same conversation. Write it like `3m` or `90s`; `0s` makes every request a new conversation. |
| **Show markers and annotations** | on | The ring before each click, and the circles, arrows and labels the agent draws to point things out. |
| **HUD position** | Top | The edge of the screen the capsule appears on. |
| **Theme** | System | How fazai's windows look: like your desktop, always light or always dark. The capsule is always dark. |
| **Custom HTML screens** | off | Lets plugins and the agent show pages they wrote themselves. Needs WebKitGTK 6 on Linux and the WebView2 Runtime on Windows. See [Plugins](./plugins.md#html-screens). |
| **Talk** shortcut | Ctrl+Alt+Shift+V | On Windows and macOS: starts and stops listening from any app. On Linux your compositor has the shortcuts, and Settings shows niri bindings to copy. |
| **Type a request** shortcut | Ctrl+Alt+Shift+Space | On Windows and macOS: opens and closes the prompt from any app. |
| **Start fazai when I log in** | off | Starts fazai with your session. It acts at once, without **Save**, and isn't kept in `settings.json`: the switch shows what the system has. On Linux it enables the systemd user service. It never changes a service or entry that you made yourself. |
| **Say what fazai is doing** | off | Reads the capsule's steps aloud, in English. See [Speaking aloud](#speaking-aloud). |
| **Read the start of the answer** | off | Reads the first sentence of each answer aloud, in English or Portuguese. |
| **Voice engine** | Not chosen | What speaks: the local model or the voices of your system. |
| **English voice**, **Portuguese voice** | The engine's default | Which voice reads each language. |
| **Speed**, **Volume** | 100%, 80% | How fast (50 to 200%) and how loud (1 to 100%) fazai speaks. |

## Speaking aloud

fazai can say what it is doing and read the start of its answers. Both are off by default, each has its own switch, and everything stays on this computer. Nothing is spoken until you choose a voice engine.

Once you choose one, Settings shows its voices, with **Test** to hear them, or the reason it can't speak. The local model is downloaded only when you press **Download**; its size and source are shown first, and you can cancel or remove it. It also needs the program `fazai-voice`, which only the Linux package includes. On Windows and macOS choose the system voice, unless you [build `fazai-voice`](./development.md#voice) yourself.

- Speech never falls behind the screen: when steps come quickly, fazai skips to the newest one. It says that it is looking at the screen once per request, and an approval interrupts everything else.
- An answer is read only when fazai can tell that it is in English or Portuguese and the engine has a voice for that language. The language hint decides when the words don't.
- fazai never switches to another engine by itself. If yours stops working, fazai restarts it once, then says so in the capsule and stays silent until your next request.
- The engine is unloaded 30 seconds after a request ends.

[Safety and privacy](./safety.md#what-can-be-heard) lists what is never read aloud.

## Agent, model and effort

Claude Code is the default agent. Codex uses a ChatGPT login stored in Codex's file credential store. OpenCode uses a provider account stored by `opencode auth login`. [Get started](./get-started.md#_2-log-in-to-your-agent) has the exact login and version requirements.

Model names belong to one agent. Switching the agent in the window clears the saved model instead of carrying a name from one CLI into another.

### Which models are listed

The model list contains only entries for which fazai has positive evidence of image input. fazai works from screenshots, so unknown capabilities are left out rather than guessed.

- **Claude Code** has no model-listing command. The list is its documented portable aliases: `opus`, `sonnet`, `haiku` and `fable`. None is marked as the default because the CLI doesn't report one.
- **Codex** entries come from the catalog bundled with the installed CLI, filtered to visible entries whose input modalities include images. That catalog is picker evidence, not proof that your account can use the model. When a session starts, fazai checks Codex's live provider catalog and accepts the effective model only when that catalog shows image input. If a requested model isn't usable there and the live catalog positively identifies one image-capable default, that default is used before the first paid turn and the capsule says so. Without such a default, startup fails.
- **OpenCode** entries are the installation's `provider/model` list intersected with fresh [models.dev](https://models.dev/) metadata. An entry is included only when that metadata positively says the model accepts images. The first entry is marked Default. An explicit `provider/model` is checked against this catalog when a session starts. For `provider/model#variant`, the `provider/model` base is checked. If the catalog loads successfully but omits that model, fazai may try one other listed model before any action. If no listed model is available, startup ends with a clear error.

A missing model is not proof that the model is invalid or that your account lacks it. For OpenCode it means only that image input isn't positively verified. A listed model is positive evidence of image input, not a guarantee of vision support or account access. Prefer a listed model, or leave **Model** empty to use the model marked Default (for OpenCode, the first listed vision model, so fazai never runs a model that can't see the screen).

OpenCode's list needs the network request for models.dev metadata. If you are offline, the request times out or the metadata is missing, too large or malformed, the list fails with “image-capable models cannot be verified” instead of guessing. Because startup uses the same positive evidence, that failure also stops an OpenCode session from starting. It is not proof that your account or the model itself is down. It means image input could not be verified.

### Empty models and stale choices

Leave **Model** empty unless you know you want another one. For Claude Code and Codex, empty means the CLI's own default, subject to the vision checks above. For OpenCode, empty means the first entry marked Default in the positive-image catalog, chosen by fazai rather than OpenCode's unverified CLI default.

A saved model can go stale after an update, an account change or an edit to `settings.json`. For Claude Code and Codex, absence from a picker catalog is not proof of that. OpenCode checks the explicit base before any `#variant` against its positive catalog. A catalog or metadata error stops startup before any action.

Only when the backend positively verifies before the turn acts that the requested model isn't available does fazai substitute another model and show a notice. Claude Code and Codex use the CLI default, as in `The model "old-model" isn't available; using Claude's default model`. OpenCode tries one other listed `provider/model` base instead of its CLI default. If no listed model with positive image evidence remains, the turn fails with a clear error. Ambiguous startup, network or provider failures are reported as errors rather than silently retried on another model.

### Effort

The valid values are Low, Medium, High, X-high and Max (`low`, `medium`, `high`, `xhigh` and `max` in `settings.json`). Empty is the CLI default. Claude Code receives the selected value as its `--effort` flag. Codex and OpenCode apply it only when the live selected model advertises exactly that level. For OpenCode, when the live model advertises the variant after `#` in an explicit `provider/model#variant`, that variant takes precedence over the separate **Effort** setting. An unsupported variant is ignored, so a supported effort can still apply. An unsupported effort itself is never replaced with another level.

## Where things are kept

| what | where |
|---|---|
| settings | `~/.config/fazai/settings.json` (or `$XDG_CONFIG_HOME/fazai`) |
| conversation history | `~/.local/state/fazai/history/` (or `$XDG_STATE_HOME/fazai`), one JSON file per conversation |
| plugins, their data and secrets | `~/.local/state/fazai/plugins/` |
| daemon socket | `$XDG_RUNTIME_DIR/fazai/fazai.sock` |

These are the Linux paths. [Windows](./windows.md#settings-and-data) and [macOS](./macos.md#settings-and-data) have their own.

History holds your requests, the agent's answers and a one-line summary of each step. It never holds screenshots or audio. Delete conversations from the Conversations page, or remove the folder.

`settings.json` is written by the window; you rarely need to edit it. If you do, stop the daemon first. When you weaken `approvals` or `need_takeover` this way, turn on `allow_html`, or change `agent` or `model`, fazai asks you once at its next start whether that was you, and keeps the earlier setting until you say yes. Without an answer it asks again at the start after that. The first start after an update from a version that kept no copy of these settings asks the same about `approvals`, `need_takeover` and `allow_html` where they are weaker than the defaults, and takes the agent and model as they are. Fields you leave out keep their defaults, and if fazai can't read the file it reports the problem and runs with the defaults. The field names are `agent` (`claude`, `codex` or `opencode`, with empty meaning `claude`), `model`, `effort`, `approvals` (`consequential`, `everything`, `nothing` or `yolo`), `need_takeover`, `language`, `continue_within` (in nanoseconds), `show_overlay`, `hud_edge` (`top` or `bottom`), `theme` (`light` or `dark`, with empty following the desktop), `allow_html`, `talk_shortcut` and `type_shortcut` (such as `ctrl+alt+shift+v`, `off` for none, with empty meaning the default; Windows and macOS only), `speak_steps`, `speak_replies`, `speak_engine` (`local` or `system`, with empty meaning not chosen), `speak_voice_en`, `speak_voice_pt`, `speak_speed` (50 to 200, with 0 meaning 100) and `speak_volume` (1 to 100, with 0 meaning 80).

## Environment

| variable | effect |
|---|---|
| `FAZAI_SOCKET` | Use another socket path for the daemon and `fazai ctl`. Handy for a second, test instance. |
| `FAZAI_DEBUG=1` | Let GTK and GLib messages below warning level through to the log. |
| `G_MESSAGES_DEBUG=all` | Also needed for debug lines from GLib's named domains. |

For the systemd unit, add them with `systemctl --user edit fazai`:

```ini
[Service]
Environment=FAZAI_DEBUG=1
Environment=G_MESSAGES_DEBUG=all
```

and read the log with `journalctl --user -u fazai -f`.
