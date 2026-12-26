# fazai on macOS

The macOS build runs the same agent, tools and approvals as the Linux build, with native code for the screen, input, windows and capsule. macOS support is in beta, for macOS 14 or newer on Apple silicon and Intel. Read [what hasn't been tested](#not-tested-yet) before you rely on it.

Two parts depend on your Mac.

- **Voice** needs [Hex](https://github.com/anomalyco/hex), which needs Apple silicon and macOS 15. On an Intel Mac, or on macOS 14, you type your requests.
- **OpenCode** isn't supported, because it saves screenshots to disk. Use Claude Code or Codex.

## Build

You need Go 1.27.4 or newer, [Rust](https://rustup.rs) and Apple's Command Line Tools (`xcode-select --install`). Rust builds the local voice, for both processors: `rustup target add x86_64-apple-darwin aarch64-apple-darwin`. Xcode isn't needed. The script runs code from your local checkout, so use one you trust.

```bash
scripts/macos/build.sh                  # writes dist/macos/Fazai.app and a zip of it
scripts/macos/build.sh --out <folder>   # another place, relative to your current folder
scripts/macos/build.sh --no-voice       # without the local voice, needs no Rust
```

Without Rust the script stops and says so, unless you pass `--no-voice`.

The app runs on both processors. Move `Fazai.app` to your Applications folder before you open it, and keep it there. macOS doesn't list an app in a temporary folder such as `/tmp` under **Privacy & Security**, so you couldn't give it permissions.

Without a certificate the app gets an ad-hoc signature. It isn't notarized, so macOS blocks a copy that came through a browser or a message. If you trust where it came from, try to open it once, then choose **Open Anyway** under **Privacy & Security** in System Settings. An app you built on the same Mac opens normally.

### Rebuilding and permissions

macOS ties the permissions below to the app's signature. An ad-hoc signature changes with every build, so macOS can forget them after you rebuild or update, even while System Settings still shows them turned on. If that happens, remove Fazai from each list with the minus button, open it again and allow it again.

A certificate that stays the same should avoid this. If you have a code signing certificate in your keychain, name it.

```bash
FAZAI_SIGN_IDENTITY="My certificate" scripts/macos/build.sh
```

`codesign` then uses the certificate, and macOS may ask you to allow that. The script never reads or changes a keychain itself.

## Set up

1. Install [Hex](https://github.com/anomalyco/hex) if your Mac can run it. fazai runs `hex start` when Hex isn't running, and also finds the command inside `/Applications/Hex.app`.
2. Install Claude Code or Codex and log in to it once, as described in [Get started](./get-started.md#_2-log-in-to-your-agent).
3. Open Fazai from your Applications folder. It lives in the menu bar and has no Dock icon.
4. Give it the [permissions](#permissions) it needs, then quit and open it again.
5. Check the setup with `fazai doctor`.

The command line program is inside the app. To call it by name in a terminal, add its folder to your `PATH`.

```bash
export PATH="/Applications/Fazai.app/Contents/MacOS:$PATH"
fazai doctor
```

An app opened from Finder doesn't see the `PATH` of your terminal. fazai also looks for the agent in the usual install folders, such as `/opt/homebrew/bin`, `/usr/local/bin` and the ones in your home folder.

Start fazai as an app, not by running `fazai` in a terminal. macOS gives permissions to the program that started another one, so from a terminal they would go to the terminal and everything you run in it.

### Permissions

macOS asks for each of these separately. You find them in System Settings, under **Privacy & Security**.

| permission | why fazai needs it |
|---|---|
| **Screen Recording** (**Screen & System Audio Recording** on newer versions) | To take the screenshots the agent works from, and to read window titles. fazai records no audio. |
| **Accessibility** | To click and type, bring windows to the front, and read buttons and fields by name. |
| **Input Monitoring** | To notice when you use your mouse or keyboard, so it can pause. It never records what you type. |

fazai asks for a permission only when you choose to, never on its own or because the agent wants it. Without Screen Recording or Accessibility it can't work. Without Input Monitoring it doesn't act, because it couldn't stop when you take over. **Require takeover detection** can't be turned off on macOS. macOS applies Screen Recording only after fazai starts again.

These permissions are broad. An app that has them can see your screen and control your Mac, and macOS may treat a command you approved as part of fazai. Read a command before you allow it.

macOS may also ask whether fazai can use your Desktop, Documents or Downloads folder. That comes from an approved command that reaches into the folder.

`fazai doctor` changes nothing and never asks for a permission. macOS answers a check run in a terminal for the terminal, so it can differ from what the app has. `fazai ctl status` shows the checks of the running app.

### Start at login

Turn on **Start fazai when I log in** in the setup part of the settings window. It is off until you do, and works when you opened Fazai from your Applications folder. It adds Fazai to **Login Items** in System Settings, and the switch follows a change made there. If macOS has turned it off, the window says so: allow Fazai under **Login Items**.

## Talk and type

Two shortcuts work in any app. Change or remove them under **Shortcuts** in the settings window, which says when macOS or another app already uses the keys you press.

| shortcut | what it does |
|---|---|
| Control-Option-Shift-V | Starts listening. Press it again to send, or hold it while you talk and let go to send. Needs Hex. |
| Control-Option-Shift-Space | Opens the text prompt, and closes it again. |

A letter means its place on a US keyboard. VoiceOver also uses Control-Option, so choose other keys if you use it.

You can also use the menu bar icon, or bind a key to one of these commands with a tool of your choice.

| command | what it does |
|---|---|
| `fazai ctl talk` | Starts listening, or stops and sends if it is listening. Needs Hex. |
| `fazai ctl ask <text>` | Sends a typed request. |
| `fazai ctl cancel`, `resume`, `new` | Ends the turn, continues after a pause, or starts a new conversation. |
| `fazai ctl show conversations` | Opens the [conversations window](#the-conversations-window). |
| `fazai ctl status` | Prints the state, any pending approval and the setup checks as JSON. |
| `fazai ctl approve`, `deny` | Answers the pending approval. Read `pending` in `fazai ctl status` first, since these commands don't show the question. |
| `fazai doctor` | Checks the setup. |

The [command line](./cli.md) page has the rest.

The capsule shows the same states as on Linux, with dots that move with your voice while fazai listens. With **Reduce motion** on in the accessibility settings, they stay still and the capsule fades in and out without growing, and the ring at a click only fades. It opens on the display with the keyboard focus and stays there until it closes. It stays clear of the menu bar and the camera housing, appears on every Space and never takes the keyboard from your app. A finished answer stays as long as the pointer is on the capsule. fazai hides the capsule and its markers before each screenshot. If it can't confirm that they are gone, it takes no screenshot.

Screen readers can read the capsule, the reply and its buttons by name with VoiceOver, and a question is spoken as soon as it appears, with the shortcuts that answer it. A question of several pages says so first, with the shortcut for the next page, and each page tells how to go on. The focus stays in your app, and only your own click or key press answers.

The capsule shows three lines of fazai's reply. **Expand** shows up to twelve, or as many as the screen has room for. Scroll the rest, or drag the bar at its right. Drag over the text to select it, and press **Copy** to take the selection, or the whole reply when nothing is selected. Command-C doesn't work here, because the capsule never has the keyboard. An approval and its buttons always stay in sight, however long the reply is.

When fazai asks before a step, click a button, or press **Control-Option-Return** to allow or **Control-Option-Delete** to deny. The buttons show both. They work only while the button is on screen, so a long question has to be read to its last page before it can be allowed, and not in its first half second. A press counts only if you made it on a real keyboard, not if another program sent it. A plain Return never approves a step.

Move the mouse or press a key while fazai is working and it pauses at once. Press Esc to cancel. fazai refuses to act while it can't watch for this, which includes the lock screen and any time an app hides the keyboard from others (Secure Input, as in password fields).

## Voices in the settings window

Under **Voice** you choose what reads aloud, and what you see depends on it. The system voice lists the English and Portuguese voices fazai knows to work offline, each language with a button to test its voice, and counts the ones it leaves out. For the local model the window shows its size and source, then **Download**, its progress and **Cancel the download**. The model runs in the program `fazai-voice`, which is inside the app. Without it the window says so and offers no download. Only your own click or key starts a download. Testing, downloading and removing happen at once; the choices wait for **Save**. Closing the window silences a test, and a download goes on.

## The theme

**Theme** in the settings window sets how fazai's windows look, with the text prompt and the file chooser: like your Mac, always light or always dark. On **System** they follow the appearance in System Settings as it changes. With **Increase contrast** on in Accessibility, the look stays the same and its text turns black or white. Windows of plugins get stronger outlines too. The capsule is always dark.

## The conversations window

**Conversations…** in the menu bar icon's menu and at the top of the settings window opens it, and so does `fazai ctl show conversations`. It is the Conversations page of the Linux window: past conversations at the left, and the messages and steps of the selected one beside them. In a narrow window you see one at a time, and **Back** or Esc returns to the list.

Reading an old conversation doesn't continue it. Your next request always goes to the current one, and **New conversation** starts another. **Delete**, or the Delete key on a row, asks first and can't be undone.

A step with a long command or text shows its start. Click **Show more** to open it, or turn on **Show every step in full**. You can select and copy text. New messages come in while you read, without moving the text or your selection.

With the keyboard in the text, the Left and Right arrow keys select the previous or next **Show more**, and Return presses it. Tab goes on to a button that does the same for that step, at the right above the text.

The arrow keys move through the list. In the text they scroll, like Page Up, Page Down, Home and End. fazai hides the window before it takes a screenshot, clicks or types.

## The plugins window

**Plugins…** in the menu bar icon's menu and at the top of the settings window opens it. It is the Plugins page of the Linux window: a short row for each [plugin](./plugins.md), and a click on its name opens its settings, folders, permissions and commands. Changes apply at once. A field you typed in applies when you press Return or leave it, and Esc drops what you typed.

Turning on a plugin that didn't come with fazai shows what it may do and asks first. A long list has the button **Show the rest** until all of it was on screen. **Add folder…** and **Add file…** open the file chooser of macOS, and not while fazai is working. fazai hides the window, and closes an open chooser, before it takes a screenshot, clicks or types.

No plugin gets `~/Library`, apart from iCloud Drive and other cloud folders in it, nor hidden folders, `/System`, `/Library` or `/Applications`. Upper case, the two ways to write an accent, `/private` and `/System/Volumes/Data` make no difference: fazai compares the folders themselves. That is about folders you give. A plugin can list a folder of one other program itself, such as `~/Library/Application Support/App`, and the question before you turn it on then says that passwords may be in there. It can't list the keychains, the profile of a browser, fazai's folders or all of `~/Library`: that plugin can't be installed. No plugin writes to `LaunchAgents`, to `~/Library/Services` and the like, or into Fazai.app, wherever that is.

To reach the buttons with Tab, turn on **Keyboard navigation** in System Settings, under **Keyboard**.

## Plugin screens

[Plugins](./plugins.md) show their screens here as on Linux: full screen on the display you are working on, in a window, or as a panel in the corner across from the capsule. The keys and the mouse do the same. The capsule and its questions always stay above them.

A full screen takes the keyboard without making fazai the active app, and gives it back while fazai works, asks you something, or has its text field open. If another app keeps the keyboard, Esc still closes the screen, and that app gets the Esc as well. While you work in an app on another display, Esc is only that app's. fazai hides plugin screens before each screenshot.

[HTML screens](./plugins.md#html-screens) use the WebKit that comes with macOS, so there is nothing to install. They are as closed off as on Linux. If fazai can't close WebKit off that way on your macOS version, it shows no HTML screens and says why.

An animated WebP shows its first frame.

## Agents

fazai uses the login you already have.

- **Claude Code** keeps its login in the macOS keychain. Claude Code reads it, and fazai never does. fazai starts Claude Code so that it doesn't save the session.
- **Codex** needs the file login described in [Get started](./get-started.md#codex). fazai links to your `auth.json` and never copies it.
- **OpenCode** is refused with a message that says why.

### Codex and the disk

Linux gives Codex a folder in memory. A normal macOS user has no such place, so its session folder is on disk, under `~/Library/Caches/fazai/private/`. Only your account can open it. fazai removes it when the session ends, and clears what a crash left behind the next time it starts.

fazai still writes no screenshot there, and stops Codex from doing so.

- The session isn't saved, and fazai refuses to go on if Codex says otherwise.
- Codex normally copies its internal log to a database. It leaves screenshots out, but fazai doesn't rely on that. It keeps the database from being created, and checks that before the first request.
- fazai accepts only Codex versions whose code was read for this, now 0.177.4 up to 0.179. It refuses a newer one until someone has checked it.

This was established by reading Codex's source, not by watching a real session. macOS can also move memory to its swap file, which it encrypts.

## Browser extension

The [browser extension](./browser.md) lets the agent work with elements in the active tab. Register fazai with your browsers first, from the copy in your Applications folder.

```bash
fazai browser install
```

Browsers don't open folders inside an app easily, so copy the extension out before you load it as described in [Load the extension](./browser.md#_2-load-the-extension).

```bash
cp -R /Applications/Fazai.app/Contents/Resources/extension ~/fazai-extension
```

[Register the native host](./browser.md#_1-register-the-native-host) lists the files this writes on macOS. Run `fazai browser install` again if you move the app, and copy the extension again after an update.

## Settings and data

| what | where |
|---|---|
| Settings | `~/Library/Application Support/fazai/settings.json` |
| Conversation history | `~/Library/Application Support/fazai/history/` |
| Daemon socket | `~/Library/Application Support/fazai/run/fazai.sock` |
| Hex's connection file, which fazai only reads | `~/Library/Application Support/hex/local-api.json` |
| Messages, when fazai has no terminal | `~/Library/Logs/fazai/fazai.log`, and `fazai.old.log` before it. Only your account can read them, and each stops at 5 MiB. What you type and ask is not in them. |
| Codex session folders, only while in use | `~/Library/Caches/fazai/private/` |

To edit the settings by hand, quit fazai first. [Settings](./settings.md#where-things-are-kept) describes the fields. An absolute `XDG_CONFIG_HOME` or `XDG_STATE_HOME` moves the settings or the history, and `FAZAI_SOCKET` moves the socket.

History holds text and step summaries. Screenshots and audio are never written to disk. You can delete a conversation in the [conversations window](#the-conversations-window).

To uninstall, quit fazai and delete the app and the folders above that belong to fazai. Remove the [browser files](./browser.md#uninstall) and the entries in **Privacy & Security** too.

## What replaces what

| need | Linux | macOS |
|---|---|---|
| Screen capture | wlr-screencopy | ScreenCaptureKit |
| Pointer and keys | Wayland virtual input | `CGEvent` |
| Window list and focus | niri, sway or Hyprland IPC | Window list and Accessibility |
| Elements by name | AT-SPI | Accessibility |
| Takeover detection | evdev | A listen-only event tap |
| Clipboard | `wl-clipboard` | The system clipboard |
| Shell for `run_command` | `/bin/sh` | `/bin/sh` |
| Capsule and markers | GTK 4 and layer shell | AppKit panels |
| Plugin screens | GTK 4 and layer shell | AppKit windows that fazai draws itself |

`launch_app` takes an app name such as `Safari`, or its identifier such as `com.apple.Safari`. Paths and arguments are refused. Shortcuts follow your current keyboard layout.

## Not tested yet

The macOS build was written on one Intel Mac with macOS 26 and a single screen. Its automatic tests use stand-ins for the parts that see or control the screen. The beta was built and tested on that Mac, and its demo was tried by hand there. The real sessions below ran on a slightly older build. These still need a check on a real desktop.

- The voices in the settings window. That code was written without a Mac and has not been compiled or run on one yet.
- The conversations window. Its code was written without a Mac: it has not been compiled or run on one yet.
- The local voice, `fazai-voice`. Its code was only checked and linked on Linux, against stand-ins for Apple's libraries.
- The theme in the windows, the text prompt and the file chooser. That code was written without a Mac and has not been compiled or run on one yet.
- The plugins window and its file chooser. Their code was written without a Mac: it has not been compiled or run on one yet.
- Scrolling, selecting and copying fazai's reply in the capsule. That code was written without a Mac too, and has not been compiled or run on one yet.
- The capsule with VoiceOver, for the same reason.
- The capsule's moving dots, and how it opens, grows and fades. Their code was written without a Mac and has not been compiled or run on one yet.
- Plugin screens. Their code was written without a Mac: it has not been compiled or run on one yet.
- HTML screens, and that nothing gets out of one. Their code was written without a Mac too. The test for it, below, has never run.
- That no page writes to the clipboard. fazai steps in where WebKit asks for the clipboard, inside fazai's own process. That WebKit asks there is known only from reading its source, not from a run. The same test clicks through every way a page could write, then copies and pastes with the user's keys, and copies as fazai itself.
- The shortcuts to talk, to type and to answer, and the control that records them. Their code was written without a Mac: it has not been compiled or run on one yet. That includes whether the watch for your own key presses sees a key that is also a shortcut; without that, only the buttons answer.
- Starting at login and the log file. Their code was written without a Mac: it has not been compiled or run on one yet.
- Everything on Apple silicon. The app is built for it, and no one has run it there.
- macOS 14, 15 and 27, and Macs with a camera housing.
- Several screens, screens with different scaling, and apps in full screen.
- Long sessions and other apps. On that Mac, Claude Code opened TextEdit and typed one line. A script in place of the agent also tried two shortcuts, scrolling, dragging, and a command that was allowed and one that was denied, only with TextEdit.
- How fast fazai pauses when you touch a real mouse, trackpad or keyboard.
- Whether permissions survive a rebuild with a certificate, and what an approved command can do with them.
- Voice through Hex.
- A real Codex session.
- The browser extension in each browser.

If something goes wrong, please open an issue with your macOS version, your Mac's processor and the output of `fazai doctor`.

## Development

| area | code |
|---|---|
| App, signature and icon | `scripts/macos/build.sh`, `packaging/macos/Info.plist` |
| Codex's folder on disk | `internal/agent/private_dir_darwin.go`, `internal/agent/codex_logs_darwin.go` |
| Processes | `internal/macsys` |
| HTML screens | `internal/ui/webview/webkit`, `internal/ui/cocoa/web_darwin.m` |
| Wiring | `cmd/fazai/*_darwin.go` |

```bash
go build ./cmd/fazai           # a quick build without the app around it
scripts/macos/build.test.sh    # tests the build script; signs nothing with a certificate
go run ./scripts/macos/typecheck  # on Linux: type-checks the Go code that only a Mac compiles

# shows test pages in a corner of the screen for a few minutes, one of which tries every way out
FAZAI_LIVE_MACOS_WEBKIT=1 go test -run TestLiveWebKit -v ./internal/ui/cocoa
```

Tests never touch your desktop. The ones that need a real screen, input or permission skip themselves unless a `FAZAI_LIVE_MACOS_*` variable is set, and belong on a Mac you can spare. `make check` needs GTK, so it doesn't run on macOS.

To accept a newer Codex, read what it writes to disk first. The comments in `internal/agent/codex_logs_darwin.go` say where to look.
