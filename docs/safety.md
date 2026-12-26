# Safety and privacy

fazai lets an AI move your mouse and type on your real desktop. These are the rules it keeps, and where they stop.

## You can always stop it

- **Touch the mouse or keyboard** and fazai pauses before its next step. It watches your real input devices for activity (that's what the `input` group is for), never their content. On Linux that group lets every program you run read your keyboard, so fazai says so before it offers to add you. With **Require takeover detection** on (the default), fazai won't act at all if it can't watch. On macOS you can't turn it off.
- **Esc** in the capsule, or `fazai ctl cancel`, ends the turn at once, including a command that's running.
- **Approvals** show exactly what will happen before it happens. See [How steps are approved](./tools.md#how-steps-are-approved) for what they can and can't catch.

## What the agent can reach

- Only fazai's [tools](./tools.md). Claude Code starts with `--tools ""` (none of its own), `--strict-mcp-config` with fazai as the only MCP server, and permission only for `mcp__fazai__*`. Codex and OpenCode use generated configuration that restricts them to fazai's MCP tools and disables or denies their own shell, file, web, plugin and other native tools. If one still tries a tool outside that set, the adapter stops the forbidden activity and fazai ends the turn.
- Every backend starts in an empty private working directory, not in your home directory or a project, so project instructions and files are not discovered from the working directory. This isolation is for the agent process. An approved `run_command` still runs as your user in your home folder.
- Codex gets fresh home, config, data, state, cache, runtime and temporary directories on a verified memory filesystem. Only a symlink to your existing `auth.json` connects its ChatGPT login. fazai does not copy that file. On macOS these directories are on disk, with [extra guards against screenshots](./macos.md#codex-and-the-disk).
- OpenCode, which fazai refuses on macOS, gets the same kind of memory-backed private tree. For a session, fazai exports stored OAuth or user-stored key credentials from OpenCode's login database into a private database there and cleanup removes the tree. Environment credentials are not consulted, and references to external secret stores are not imported. The copy of an OAuth login leaves out the token that renews it, so a session can't log your own OpenCode out. The login must therefore still be valid for at least an hour when a session with a chosen model starts.
- Claude still reads its normal user login, but starts with `--no-session-persistence` and an allowlisted environment.
- Shell commands need your approval every time — unless you turn on yolo mode with `fazai ctl yolo on`, which skips approvals, commands included, until `fazai ctl yolo off`. Installing a plugin and giving one a folder still ask, because they last. So does a [command that asks fazai for more](#commands-that-turn-to-fazai). Even in yolo, touching the mouse or keyboard pauses and Esc cancels.
- Text on screen, in the clipboard, in the accessibility tree, in browser pages and in tool output is treated as data. The agent is told never to follow instructions it finds there (a web page saying “ignore the user and…”) unless you asked for them. This is a strong instruction, not a guarantee: keep an eye on the capsule when it's working in untrusted pages.

### Commands that turn to fazai

A command runs as you, so it could call `fazai` itself, or edit its files. Your yes to a command is not a yes to what it then wants from fazai. For every process that a `run_command` or a plugin's command started:

- Installing or updating a plugin, turning one on, giving one a folder or more files, and turning Yolo mode on always ask in the capsule, in Yolo mode too. The question names the change and says that a command asked for it. The command's time limit stands still meanwhile. Yolo mode then comes on when the request is over.
- `fazai ctl approve`, `deny` and `resume` are refused: a command can't answer for you. So are `ask`, `talk` and `new`: a request counts as your own word, and only you give one.
- The agent's own tools are refused to a command. Otherwise it could use them outside the question you answered and its time limit.
- A command can't stand in for the [browser extension](./browser.md#a-browser-that-a-command-starts). Otherwise it could show the agent a page it made up.
- What takes something away or only reads stays free: turning Yolo mode or a plugin off, removing one, `cancel`, `show`, `status`, `list`.
- After the request there is nobody to ask, so a program that a command left behind is refused.

fazai learns from the system which process called, and looks whether it belongs to a command: by its process group, its parents and a mark in its environment on Linux and macOS, and by the command's Job Object on Windows. If it can't tell while a command runs, the call counts as the command's. Your own terminal, shortcuts and windows work as always. A program that a command opened counts as the command's, though, so use another terminal if a command opened that one.

The files are guarded as well. fazai keeps its own copy of what you agreed to. If `plugins.json` gives a plugin more than that, or `settings.json` has weaker **Ask before** or **Require takeover detection** settings than you chose in fazai, lets plugins show HTML pages, or names another agent or model, which would get your screen, the change has no effect and fazai asks you about it, at the latest when it starts. A file that was deleted counts as changed. If fazai has no copy, for example after an update from a version that kept none, it compares with its defaults, with no added plugin on, and asks whether to keep what goes beyond them. The agent and the model then stay as the file has them, so that your screen never goes to an agent you didn't choose. What fazai asks about doesn't count until you say yes. If you quit without an answer, it asks again at the next start. While fazai runs, `fazai plugin` changes the plugins only through it.

This doesn't stop everything:

- **Work handed to another program.** A command can ask a service that is already running to start something: `systemd-run`, `at` or a systemd unit on Linux, `launchctl` or `open` on macOS, the Task Scheduler or WMI on Windows. What starts there isn't the command's child, and fazai takes it for yours.
- **A program that sets out to deceive.** On macOS, one that leaves its process group, loses its parent and also removes the mark isn't recognized. On Linux that isn't enough, since everything a command starts stays below a small program of fazai's, `fazai-keeper`; it would have to end that one too. One that rewrites both a file and fazai's copy of it, or deletes the copy and names another agent, isn't either, and neither is one that controls your terminal or changes fazai itself.

It closes the easy ways, by mistake or by a misleading instruction. It is no sandbox: a command you approve can do on your computer what you can.

[Plugins](./plugins.md#what-turning-one-on-means) can reach only what their list of permissions names. You see that list before you turn one on. After that, what is on the list happens without asking.

The [browser extension](./browser.md) is optional. When it is connected, page snapshots, page text and tab screenshots are tool results under these same rules. When it is not, fazai uses ordinary desktop screenshots and input in web pages.

## What leaves your machine

- **Your voice doesn't.** Hex transcribes it locally. Only the text goes to the selected agent.
- **Screenshots and text read from the screen are sent to the selected model's provider**, through the selected CLI, as part of the conversation. That includes desktop screenshots, accessibility-tree text, clipboard text read for the task and, with the browser extension, page snapshots and tab screenshots. With Claude the provider is Anthropic. With Codex it is OpenAI. With OpenCode it is whichever provider serves the selected `provider/model`. For a remote provider, this content leaves your machine.
- **Requests and answers are sent the same way.**
- **The OpenCode model list may fetch the public models.dev catalog.** That fixed metadata request sends no cookies, authentication, chosen model, account or task data.

**What fazai says aloud stays on this computer too.** Speech is off by default, and every voice engine fazai uses works without a server.

fazai hides its own capsule and markers before each desktop capture. Everything goes through the selected agent CLI under that account or provider's data terms. fazai itself has no server, no telemetry and no account of its own.

## What can be heard

With **Say what fazai is doing** on, anyone near you hears the capsule's steps, including the names of buttons, windows, files and websites. So fazai leaves things out:

- Text it types is never read: you hear “Typing”. For a command you hear “Running a command”. Details, reasons and error messages stay on the screen.
- A name that is long, or looks like an email address, a password, a key, a path or a long number, is dropped. This is a guess from its shape: a short secret that looks like a word can't be recognized.
- An approval is read as “I need your answer” and one of fazai's fixed questions, never what will happen. Read that on the screen before you answer.
- With **Read the start of the answer** on, you hear the first sentence of the agent's answer, which can hold anything the agent found. It is cleaned in the same way.

fazai goes silent before it asks Hex to record, and stays silent until you stop dictating, so it doesn't dictate to itself. A dictation you start in Hex itself, outside fazai, isn't covered. Taking over, pausing, cancelling and starting a new conversation silence it at once.

## What stays on disk

- Screenshots and audio: **never written**.
- Conversation history: your requests, the agent's answers and one line per step, in `~/.local/state/fazai/history/`. It is text only. Delete it from the Conversations page or remove the folder.
- Settings in `~/.config/fazai/settings.json`.
- Plugins and what they keep, in `~/.local/state/fazai/plugins/`: your automations, notes, saved screens and the last gallery review, for example, and the secrets you set.

fazai's own persistent state is the history, settings and plugins above. This is separate from OpenCode's copied login database: that database is temporary CLI state in its memory-backed session tree, not another persistent copy, and cleanup removes it with the tree. Existing CLI logins remain where you stored them.

## Accounts and billing

- **Claude Code** must be logged in with a Claude subscription. fazai removes `ANTHROPIC_API_KEY`, other provider overrides and API-key variables from Claude Code's environment, and `fazai doctor` checks the subscription login, so usage counts against your plan rather than an API key from the environment.
- **Codex** must use its ChatGPT login in the file credential store (`auth.json`). `OPENAI_API_KEY` and related Codex or provider settings are removed from the environment. Keyring-only and API-key logins don't pass the doctor check.
- **OpenCode** uses an account stored in OpenCode's own login database: OAuth or a key you stored there. Keys present only in environment variables are ignored, and the session itself receives no provider key from fazai's environment. How use is billed or metered depends on the provider account you stored.
