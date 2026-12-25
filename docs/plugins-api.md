# Plugin reference

What a plugin contains and everything it can call. For installing and using plugins, see [Plugins](./plugins.md).

A plugin is a folder, or a `.zip` of one, with a `plugin.json` and Lua code. The files may be at the root of the zip or inside one folder.

## plugin.json

```json
{
  "id": "video-maker",
  "name": "Video maker",
  "version": "1.0.0",
  "api": 1,
  "description": "Makes short videos from a prompt",
  "author": "Ana",
  "main": "main.lua",
  "permissions": {
    "http": ["api.example.com"],
    "commands": ["ffmpeg -i"],
    "secrets": ["VIDEO_API_KEY"],
    "read": ["~/Pictures"],
    "write": ["~/Videos/fazai"],
    "tools": ["open_url", "screenshot"],
    "ui": true
  }
}
```

- `id`: 2 to 32 of `a-z`, `0-9` and `-`, starting with a letter. `api` is `1`. `main` defaults to `main.lua`. Unknown fields are an error.
- Nothing is allowed unless `permissions` names it. The user sees the whole list in plain words before the plugin is turned on. An update that asks for more is turned off until the user agrees again.

| Permission | Allows |
| --- | --- |
| `http` | Requests to these exact hosts, over https. `*.example.com` allows its subdomains. A host may have a port. `http://localhost:PORT` and `http://127.0.0.1:PORT` can be listed for programs on this computer. A redirect to a host that isn't listed is refused. |
| `commands` | Running these programs. Each entry is the start of a command, split at spaces: `ffmpeg -i` allows `{"ffmpeg","-i",…}` only. No shell is involved, and shells, `sudo` and interpreters (`sh`, `bash`, `python`, `node`, …) can't be listed. For anything else, call the `run_command` tool, which asks the user. |
| `secrets` | Reading these values, which the user sets with `fazai plugin secret <id> <NAME>`. |
| `read`, `write` | Files under these folders. `write` includes `read`. Links that lead out are refused. The plugin's own data folder is always allowed. |
| `tools` | Calling these fazai tools with `fazai.call`. `"*"` allows all of them, those of other plugins too. `plugin:notes` allows the tools of the plugin `notes`. Approvals and takeover work as for the agent. |
| `ui` | Showing views. |
| `html` | Showing its own HTML pages, with `ui`. The user also has to turn on *Custom HTML screens* in the settings; it is off by default. |
| `ask` | Starting a request to the agent with `fazai.ask`, after the user did something in this plugin's view. |

The plugins that come with fazai use this same file, the same permissions and the same functions as any other. The one exception is `browser`, whose tools are part of fazai itself.

## The language

A subset of Lua 5.5, run inside fazai: all the statements and operators, integers and floats, closures, metatables, varargs, `goto`, `global` declarations, attributes (`<const>`, `<close>`), and `pcall`/`error`. The libraries are `string` (with patterns), `table`, `math`, `utf8`, and from `os` only `time`, `date` and `clock`. `require("name")` loads `name.lua` from the plugin; `require("lib.name")` loads `lib/name.lua`. `pairs` gives items 1 to n first, then the other keys in the order they were added.

Two things that surprise people:

- In Lua 5.5 the variable of a `for` loop is read-only: `for _, s in ipairs(list) do s = s:lower() end` doesn't compile. Use another variable.
- `string.lower`, `upper` and the classes of patterns (`%a`, `%w`) only know the letters a to z; `("É"):lower()` is still `É`. The phrases of `fazai.phrase` ignore accents by themselves. To compare other text, replace the accented letters you expect with `gsub`, or list both spellings.

Not there: `io`, `load`, `loadfile`, `dofile`, `debug`, `package`, `string.pack`, coroutines, the rest of `os`, and bytecode.

One plugin runs one thing at a time. A call may take 50 million steps and 64 MB; loading a plugin may take 5 seconds and can't use `fazai.http`, `fazai.run` or `fazai.call`.

## Registering

These run while `main.lua` loads.

### fazai.tool(def)

Adds a tool the agent can use, whichever agent is selected.

```lua
fazai.tool {
  name = "make",                      -- the agent sees video_maker_make
  description = "Make a short video from a prompt. Returns the file's path.",
  params = {
    prompt = { type = "string", description = "What to show", required = true },
    seconds = { type = "integer", description = "Length, 1 to 10" },
  },
  title = "Making a video",           -- what the capsule shows; or function(args) return "…" end
  approval = "always",                -- "always", "consequential" or "never" (default)
  detail = function(args) return args.prompt end, -- shown when asking; required with an approval
  run = function(args)
    return "Saved to …"               -- text for the agent, or nil, or { text = "…", image = "path.png" }
  end,
}
```

- The agent sees the plugin's id with `_` for `-`, then `_`, then `name`. `name` is `a-z`, `0-9` and `_`. A name that starts with the prefix already isn't given it twice. The whole name, with the prefix, has 48 characters at most.
- `type` is `string`, `number`, `integer`, `boolean`, `array` (of strings), or `object` (any JSON, a list too). A `string` can have `choices = { "a", "b" }`: anything else is refused. The arguments of one call may be 3 MB.
- `approval = "always"` asks each time, as `run_command` does. `"consequential"` follows the user's approval setting.
- `title` can also be read aloud, when the user turned that on: one line, 60 characters at most, without anything that looks like a password, an address or a long number. Don't put private text in it; `detail` is never read aloud.
- `error("text")` tells the agent what went wrong.
- With `needs = "html"` the tool is listed only while HTML pages can be shown.
- `image` is a PNG or JPEG the plugin may read, so the agent can look at it. fazai scales it down like a screenshot.

### fazai.phrase(def)

Something the user can say or type that runs right away, without an agent and without tokens.

```lua
fazai.phrase {
  match = { "next", "next one", "próximo" },
  when = "view",                      -- only while this plugin has a view open; default: always
  run = function(captures, text)
    return "Done"                     -- shown in the capsule; nil shows nothing
  end,
}
fazai.phrase {
  match = "open project {name}",
  run = function(c) return { ask = "Open the project " .. c.name .. " in my editor" } end,
}
```

- The whole request has to match. Upper case, accents, punctuation and extra spaces don't matter. `{name}` stands for one or more words, kept as the user said them. `~` and `~/x` count as words, so a path can be captured.
- **What no phrase matches goes to the agent, and uses the user's quota.** List the ways people say a thing, in each language you support, and see what matches with `fazai plugin test`.
- A phrase needs at least one word outside `{…}`. One that is only `{text}` is refused, since it would take every request.
- `language = "pt"` says which language a phrase is in, for `fazai.language()`.
- Returning `{ ask = "…" }` hands the turn to the agent with that text.
- Phrases with `when = "view"` win over others, and among them those of the plugin whose view was opened last, or drawn again by a tool or phrase. Otherwise, between plugins, the ones that come with fazai win, then the order of the ids.
- `match` can be a function that returns a list of strings, called again after every call into the plugin. Use it when the phrases depend on stored data.

### fazai.context(fn)

`fn(request)` returns text that is added to the agent's copy of every request, or nil. It has 1 second and can't use `fazai.http`, `fazai.run` or `fazai.call`. At most 8 KB.

### fazai.guidance(text)

Text for the agent's instructions, at most 2 KB: when to use this plugin's tools.

### fazai.on(event, fn)

| Event | Argument |
| --- | --- |
| `turn_started` | `{ request = "…" }` |
| `turn_done` | `{ request = "…", reply = "…", cancelled = false }` |
| `turn_failed` | `{ request = "…", error = "…" }` |
| `step_done` | `{ tool = "click", title = "Clicking “Send”", ok = true }` |
| `message` | `{ text = "…" }` from another program on this computer, see below. What `fn` returns is the answer. |
| `view` | `{ view = "main", kind = "key", key = "right" }`, `kind = "select"` with `index`, `kind = "press"` with `item`, `kind = "message"` with `data`, or `kind = "closed"`, see [Views](#views) |
| `html_changed` | `{ available = true }`: HTML pages can or can't be shown from now on. For plugins with the `html` permission. |

Events run after the fact, with 10 seconds, and can't use `fazai.call`.

### fazai.every(seconds, fn)

Runs `fn` again and again while the plugin is on, at least 1 second apart, with the rules of an event. Returning `false` stops it. It can also be called later, from a tool or an event, for example to follow a long job and update a panel. At most 8 at a time.

### Messages from other programs

An application, an extension's helper or a script can talk to a plugin that handles `message`:

```
fazai plugin send video-maker '{"done": "clip.mp4"}'
```

It prints what the handler returned. The text, 1 MB at most, is data from outside: check it before using it. For the other direction, a plugin can call the program with `fazai.run`, or with `fazai.http` on `localhost`.

## Calling

Unless it says otherwise, a function that fails raises an error; use `pcall` to handle it.

| Function | |
| --- | --- |
| `fazai.call(tool, args)` | Runs a [fazai tool](#tools-for-fazai-call) and returns its text. Only from a tool or a phrase. If it fails, it raises a table `{ kind, message }`, which `tostring` and `..` turn into the message: `kind` is `refused` (the user said no or didn't answer), `stopped` (the user took over or cancelled) or `failed`. After a refusal every later `fazai.call` of the same run is refused too. A plugin can't use its own tools this way, also not through another plugin, nor `plugin_create`. What a phrase draws with `annotate` disappears when its turn ends. A picture in the result is left out. |
| `fazai.allow(path)`, `fazai.allow(path, "write")` | Asks the user to let this plugin read a folder, or with `"write"` read, change and delete what is in it, from now on. See [Folders the user names](#folders-the-user-names). |
| `fazai.language()` | The user's language, such as `en` or `pt`: that of the last phrase of this plugin that names its `language`, else the one in fazai's settings, else the system's. |
| `fazai.run(argv, opts)` | Runs a program: `fazai.run({"ffmpeg","-i",a,b}, { timeout = 60, stdin = "…", cwd = "~/Videos" })`. Returns `{ code, stdout, stderr }`, and `truncated = true` when more than 8 MB came out; a code other than 0 is not an error. `cwd` is a folder the plugin may read, its data folder by default. `timeout` is 30 seconds by default, 600 at most. |
| `fazai.which(name)` | The path of a program named in `commands`, or nil. |
| `fazai.http(req)` | `{ url, method, headers, body, json, form, timeout, save_to }`. Returns `{ status, headers, body }`, headers in lower case. `json` is encoded and sent; `save_to` writes the answer to a file and returns `path` instead of `body`. Bodies are 8 MB at most, 512 MB with `save_to`. |
| `fazai.secret(name)` | The value, or nil when the user hasn't set it. In whatever the plugin returns, logs, notifies or raises, fazai replaces a value of 4 characters or more with `•••`, also in the answer to `fazai plugin send`. |
| `fazai.read(path)`, `fazai.write(path, text)` | A whole file, 8 MB at most. `write` makes missing folders. A path that isn't absolute is in the plugin's data folder; `~/` works. So a path the user says, such as `decks/french`, needs a base: put `~/` in front yourself when it starts with neither `/` nor `~`. Programs are never written: folders of `PATH` and the code of linked plugins are refused, whatever the permissions. |
| `fazai.edit(path, old, new)` | Replaces `old`, which has to be in the file exactly once. |
| `fazai.list(path)` | `{ { name, dir, size, modified }, … }` sorted by name. `size` is in bytes, `modified` in seconds since 1970, as `os.time()`. |
| `fazai.stat(path)` | `{ name, dir, size, modified }` of one file or folder, or nil when it doesn't exist. |
| `fazai.exists(path)`, `fazai.remove(path)` | `remove` deletes one file, or an empty folder. |
| `fazai.store.get(key)`, `.set(key, value)`, `.keys()` | Small values kept between runs, 1 MB in all. Setting nil deletes. |
| `fazai.json.encode(v)`, `.decode(s)` | `fazai.json.null` stands for null, An empty table is written as `{}`. For an empty list write `fazai.json.array()`, or `fazai.json.array(t)` to mark a table that may be empty: then it is `[]`. This also counts for `fazai.post` and `fazai.store`. |
| `fazai.show(view)`, `fazai.close(id)` | See below. |
| `fazai.view()` | The id of this plugin's open view, or nil. |
| `fazai.post(id, data)` | Sends any JSON value, 1 MB at most, to the open [HTML page](#html-pages) with that id. Without one it does nothing and raises no error: the user may have closed it a moment ago. |
| `fazai.html()` | Whether HTML pages can be shown now: true, or false and the reason. |
| `fazai.ask(text)` | Starts a request to the agent as if the user had said `text`. Only while handling a `key`, `select`, `press` or `message` event of this plugin's view, and only when nothing else is running; returns whether it started. A phrase of the plugin works too: that is how a button can use a tool. From `message` events, once in 10 seconds. |
| `fazai.notify(text)` | A line in the capsule, at most 200 characters. |
| `fazai.sleep(seconds)` | Waits, 60 at most. |
| `fazai.log(...)` | Writes to fazai's log, marked with the plugin's id. |
| `fazai.id`, `fazai.tool_name("make")` | This plugin's id, and a tool's name as the agent sees it (`video_maker_make`). |
| `fazai.data_dir`, `fazai.plugin_dir`, `fazai.home`, `fazai.os` | Folders, and `linux`, `darwin` or `windows`. |

### Folders the user names

`permissions.read` and `write` are for folders you know beforehand. When the user names one, ask for it with `fazai.allow`, in a tool or a phrase:

```lua
local ok, res = pcall(fazai.allow, path, "write")   -- without "write": only to read
if not ok then
  if res.kind == "missing" then return "There is no such folder" end
  error(res, 0)
elseif not res then
  return "I can't save there without your permission"
end
```

- It returns true, also when the plugin may already do that, or `false, "refused"` when the user said no or didn't answer.
- Otherwise it raises `{ kind, message }`, as `fazai.call` does. `missing`: there is no such file or folder. `off_limits`: no plugin gets it, and the user wasn't asked: the home folder itself, system folders, hidden folders in the home folder, and places with keys, passwords or browser profiles, also through links; for writing also the folders of `PATH`. `stopped`: the user took over or cancelled. `failed`: anything else.
- For a file it is about the folder it is in. To save a file that doesn't exist yet, ask for its folder.
- Leave to read is never leave to write: that is a question of its own. Both are asked in yolo mode too, once for each folder, and count until the user takes them back with `fazai plugin folder <id> remove <folder>`.
- A program in a folder the plugin may write to can't be run with `fazai.run`.

### Tools for fazai.call

The tools of fazai, by the name to put in `permissions.tools`. Arguments in `[ ]` can be left out. Every tool that acts also takes `label`, a few words for the user, and `consequential` with `detail` for what can't be undone. Coordinates are those of the last `screenshot`. The agent's own list of tools describes each one.

| Tool | Arguments |
| --- | --- |
| `screenshot` | [height, output, width, x, y] |
| `click` | x, y [output] |
| `double_click` | x, y [output] |
| `right_click` | x, y [output] |
| `move` | x, y [output] |
| `drag` | x1, x2, y1, y2 [output] |
| `scroll` | x, y [dx, dy, output] |
| `type_text` | text [output, x, y] |
| `press_keys` | keys [output, x, y] |
| `windows` |  |
| `focus_window` | id |
| `elements` | [filter, max_nodes, pid] |
| `click_element` | ref, snapshot [action] |
| `set_text` | ref, snapshot, text |
| `launch_app` | app |
| `open_url` | url |
| `open_file` | path |
| `clipboard_get` |  |
| `clipboard_set` | text |
| `annotate` | kind, x, y [color, height, output, text, ttl_seconds, width, x2, y2] |
| `clear_annotations` | [id] |
| `wait` | seconds |
| `run_command` | command [timeout_seconds] |
| `browser_tabs` |  |
| `browser_activate` | tab_id |
| `browser_open` | url |
| `browser_close` | tab_id |
| `browser_navigate` | tab_id, url |
| `browser_snapshot` |  |
| `browser_click` | ref, snapshot_id |
| `browser_fill` | ref, snapshot_id, text |
| `browser_select` | ref, snapshot_id, value |
| `browser_press` | key, ref, snapshot_id |
| `browser_scroll` | direction, pixels, ref, snapshot_id |
| `browser_text` | [ref, snapshot_id] |
| `browser_screenshot` |  |
| `browser_wait` | tab_id [selector, timeout_ms, url] |

`run_command` always asks the user.

## HTML pages

When the built-in blocks aren't enough, a view can be a page of your own:

```lua
fazai.show { id = "board", title = "Board", mode = "fullscreen", html = fazai.read(fazai.plugin_dir .. "/board.html"), assets = "web" }

fazai.on("view", function(e)
  if e.kind == "message" and e.data.want == "clips" then
    local r = fazai.http { url = "https://api.example.com/clips", headers = { Authorization = "Bearer " .. fazai.secret("VIDEO_API_KEY") } }
    fazai.post("board", { clips = fazai.json.decode(r.body) })
  end
end)
```

```html
<script>
  fazai.onmessage = (data) => { /* { clips: [...] } */ }
  fazai.send({ want: "clips" })
</script>
```

- The page has scripts, styles, canvas, WebGL, audio and video, but no network, no storage that lasts and no links out. It asks its plugin with `fazai.send`, and the plugin does the work under its own permissions and answers with `fazai.post(id, data)`. Secrets stay in the plugin.
- `assets` is a folder inside the plugin or, when it isn't there, inside its data folder. The page loads files from it with relative addresses.
- `html` is 2 MB at most and takes the place of `layout` and `items`. A message is 1 MB at most, in either direction.
- The keys are the page's: listen for `keydown` in the page. The plugin gets no `key` events while a page is open. Esc always closes it and never reaches the page. In a `panel` a page gets no keys at all. fazai's capsule stays above the page.
- Changing the title or `hint` with the same `html` keeps the page as it is; other `html` loads it anew. Until the page sets `fazai.onmessage`, up to 100 messages wait for it. The simplest order is that the page asks for its data when it is ready.
- Pages are off until the user turns on *Custom HTML screens* in fazai's settings window. `fazai.html()` returns true when they can be shown now, or false and the reason. Offer a view made of blocks when it is false.
- When the user turns the setting off, the page closes and the plugin gets `closed` and then `html_changed`.
- It needs Linux and WebKitGTK 6 (`webkitgtk-6.0`).

## Views

A view is a screen described as data. fazai draws it and hides it from the agent's screenshots.

```lua
fazai.show {
  id = "main",                        -- the same id updates it in place
  title = "Designs",
  subtitle = "2 of 12",
  hint = "Say “next”, “back” or “close”",
  mode = "fullscreen",                -- or "window", "panel"
  layout = "slides",                  -- or "grid", "stack"
  index = 2,
  items = {
    { kind = "image", path = "~/Designs/a.png", title = "Home", caption = "First idea" },
    { kind = "heading", text = "Notes" },
    { kind = "text", text = "…", tone = "accent" },   -- tone: accent, ok or warn
    { kind = "code", text = "…" },
    { kind = "stat", title = "Clips", text = "12" },
    { kind = "divider" },
  },
}
```

To build your own screen, put items inside `row`, `column` and `card`, at most 6 deep:

```lua
{ kind = "row", items = {
  { kind = "image", path = "a.png", weight = 3 },
  { kind = "column", weight = 1, items = {
    { kind = "card", title = "Render", items = {
      { kind = "progress", value = 0.4 },          -- 0 to 1; -1 while the amount is unknown
      { kind = "text", text = "2 of 5 clips" },
    } },
    { kind = "button", id = "approve", text = "Approve", tone = "accent" },
  } },
} }
```

`weight` is the share of the width in a row. Pressing a button, or a card that has an `id`, sends a `view` event with `kind = "press"` and `item` set to that id. These work in every mode and layout; in `slides` and `grid`, one top-level item is one slide or cell.

- A picture that is missing or can't be read becomes a line of text that says so; the rest is shown. `fazai.show` returns a list of these problems, empty when there are none.
- `preload = { "b.png" }` names up to 4 pictures likely to come next, so they appear at once.
- `key`, `select` and `press` events have `columns`, how many columns a grid has now, to move up and down in it.
- At most 500 items, counting nested ones, and 256 KB of text. Images are PNG, JPEG, WebP, GIF or SVG from a folder the plugin may read.
- `key` events: `key` is `left`, `right`, `up`, `down`, `space`, `enter`, or one printable character as typed, such as `k`, `K` or `7`. Nothing else arrives: not Tab, Home, Page Up or function keys, and nothing with Ctrl, Alt or Super. Holding a key repeats only the arrows. Space and enter press a button that has the focus instead. A `stack` or `grid` without an `index` also scrolls with up and down.
- A `panel` never gets keys. In an HTML page they go to the page.
- Esc always closes a view.
- `closed` comes when the user closed the view, with Esc or the window's button, and when an HTML page closes because its setting was turned off. It doesn't come after your own `fazai.close`, when another view replaces this one, or when the plugin is turned off or loaded again.
- A wrong `kind`, an option an item doesn't have, or a `text` where none is drawn raises an error that names the item, also where views can't be drawn.
- One plugin has at most one view open; showing another id replaces it.
- Views are drawn on Linux. Elsewhere `fazai.show` raises an error.

## Writing and testing

`fazai plugin new my-plugin` starts one, `check` looks for mistakes, `test` tries it, and `install --link` uses the folder where it is.

A linked plugin is loaded again within a few seconds of a change to any of its files. That ends its calls, timers and view, and `main.lua` runs from the start; the store and the data folder stay. While the user is being asked something, or a tool of `fazai.call` runs, it waits for the end. A change that asks for more permissions turns it off until you turn it on again.

### fazai plugin test

```
fazai plugin test my-plugin             # the steps in its test.txt, else from stdin
fazai plugin test my-plugin other.txt   # a file of the plugin, or on disk
fazai plugin test my-plugin -           # from stdin; in a terminal, type them
```

It runs the plugin without a daemon, a screen or an agent, and prints what it answered, showed, asked and sent. It exits with 1 when something was wrong.

```
# test.txt
file ~/decks/french/a.txt maison = casa\nchat = gato
answer yes
say study the cards in ~/decks/french
expect question: Let Study read ~/decks/french
expect heading maison
key right
expect 2 of 2
```

| Step | |
| --- | --- |
| `say <request>` | What the user says or types. When no phrase matches, it says that this would go to the agent, with what `fazai.context` adds. |
| `tool <name> [json]` | The agent uses one of the plugin's tools. |
| `press <id>`, `select <number>`, `key <name>` | The user presses a button or card, clicks an item, or presses a key. `key escape` closes the view. |
| `close` | The user closes the view. |
| `page <json>` | The open HTML page calls `fazai.send`. The page itself doesn't run. |
| `message <text>` | As `fazai plugin send`. |
| `event <name> [json]` | `turn_started`, `turn_done`, `turn_failed` or `step_done`. `say` already sends the first two for a phrase. |
| `wait <seconds>` | Lets `fazai.every` run; time is real. |
| `restart` | Loads the plugin again, with its store and data. |
| `html on`, `html off` | The setting for HTML pages, off at first. |
| `language <code>` | The user's language. |
| `answer yes`, `answer no` | To the next question; several words answer several. Without one the answer is no. |
| `result <tool> [text]` | What the next `fazai.call` of that tool returns. Without one it is refused. |
| `fails <tool> <text>` | The next `fazai.call` of that tool fails with this text. |
| `file <path> [text]` | Makes a file. `\n` is a new line; a path with spaces goes in quotes. |
| `copy <path in the plugin> <path>` | Copies a file or folder of the plugin, such as a picture. |
| `secret <NAME> <value>` | Sets a secret. |
| `expect <text>`, `refute <text>` | The last step's output has, or doesn't have, this text. Line ends and extra spaces don't count. |
| `help` | This list. |

- `answer`, `result`, `fails`, `file` and `secret` come before the step that needs them. An answer or result that nothing asked for is a problem.
- An error is a problem unless an `expect` after the step names it.
- Everything is temporary, the home folder too, so make the files you need. Nothing outside it is read or written, whatever `permissions` or `answer` say.
- `fazai.call` never acts: the call is printed, its argument names are checked, and the script gives the result.
- **`fazai.http` and `fazai.run` are real**, within the plugin's permissions: a request that costs money costs money. Programs run without your home folder and desktop in their environment, but otherwise can do what they always can. Before testing a plugin of somebody else, look at its permissions with `fazai plugin check`.
- A grid has 3 columns, or fewer with fewer items.
