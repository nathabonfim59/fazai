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

- The whole request has to match. Upper case, accents, punctuation and extra spaces don't matter. `{name}` stands for one or more words, kept as the user said them.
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
| `view` | `{ view = "main", kind = "key", key = "right" }`, `kind = "select"` with `index`, `kind = "press"` with `item`, `kind = "message"` with `data`, or `kind = "closed"` |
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
| `fazai.call(tool, args)` | Runs a fazai tool and returns its text. Only from a tool or a phrase. If it fails, it raises a table `{ kind, message }`, which `tostring` and `..` turn into the message: `kind` is `refused` (the user said no or didn't answer), `stopped` (the user took over or cancelled) or `failed`. After a refusal every later `fazai.call` of the same run is refused too. A plugin can't use its own tools this way, also not through another plugin, nor `plugin_create`. What a phrase draws with `annotate` disappears when its turn ends. A picture in the result is left out. |
| `fazai.allow(path)` | Asks the user to let this plugin read a folder, from now on. For a file it is about the folder it is in. Only from a tool or a phrase. Returns true, also when the plugin can already read it, or false when the user refused. It is asked every time a folder is new, also in yolo mode. The home folder itself, system folders, hidden folders in the home folder and places with keys, passwords or browser profiles raise an error without asking, also through links. The user sees and removes folders with `fazai plugin folder <id>`. |
| `fazai.run(argv, opts)` | Runs a program: `fazai.run({"ffmpeg","-i",a,b}, { timeout = 60, stdin = "…", cwd = "~/Videos" })`. Returns `{ code, stdout, stderr }`, and `truncated = true` when more than 8 MB came out; a code other than 0 is not an error. `cwd` is a folder the plugin may read, its data folder by default. `timeout` is 30 seconds by default, 600 at most. |
| `fazai.which(name)` | The path of a program named in `commands`, or nil. |
| `fazai.http(req)` | `{ url, method, headers, body, json, form, timeout, save_to }`. Returns `{ status, headers, body }`, headers in lower case. `json` is encoded and sent; `save_to` writes the answer to a file and returns `path` instead of `body`. Bodies are 8 MB at most, 512 MB with `save_to`. |
| `fazai.secret(name)` | The value, or nil when the user hasn't set it. In whatever the plugin returns, logs, notifies or raises, fazai replaces a value of 4 characters or more with `•••`, also in the answer to `fazai plugin send`. |
| `fazai.read(path)`, `fazai.write(path, text)` | A whole file, 8 MB at most. `write` makes missing folders. A path that isn't absolute is in the plugin's data folder; `~/` works. |
| `fazai.edit(path, old, new)` | Replaces `old`, which has to be in the file exactly once. |
| `fazai.list(path)` | `{ { name, dir, size, modified }, … }` sorted by name. `size` is in bytes, `modified` in seconds since 1970, as `os.time()`. |
| `fazai.stat(path)` | `{ name, dir, size, modified }` of one file or folder, or nil when it doesn't exist. |
| `fazai.exists(path)`, `fazai.remove(path)` | `remove` deletes one file, or an empty folder. |
| `fazai.store.get(key)`, `.set(key, value)`, `.keys()` | Small values kept between runs, 1 MB in all. Setting nil deletes. |
| `fazai.json.encode(v)`, `.decode(s)` | `fazai.json.null` stands for null, `fazai.json.array(t)` marks an empty table as a list. |
| `fazai.show(view)`, `fazai.close(id)` | See below. |
| `fazai.view()` | The id of this plugin's open view, or nil. |
| `fazai.ask(text)` | Starts a request to the agent as if the user had said `text`. Only while handling a `key`, `select`, `press` or `message` event of this plugin's view, and only when nothing else is running; returns whether it started. A phrase of the plugin works too: that is how a button can use a tool. From `message` events, once in 10 seconds. |
| `fazai.notify(text)` | A line in the capsule, at most 200 characters. |
| `fazai.sleep(seconds)` | Waits, 60 at most. |
| `fazai.log(...)` | Writes to fazai's log, marked with the plugin's id. |
| `fazai.id`, `fazai.tool_name("make")` | This plugin's id, and a tool's name as the agent sees it (`video_maker_make`). |
| `fazai.data_dir`, `fazai.plugin_dir`, `fazai.home`, `fazai.os` | Folders, and `linux`, `darwin` or `windows`. |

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
- Esc always closes the page, and fazai's capsule stays above it. The page never sees that Esc.
- `fazai.html()` returns true when pages can be shown now, or false and the reason. Offer a view made of blocks when it is false.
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
- Esc always closes a view. Arrow keys, space, enter and letters arrive as `view` events, except in a `panel`, which never takes the keyboard.
- One plugin has at most one view open; showing another id replaces it.
- Views are drawn on Linux. Elsewhere `fazai.show` raises an error.
