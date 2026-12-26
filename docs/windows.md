# fazai on Windows

The Windows build runs the same agent, tools and approvals as the Linux build, with native Windows code for the screen, input, windows and capsule. fazai itself is pure Go and needs no GTK, MSYS2 or Linux layer. The local voice runs in a small Rust program beside it.

A release has a zip for x64. Unpack it and keep its files together: `fazai.exe` looks for `fazai-voice.exe` in its own folder.

## Build

You need Go 1.27.4 or newer, and PowerShell 7 (`pwsh`) for the release script. The local voice also needs [Rust](https://rustup.rs) and the C++ tools of the Visual Studio Build Tools, which Rust's installer offers. The script runs code from your local checkout, so use one you trust. Run these commands from the root of the checkout.

```powershell
pwsh scripts/windows/build.ps1           # writes bin\fazai.exe and bin\fazai-voice.exe
pwsh scripts/windows/build.ps1 -Check    # also fails if a path of your computer is in the programs
pwsh scripts/windows/build.ps1 -NoVoice  # without the local voice, needs no Rust
```

`-Out <file.exe>` picks another place for the binary, relative to your current folder. `fazai-voice.exe` and the licence notices of both go beside it. Without Rust the script stops and says so, unless you pass `-NoVoice`. For a quick development build, run `go build ./cmd/fazai` with `CGO_ENABLED=0`. That one has no local voice, and no icon or version details in Explorer, which only the script adds.

The examples on this page call `fazai` by name. Put the `bin` folder on your `PATH` for the current PowerShell window first.

```powershell
$env:Path = "$PWD\bin;$env:Path"
fazai version
```

Without that step, run `.\bin\fazai.exe` from the checkout instead. To use `fazai` in every new window, add the full path of `bin` to your user `Path` in Windows settings.

## Set up

1. Install [Hex](https://github.com/anomalyco/hex) for dictation. It has Windows installers for x64 and ARM64, which put `hex` on your `PATH`. fazai runs `hex start` when Hex isn't running.
2. Install an agent CLI and log in to it once, as described in [Get started](./get-started.md#_2-log-in-to-your-agent). Use the Windows account that will run fazai.
3. Start fazai and open [Setup](#the-setup-window), or run `fazai doctor`, to check that everything is there.

`fazai doctor` checks your selected agent, Hex, takeover detection, input, screen capture, UI Automation and the browser extension. It sends no input and makes no model call.

- The agent, Hex, input and capture are required. So is takeover detection, unless you set `need_takeover` to `false`.
- UI Automation and the browser extension are optional, so a problem there is only a warning. If fazai isn't running, the extension's status is unknown.
- If a required check fails, the command exits with a nonzero code.

## Run

Being logged in to an agent is separate from being signed in to Windows, and fazai needs both. Sign in to Windows, start `fazai` from that desktop session and leave it running. It refuses to start as a Windows service, because a service has no desktop to see or click.

Started from Explorer, a browser or a shortcut, fazai closes the console window Windows opens for it and writes its messages to a [log file](#settings-and-data). The window may flash while fazai starts. If the log can't be created, the window stays open, and closing it ends fazai. Started from a terminal, or with `--headless`, fazai keeps using that terminal. To stop fazai, choose **Quit** in the tray menu.

Two shortcuts work in any app. Change or remove them under **Shortcuts** in the [settings window](#the-settings-window).

| shortcut | what it does |
|---|---|
| Ctrl+Alt+Shift+V | Starts listening. Press it again to send, or hold it while you talk and let go to send. |
| Ctrl+Alt+Shift+Space | Opens the [prompt](#the-prompt) to type a request, and closes it again. |

If another app already uses one, the capsule says so when fazai starts. Holding to talk can't work over a window of a program run as administrator: there, press the shortcut twice.

fazai doesn't start when you sign in unless you turn on **Start fazai when I log in**, at the end of the settings window. It adds one entry to your account's Startup apps, and turning it off removes only that. The switch follows a change made in Task Manager.

These commands do the same and more.

| command | what it does |
|---|---|
| `fazai ctl talk` | Starts listening, or stops and sends if it is listening. |
| `fazai ctl talk start`, `stop`, `cancel` | Separate actions for hold-to-talk bindings. |
| `fazai ctl ask <text>` | Sends a typed request. |
| `fazai ctl cancel`, `resume`, `new` | Ends the turn, continues after a pause, or starts a new conversation. |
| `fazai ctl show` | Opens the [settings window](#the-settings-window). |
| `fazai ctl show conversations` | Opens the [conversations window](#the-conversations-window). |
| `fazai ctl show hud` | Opens the [prompt](#the-prompt). |
| `fazai ctl status` | Prints the state, any pending approval and the setup checks as JSON. |
| `fazai ctl approve`, `deny` | Answers the pending approval. Read `pending` in `fazai ctl status` first, since these commands don't show the question. |
| `fazai doctor` | Checks the setup. |

`fazai --demo` plays a scripted session, which is a safe way to see the capsule. `fazai --headless` runs without the capsule and the tray and prints events as JSON lines. The [command line](./cli.md) page has the rest.

## The capsule

The capsule opens at the top of the monitor you're working on, or at the bottom if `hud_edge` says so. That is the monitor with the active window, or with the pointer when no window is active. It stays there until it closes. It shows the same states as on Linux, with dots that move with your voice while fazai listens. If **Animation effects** is off in Windows' accessibility settings, the dots stay still and the capsule fades in and out without growing, and the ring at a click only fades. It follows the monitor's scaling. Its text is in English. Markers can cover a whole screen of up to 8K. On a larger one, fazai doesn't draw those that would need more room.

It never takes keyboard focus. While it is open it takes the mouse, as on Linux, and a finished answer stays as long as the pointer is on it. Clicks go through the idle Yolo marker to the window underneath, and fazai's own clicks go through all of it.

Screen readers can read the capsule, the reply and its buttons by name, and a question is spoken as soon as it appears, with the shortcuts that answer it. A question of several pages says so first, with the shortcut for the next page, and each page tells how to go on. The focus stays in your app, and only your own click or key press answers.

- **Stop** ends a running turn.
- **Allow** and **Deny** answer an approval. **Previous** and **Next** turn its pages when it has more than one.
- **Resume** and **Stop** appear while fazai is paused.
- **Close** dismisses a finished answer.

### Reading the reply

The capsule shows three lines of the reply. **Expand** shows up to twelve, or as many as the screen has room for, and the rest scrolls with the mouse wheel or by dragging the bar at its right. If Windows is set not to scroll inactive windows, use the bar.

Drag over the text to select it. **Copy** takes the selection, or the whole reply when nothing is selected. Ctrl+C doesn't work here, because the capsule never has the keyboard. Letting go of the mouse or leaving the text ends the selection, and fazai puts nothing on the clipboard until you press **Copy**.

An approval always comes first. The reply gets only the room the question and its buttons leave.

Move the mouse or press a key while fazai is thinking or acting and it pauses. Press Esc on your keyboard to cancel whatever fazai is doing. Both need takeover detection to be working, and it reacts only to input that Windows doesn't mark as injected. Input from a remote-control tool that injects it goes unnoticed.

### Approvals

An approval shows the exact text of the step. A long one wraps, and the capsule grows up to the height of the monitor's work area. Text that still doesn't fit is split into pages, and **Allow** becomes available only after every page has been shown.

- **Previous** and **Next** turn the pages.
- Ctrl+Alt+Page Up and Ctrl+Alt+Page Down do the same while a paged approval is on screen, unless another program already uses those keys.
- The mouse wheel also works over one of the capsule's buttons, if Windows sends it there.

To answer from the keyboard, press **Ctrl+Alt+Enter** to allow or **Ctrl+Alt+Backspace** to deny. The buttons show both. They work only while the button is on screen, so a long question has to be read to its last page before it can be allowed, and not in its first half second. A press counts only if you made it on a real keyboard: one sent by another program, the on-screen keyboard included, does nothing. Without takeover detection, or when another app has the shortcut, the button shows no shortcut and takes a click.

A plain Enter never approves a step. The capsule never has the keyboard, so an Enter you meant for another app, just as a question appears, stays there. Taking the keyboard would also take it from the app fazai is working in. Esc still cancels the turn, and with it the question, through takeover detection.

If the text contains unsafe or invisible characters that could disguise it, fazai offers only **Deny**, and you can ask for a simpler step. This check doesn't cover the font, which may lack a glyph for some characters. Deny a step if any part of its text looks wrong or shows as an empty box.

An unanswered approval is denied after two minutes. A click counts only for the question that was on screen when you pressed the button.

## The prompt

Press **Ctrl+Alt+Shift+Space** in any app to open the prompt, a text field near the top of the screen. **Type a request** in the tray menu and `fazai ctl show hud` open it too. If another app already uses the shortcut, close that app and press **Check again** in [Setup](#the-setup-window), or choose other keys in the [settings window](#the-settings-window).

- Enter sends the request, and Shift+Enter starts a new line.
- Esc closes the prompt, as does the shortcut pressed again or a click in another app. Your text is there when you open it again, until fazai quits.
- After sending or Esc, the keyboard goes back to the window you were in.

The prompt doesn't open while fazai is working, and the capsule says why. If fazai starts something else just as you send, your text stays in the prompt.

The agent can't use the prompt, for the same reasons as the [settings window](#the-settings-window). It is left out of screenshots and hidden while fazai clicks or types, and the shortcut does nothing then. fazai doesn't log what you type.

## The tray

The notification area icon opens a menu with these entries.

| entry | what it does |
|---|---|
| **Talk** or **Stop listening** | Starts dictation, or stops and sends. |
| **Type a request** | Opens the [prompt](#the-prompt). |
| **New conversation** | Starts fresh. |
| **Open fazai** | Opens the [settings window](#the-settings-window). |
| **Conversations…** | Opens the [conversations window](#the-conversations-window). |
| **Plugins…** | Opens the [plugins window](#the-plugins-window). |
| **Yolo mode** | Turns approvals off or back on. A check mark shows that it is on. |
| **Pause** or **Resume** | Pauses a running turn or continues it. |
| **Quit** | Stops fazai. |

If Windows can't show the icon, the capsule and `fazai ctl` keep working and your settings stay as they are. fazai tries to add the icon again.

The icon stays in place during screenshots, so it can appear in them. While fazai takes a screenshot, clicks or types, it closes an open menu and ignores clicks on the icon.

### Yolo mode

With Yolo mode on, fazai asks for nothing except installing a plugin or giving one a folder. Shell commands, messages, purchases and deletions all run without your OK, and a mistake or a misleading web page can cost you data or money. It is off until you turn it on, and it stays on across restarts. The capsule shows **Yolo mode** the whole time, even when fazai is idle.

You can turn Yolo mode on only while no request is running. A request counts as running from the start of dictation until it ends, also while fazai is paused or waiting for an approval. During that time fazai refuses, and the wording depends on where you tried.

| from | message |
|---|---|
| `fazai ctl yolo on` or `toggle` | Wait for the current turn to finish before turning on Yolo |
| The tray | Yolo mode can be turned on when fazai is idle. |

You can turn it off at any time.

The tray entry and `fazai ctl yolo on|off|toggle` change the same setting. Turning it off always returns to **Important steps**, including when you had chosen **Every change** before. While takeover detection works, taking over still pauses and Esc still cancels.

## The settings window

**Open fazai** in the tray menu, `fazai ctl show` and `fazai ctl show settings` open it. Opening it again brings the same window forward. It has the fields of the Linux Settings page: agent, model, effort, approvals, takeover detection, follow-up window, language hint, markers, HUD position and theme. Nothing is written until you press **Save**, or Enter in the language or follow-up field. **Discard changes** drops your draft. Closing the window, or pressing Esc, keeps the draft until fazai quits. Esc in a search you have typed clears the search first.

Use Tab, the arrow keys and the Alt shortcuts to move around. The list of models scrolls, and **Search models** filters it by name or ID.

**Theme** sets how the settings, conversations, Setup and plugins windows and the windows of plugins look: like Windows, always light or always dark. On **System** they change as soon as you change the app mode in Windows. The [prompt](#the-prompt) is always dark, like the capsule. In high contrast fazai's own windows always use your own colours, and a plugin's window is light or dark to match them. The file chooser and the tray menu belong to Windows: it has no documented way for an app to choose their look, so they don't follow this setting. On Windows 10 before version 2004 the title bars stay light.

Under **Voice** you choose what reads aloud, and what you see depends on it. The system voice lists the English and Portuguese voices fazai knows to work offline, each language with a button to test its voice, and counts the ones it leaves out. For the local model the window shows its size and source, then **Download**, its progress and **Cancel the download**. The model runs in the program `fazai-voice`, which has to stay in the same folder as `fazai.exe`. Without it the window says so and offers no download. Only your own click or key starts a download. Testing, downloading and removing happen at once; the choices wait for **Save**. Closing the window silences a test, and a download goes on.

Under **Shortcuts**, press **Change…** and then the keys you want. It needs at least two of Ctrl, Alt, Shift and Win, or one with a function key, and says so when another app or fazai itself has the keys. Esc keeps the shortcut you have. **Remove** leaves you without one, and **Save** applies the change.

The agent can't use this window. It is left out of screenshots and of the window list, so the window and element tools can't reach it. While fazai clicks or types, the window is hidden, and it ignores input until that ends. When it comes back it doesn't take the keyboard focus, so it may be behind the window the agent was working in. It has no right-click menus.

## The conversations window

**Conversations…** in the tray menu and at the top of the settings window opens it, and so does `fazai ctl show conversations`. It is the Conversations page of the Linux window: past conversations at the left, and the messages and steps of the selected one beside them. In a narrow window you see one at a time, and **Back** or Esc returns to the list.

Reading an old conversation doesn't continue it. Your next request always goes to the current one, and **New conversation** starts another. **Delete**, or the Delete key on a row, asks first and can't be undone.

A step with a long command or text shows its start. Click **Show more** to open it, or turn on **Show every step in full**. You can select and copy text. New messages come in while you read, without moving the text or your selection.

Tab moves between the parts, and the arrow keys through the list. In the text, Enter on a step opens or closes it. While the caret is in a step with more to show, Tab goes on to a **Show more** button for that step, at the right above the text.

The agent can't use this window, for the same reasons as the settings window.

## The Setup window

**Setup…** at the top of the settings window opens it. It lists what fazai needs and whether it works: your agent and its login, Hex, takeover detection, input, screen capture, UI Automation, the browser extension and speaking aloud. A check that fails says what to do. **Check again** repeats the checks and tries again a shortcut that another app had. The window also shows the shortcuts.

The agent can't use this window either.

## The plugins window

**Plugins…** in the tray menu and at the top of the settings window opens it. It is the Plugins page of the Linux window: a short row for each [plugin](./plugins.md), and a click on its name opens its settings, folders, permissions and commands. Changes apply at once, without a Save button. A field you typed in applies when you press Enter or leave it, and Esc drops what you typed.

Turning on a plugin that didn't come with fazai shows what it may do and asks first. A long list has the button **Show the rest** until all of it was on screen. Page Up and Page Down scroll too. **Add folder…** and **Add file…** open the file dialog of Windows, and not while fazai is working.

The agent can't use this window, for the same reasons as the settings window. fazai closes an open file dialog before it takes a screenshot, clicks or types, and nothing is added.

### Folders for plugins

You can't give a plugin `AppData`, hidden folders such as `.ssh`, `C:\Windows`, `Program Files`, `ProgramData`, the root of a drive or share, or your whole user folder. A plugin can list a folder of one other program itself, such as `AppData\Roaming\app`, and the question before you turn it on then says that passwords may be in there. It can't list `.ssh`, the profile of a browser, the places where Windows keeps passwords, fazai's folders, all of `AppData`, your whole user folder or the root of a drive: that plugin can't be installed. All of this holds whatever the way there: another letter case, a short name such as `PROGRA~1`, a link, a junction, or a drive made with `subst`.

Windows has names for files that say nothing to a person, or that mean another file than they seem to. fazai refuses them for plugins and says why:

- `\\?\C:\…` and `\\.\C:\…`
- `C:folder` and `\folder`, which depend on the current folder or drive
- a name that ends in a dot or a space, and streams such as `file.txt:hidden` or `file.txt::$DATA`
- names of devices, such as `NUL` or `CON.txt`
- shares of this computer, such as `\\localhost\C$`, and `\\wsl.localhost`

Shares of other computers work: `\\nas\photos\2024`. A share is refused when it is on this computer, by whatever name, or when fazai can't tell.

No plugin writes to the `PowerShell` and `WindowsPowerShell` folders in your Documents, to the Start menu with its Startup folder, or to the folder fazai runs from, wherever that is. If you keep `fazai.exe` in Downloads, plugins can't write to Downloads.

## Plugin screens

[Plugins](./plugins.md) show their screens here as on Linux: full screen on the monitor you are working on, in a window, or as a panel in the corner across from the capsule. The keys and the mouse do the same. The capsule and its questions always stay above them.

A full screen takes the keyboard when it opens, and gives it back while fazai works or asks you something. If Windows leaves the keyboard with a window underneath, a click on the screen gives it the keys. Esc closes the screen either way while takeover detection works. That window gets the Esc as well. In a window above the screen or on another monitor, Esc is only that window's. Without takeover detection, Esc needs the keyboard, and the close button always works. Plugin screens are left out of screenshots like the capsule, and fazai's own clicks pass through them.

An animated WebP shows its first frame.

[HTML screens](./plugins.md#html-screens) use the Microsoft Edge WebView2 Runtime, version 125 or later. Windows 11 comes with it, and most Windows 10 computers have it. If it is missing or too old, the settings window says so, and Microsoft offers it for free. The screens are as closed off as on Linux: each one runs in a private browser of its own that can't reach the network, and what it leaves is deleted when it closes. A page can't write to the clipboard; your own copy and paste keys work in it. Each time, fazai first checks that a page can't get out. If one could, it shows no HTML screens and says why. They also stay off when a policy or an environment variable changes how WebView2 runs, because that could open them up.

So far HTML screens have only been tried under Wine, not on a real Windows.

## Differences from Linux

The GTK window is part of the Linux build only. Windows has a native [settings window](#the-settings-window) instead of its Settings page, and you do the other things another way.

| on Linux | on Windows |
|---|---|
| Text field in the capsule | The [prompt](#the-prompt) |
| Settings page in the main window | The settings window. The model list scrolls instead of using pages |
| Plugins page in the main window | The [plugins window](#the-plugins-window) |
| Conversations page | The [conversations window](#the-conversations-window) |
| Setup page | The [Setup window](#the-setup-window) |
| **Open fazai** in the tray | Opens the settings window |
| Enter and Esc in the capsule | The capsule's [buttons](#approvals), and Esc through takeover detection |

`fazai ctl show` and `fazai ctl show window` (or `settings`) open the settings window. `fazai ctl show conversations` opens the conversations window and `fazai ctl show hud` the prompt.

### What replaces what

| need | Linux | Windows |
|---|---|---|
| Screen capture | wlr-screencopy | DXGI Desktop Duplication, with GDI as the fallback |
| Pointer and keys | Wayland virtual input | `SendInput` |
| Window list and focus | niri, sway or Hyprland IPC | Win32 window calls |
| Elements by name | AT-SPI | UI Automation |
| Takeover detection | evdev | Low-level keyboard and mouse hooks |
| Shell for `run_command` | `/bin/sh` | The system's `cmd.exe` |
| Stopping everything a command started | Process group | Job Object |
| Capsule and markers | GTK 4 and layer shell | Layered Win32 windows |
| Plugin screens | GTK 4 and layer shell | Win32 windows that fazai draws itself |

## Settings and data

| what | where |
|---|---|
| Settings | `%APPDATA%\fazai\settings.json` |
| Conversation history | `%LOCALAPPDATA%\fazai\history\` |
| Daemon socket | `%LOCALAPPDATA%\fazai\run\fazai.sock` |
| Messages, when fazai has no terminal | `%LOCALAPPDATA%\fazai\logs\fazai.log`, and `fazai.old.log` before it. Only your account can read them, and each stops at 5 MiB. What you type and ask is not in them. |
| Hex's connection file, which fazai only reads | `%APPDATA%\hex\local-api.json` |
| Temporary agent folders | `%LOCALAPPDATA%\fazai\private\` |

Change settings in the [settings window](#the-settings-window). To edit the file by hand, quit fazai before you edit `settings.json`. Create the file if it isn't there yet, and save it as UTF-8 without a byte order mark. Fields you leave out keep their defaults. [Settings](./settings.md#where-things-are-kept) describes the fields, which are `agent`, `model`, `effort`, `approvals`, `need_takeover`, `continue_within`, `language`, `show_overlay`, `hud_edge`, `talk_shortcut` and `type_shortcut`.

```json
{
  "agent": "claude",
  "approvals": "consequential",
  "hud_edge": "bottom"
}
```

An absolute `XDG_CONFIG_HOME` or `XDG_STATE_HOME` moves the settings or the history, and `FAZAI_SOCKET` moves the socket. If Hex keeps its data elsewhere, set `HEX_APPLICATION_SUPPORT_DIR` to the absolute path of that folder. fazai then looks for `local-api.json` there.

These folders are readable by your account only, apart from Windows itself and administrators. fazai refuses a settings or history path that is a link or that other accounts can open. The socket accepts only programs running as your user.

History holds text and step summaries. Screenshots and audio are never written to disk. You can delete a conversation in the [conversations window](#the-conversations-window).

### Timing trace

To measure real sessions, set `FAZAI_TRACE_DIR` to a folder before you start fazai. Each run then writes a new `fazai-trace-<date>-<time>.jsonl` file there. If that name is taken, it adds a number, as in `-2`. Tracing is off unless you set the variable.

A trace records when each state, step, approval and turn started or ended, which tools ran, whether setup checks passed, and the length, step count and reported cost of each turn. For your requests and the replies it records only the number of characters. It leaves out their words, screenshots, audio, tool arguments, approval text, the text of notices and errors, model names and the values of your settings. Microphone levels, partial transcripts and partial replies aren't recorded at all. It still shows when you used fazai and what kind of steps ran, so treat a trace as sensitive and read it before you share it.

The folder must be on a local drive and private to your account. fazai creates it if its parent folder exists, and refuses an existing folder that others can open. It never changes the permissions of an existing folder. If the disk falls too far behind, fazai drops records and writes how many were lost. If the trace can't start, fazai logs the reason and runs without it. Delete old traces yourself.

## Agents

Claude Code, Codex and OpenCode all work with the logins you already have. fazai finds each CLI in your `PATH`, as an `.exe` or as the `.cmd` file npm installs. It reads the npm file and starts the program it names, so requests never pass through `cmd.exe`.

- **Working folder.** Each session starts in an empty private folder. On Windows these folders are on disk, under `%LOCALAPPDATA%\fazai\private\`, and are removed when the session ends.
- **Codex.** fazai copies your `auth.json` into the session's private folder. The file must be private to your account. After Codex has exited, fazai compares the copy with what it started from. It writes a refreshed login back only if the copy is still private and valid, and your own file still has exactly its original contents. If your file changed or was removed during the session, fazai leaves it alone.
- **OpenCode.** The session gets a private copy of the stored login. Folders left by a crash are cleaned up the next time fazai starts.
- **Processes.** Each agent runs in a Job Object that ends everything it started.
- **Cleanup.** When a session ends, fazai waits up to two seconds for all of its processes to exit before it deletes the private folder. If it can't confirm that they ended, it keeps the folder and reports an error. OpenCode's kept folders are cleaned up when fazai starts again and nothing is using them. Folders kept for Claude Code or Codex stay in `private`. A kept Codex folder can hold a login that was refreshed but not written back, so removing it can lose that login. Before you remove one, quit fazai, check that no agent process is still running, and check that Codex still works from a terminal. If it asks you to log in, run `codex login`.

[Safety and privacy](./safety.md) covers what each agent can reach and what leaves your machine.

## Browser extension

The [browser extension](./browser.md) lets the agent work with elements in the active tab. Register fazai with your browsers first.

```powershell
fazai browser install
fazai browser install --browser edge    # only one browser
```

| `--browser` | registry key under `HKCU\Software` |
|---|---|
| `chrome` | `Google\Chrome\NativeMessagingHosts\com.fazai.browser` |
| `edge` | `Microsoft\Edge\NativeMessagingHosts\com.fazai.browser` |
| `chromium`, `brave`, `helium` | `Chromium\NativeMessagingHosts\com.fazai.browser` |

`all` is the default. Brave and Helium are expected to use Chromium's registration, but this is unverified on real installs.

The command writes one manifest, `%LOCALAPPDATA%\fazai\browser\com.fazai.browser.json`, and points each key at it. It prints everything it wrote and needs no administrator rights. The manifest names the `fazai.exe` you ran, so run the command again after you move that file. The path must be on a local drive and can't contain any of these characters.

```text
% ! " ^ & | < >
```

Then load the `extension` folder beside `fazai.exe` as an unpacked extension; the command prints where it is. `build.ps1` puts it there too. The steps are described in [Load the extension](./browser.md#_2-load-the-extension). In Edge the page is `edge://extensions`. `fazai doctor` shows whether the extension is connected while fazai is running.

To unregister, delete the `com.fazai.browser` keys above and the manifest.

## Screens, input and apps

**Coordinates.** fazai works in physical pixels across all monitors, including ones left of or above the primary. It asks Windows for coordinates that account for each monitor's scaling. A point outside every monitor is an error and nothing is clicked.

**Capture.** fazai asks Windows to leave the capsule and markers out of screenshots. Where Windows can't, fazai hides them first. If it can't confirm either, it takes no screenshot. During fazai's own clicks, typing and key presses, the capsule's buttons are switched off and the pointer passes through. They stay off for 0.15 seconds more, because Windows gives a click to the window that is there when the program under it reads the click. A program that takes longer than that may miss a click made under the capsule; the capsule itself never acts on it. An open file chooser of the Plugins window is closed first, for a screenshot too. If it doesn't close within 10 seconds, that action fails, and fazai neither clicks nor takes the screenshot.

**Typing.** Text is entered as Unicode, whatever your keyboard layout.

**Commands.** `run_command` runs one line through the system's `cmd.exe`, in your user folder. AutoRun commands are skipped. The whole command line can be at most 8191 UTF-16 code units, which includes the full path of `cmd.exe`, its switches, the quotes and the command itself. Programs it leaves in the background [end with it](./tools.md#what-a-command-leaves-behind). Work it hands to another service doesn't: a scheduled task, a Windows service, or a process started through WMI (`schtasks`, `sc`, `wmic`) goes on after the command and its time limit.

**PowerShell.** `run_command` has a second shell, `shell: "powershell"`, which is Windows PowerShell 5.1.

- The approval names the shell and shows the text exactly as it runs, on several pages when it's long. **Allow** comes after the last page.
- PowerShell reads curly quotes (`‘ ’ ‚ ‛ “ ” „`) and long dashes (`– — ―`) as plain ones, so a text can end where it doesn't seem to. A command with one of these ten characters is refused before you are asked, and the agent is told which.
- No profile is loaded, and modules come only from Windows' and Program Files' PowerShell folders, not from your Documents. Your execution policy stays as it is.
- fazai adds a line before the text, for UTF-8 output and the module folders, and one after it, which passes the exit code on.
- A command that isn't built into Windows makes PowerShell read the installed modules first, and a misspelled one makes it read all of them. With 600 modules that took 6 seconds in our tests, and 21 with the large `AWSPowerShell` among them. Loading a module takes time too, 17 seconds for `Az.Accounts`. So a script may run for two minutes, unless the agent asks for another limit. If the time runs out, fazai says that this may be why.
- fazai doesn't judge what a command does. PowerShell can build code from pieces or fetch it, and then the approval shows only the command that does so.

**Apps.** `launch_app` takes a program name such as `notepad`, or a Store app ID. Paths, arguments and scripts are refused. The approval names the file that will run, and nothing starts if that name points to another file by then.

### Limits

- The lock screen and administrator prompts are out of reach, since Windows shows them on a separate desktop.
- Windows can block input to programs running as administrator. The step then fails with an error.
- Windows can refuse to bring a window to the front. fazai checks and reports it.
- Games and custom-drawn apps often expose few elements to UI Automation. fazai works from screenshots there.
- When an app marks a field as a password, fazai doesn't read its contents through UI Automation. A password shown in plain text on screen can still appear in a screenshot.

- If Desktop Duplication isn't available, as can happen in Windows Sandbox, fazai captures through GDI and tries Desktop Duplication again later.
- The Windows build has been tested on Windows Server 2025 with a basic display. It hasn't been tested yet on a Windows 11 desktop with a graphics card.

## Development

Windows code lives beside the Linux code. [Keeping Linux and Windows in step](./windows-sync.md) explains the split and how to bring changes across.

| area | code |
|---|---|
| Capture, input, windows | `internal/desktop/win32` |
| UI Automation | `internal/desktop/uia` |
| Takeover hooks | `internal/takeover/hook_windows.go` |
| Capsule, overlay and tray | `internal/ui/winhud` |
| Settings window | `internal/ui/winhud/settingswin_*.go` and `settings_voice.go`, with the rules shared with Linux in `internal/ui/settings` |
| Conversations window | `internal/ui/winhud/convs_*.go`, with the page itself in `internal/ui/conversations/pane.go` and `transcript.go` |
| Prompt | `internal/ui/winhud/prompt_*.go`, with the rules shared with macOS in `prompt_rules.go` |
| Setup window | `internal/ui/winhud/setup_windows.go`, with the page itself in `internal/ui/setup/pane.go` |
| Plugins window | `internal/ui/winhud/plugins_*.go`, with the page itself in `internal/ui/plugins/pane.go` |
| Plugin screens | `internal/ui/winhud/stage_*.go`, with the rules shared with Linux in `internal/ui/stage/kit` |
| Private files, jobs, clipboard | `internal/winsys` |
| Wiring | `cmd/fazai/*_windows.go` |

### Tests

`go vet ./...` and `go test ./...` run on Windows with `CGO_ENABLED=0`. Tests that send input or show the live capsule skip themselves there. CI runs them on every pull request, along with the script tests and a release build with `-Check`. From Linux, `make cross` vets the Windows build without running it.

Under Wine 11 the tests of `internal/plugin` differ from Windows in this: a drive made as `subst` does opens nothing; there are no shares of the computer itself; `os.Root` follows junctions, which the check of the opened file then stops, with an empty file left behind; a folder exchanged with a link many times can't be opened any more; and short names stay in the path of an opened file. Judge those by CI.

**Seen once under Wine: a capsule that ignored the mouse.** In one Wine session none of the capsule's buttons took a click or a hover until fazai was started again. It didn't come back in 250 later starts, and its cause wasn't found. fazai's side looked right: the button windows had the extended style `0x8080088` (layered, topmost, tool window, no activation, and not `WS_EX_TRANSPARENT`, 0x20), no window region, and no guard was held. In a fresh Wine prefix another program's window, perhaps Wine's own setup, once lay over two of them. If you see it, check first which window `WindowFromPoint` gives at the button, before you restart. Two cases look like it and are meant: **Allow** ignores the first half second of a question, and a click that lands as one of fazai's own clicks ends is dropped.

Tests that click, type or take focus run in Windows Sandbox.

```powershell
pwsh scripts/windows-sandbox/run.ps1
```

You need PowerShell 7, Go, and Windows Sandbox with its `wsb` command. Close any open sandbox first. The script does the following.

1. It builds a fixed list of test programs into a new folder.
2. It starts a fresh sandbox with networking, clipboard sharing and device redirection off. The test programs are mapped read-only, and only a results folder is writable.
3. It checks inside the sandbox that it really is one, then runs the tests.
4. It stops the sandbox it started, removes the test programs and keeps the logs.

The run fails if any listed test fails, is skipped or leaves no result. `-Out` picks an existing local folder for the results, and `-TimeoutMinutes` accepts 5 to 90, with 30 as the default.

The project also maintains disposable virtual machines for these tests. Tests that send input need two things, the `FAZAI_LIVE_WIN32_INPUT=1` opt-in and one of these two environments. They skip if either is missing. The sandbox script sets the opt-in inside the sandbox.

`FAZAI_LIVE_WIN32=1` is a separate opt-in for tests that read the real desktop or install input hooks. Use it only on a disposable Windows machine.
