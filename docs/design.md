# fazai design system

fazai should feel like Hex (anomalyco/hex): a small, dark, calm capsule that appears instantly,
morphs smoothly between states, and never gets in the way. These tokens come from Hex's design
system and goldens (MIT); part B owns this file and may refine it.

## Surfaces

- **HUD capsule** (layer-shell, overlay layer, top-center of the focused output, exclusive zone
  -1, exactly 12 px from the output edge, bottom option 24 px). A bar on that edge sits under
  the capsule. Always dark, whatever the theme. Never takes keyboard focus unless the user opens
  the text field or an approval is pending (then on-demand, or exclusive while a full-screen
  view covers the windows, since a compositor may otherwise leave the keys with the view). The
  capsule maps again whenever a canvas maps after it, so it stays above the overlay canvas, and
  every canvas keeps the capsule and an 8 px margin around it free of dim, shapes and pulses.
  The capsule adjusts its width and height limits when the output resizes.
- **Yolo marker**. While Yolo is on, the capsule carries the quiet text "Yolo mode" in every
  state. Whenever the HUD would otherwise hide, a compact idle island remains for the marker.
  Screenshots still hide it.
- **Overlay canvas** (layer-shell, overlay layer, one per output, anchored to all edges,
  exclusive zone -1, empty input region = click-through, no keyboard). Draws click pulses and
  annotations.
- **Main window**. The main window is a normal toplevel with a 200 px sidebar and a content
  panel. See Main window below.
- **Plugin views**. What a plugin shows, over the whole screen, in a window or in a corner panel.
  See Views below.
- **Pointer pass-through**. Before a tool click, move, drag or scroll is sent, the HUD capsule
  and main window ignore pointer input. The overlay canvas already does. The surfaces stay
  visible. Any already-mapped GTK popups are dismissed once at the start, and the action waits
  for their unmap. Normal hit testing returns after the last simultaneous pass ends.
  On Windows and macOS each pass lasts 150 ms longer, since input that was sent may not have
  arrived yet.
- **Screenshot hiding**. Every fazai surface unmaps before a screenshot is taken.

## Color

| role | dark | light |
|---|---|---|
| window / sidebar background | `#080808` | `#fafafa` |
| content panel | `#161616` | `#ffffff` |
| card of rows | `#1c1c1c` | `#f8f8f8` |
| sidebar item selected | `#212121` | `#e6e6e6` |
| list row selected | `#2e2e2e` | `#ebebeb` |
| secondary button and segment track fill | `#242424` | `#f0f0f0` |
| secondary button edge | `#444444` | `#d2d2d2` |
| chosen segment outline | `#7a7a7a` | `#828282` |
| hairline | `#282828` | `#dbdbdb` |
| text | `#fafafa` | `#111111` |
| muted text and quiet icons | `#aeaeae` | `#6b6b6b` |
| status icon: working | `#30d158` | `#14833b` |
| status icon: needs attention | `#f5a524` | `#9a5b00` |
| status icon: failed | `#ff6b62` | `#c8232c` |

The readable blue `#3b6cff` is the one accent of the window: the focus ring, the current page's
icon and a switch that is on. A status icon always has a shape of its own, so color is never the
only sign.

State accents (HUD mark / glow, from Hex's shader). In the Linux HUD the mark carries the
state's color and every word stays neutral. Each accent exists in three roles:
`Glow` for the decorative dot field (no contrast requirement), `Dot` for status dots, icons
and rings (≥ 3:1 against the surface it adjoins), and `Text` for colored words on the plate
(≥ 4.5:1).

| state | glow / dot / text |
|---|---|
| listening | `rgb(255,6,9)` all three |
| transcribing / thinking | glow `rgb(10,46,173)`; dot + text `#3b6cff` |
| acting | violet `#8b5cf6` all three |
| waiting (approval) | amber `#f5a524` all three |
| done | green `rgb(48,209,88)` all three |
| error | red `rgb(255,69,58)` all three |
| paused | muted `#aeaeae` all three |
| HUD label | `rgb(235,235,240)` |

Approved accessible foreground adjustments: the deep blue `rgb(10,46,173)` stays as glow
only; the status dot, icons and state-colored words use the lifted `#3b6cff`. Only the Windows and
macOS HUD (`internal/ui/winhud`) still draws state-colored words, on the plate and not on row
fills. Targets — normal text ≥ 4.5:1 against its fill, dots, icons and rings ≥ 3:1 against
adjoining surfaces — are verified on captures, not here.

## Type

Inter (variable) for UI, system monospace for commands. Tabular numbers for anything that changes
in place (timers, counts).

| token | size / weight / line |
|---|---|
| headline | 22 / 600 / 28, tracking -0.3 |
| display | 18 / 600 / 24 |
| body | 14 / 400 / 21 |
| title | 14 / 500 |
| strong, buttons | 13 / 530 / 20 |
| row title | 13 / 440 / 20 |
| description | 12 / 400 / 18 |
| meta | 11 / 440 / 12 |

## Space and shape

- 4 pt base; steps 2, 4, 8, 12, 16, 24, 32, 48. Gutter 32, row inset 16, section gap 24, label
  gap 8, header 56, row 44 (60 with description), nav item 32.
- Radii: xs 2, sm 4, md 6 (buttons, fields), lg 8 (cards, panels), xl 10 (modals).
  Capsule 14 with concentric insides (chip 10, row 8, button 6).
- Capsule grammar: island 40 high and as wide as its header, banner 44, expanded panel ~360–420
  wide, header 36, rows 44, close box 28, answer buttons and the entry 32.

## Capsule

- **Mark.** The dot field shows while fazai listens or works. States that hold still show a line
  icon in the state's color: a hand while waiting, bars in a circle when paused, a circled check
  when done and a circled exclamation after an error. The entry has a pencil and a lone notice an
  "i". The idle Yolo marker is a bolt and its words, with nothing else. All systems draw the same
  field and icons. Windows and macOS show about 32 pictures a second (`winhud/loop_motion.go`),
  and no timer runs once the mark holds still, or while fazai captures the screen or clicks.
- **Screen readers.** `layout.Spoken` is the capsule's whole text. On Windows and macOS each of its
  windows has a name and a role (`winhud/speak.go`), and a question is announced once, when it is on
  screen and can be answered. The announcement ends with the shortcuts that answer it, and only the
  ones that work. A question of several pages says so first, with the shortcut for the next page.
  Each page then says its number, how to go on and how to answer, not its text again. A reply is named only once it is complete. No press action is offered.
- **Words.** The state's name, the step and the settled words use the label color. Words that may
  still change are muted, in the same upright type.
- **Corner button.** One cross at the right end. At rest it is Close, which dismisses and never
  cancels. While a turn runs it is Stop, which cancels the turn as the Stop button does. They are
  two buttons in one place, so a press on one never lands as the other. Stop is for the pointer
  only and never takes keyboard focus: Esc does the keyboard's part.
- **Approval.** The question, then the exact text in a box, then why fazai asks, then Deny and
  Allow sharing the width equally. The model ignores an allow for the first 500 ms, and Allow is
  dimmed that long. The dimming is only a look. A denial always counts.
  A question can be allowed only after all of it was on screen (`hudmodel.Reading`, the rule of
  every platform). Nothing in it is cut: the exact text wraps, with a mark beside each line that
  goes on from the one above, and scrolls inside its box; a panel taller than its output scrolls
  too. Until the end was reached, without skipping a part, Allow is a plain outlined button that
  reads "Scroll to the end", and Enter does nothing. The arrow and page keys scroll. On Windows and
  macOS the text comes in pages instead. fazai's own sentences (`Approval.Prose`) break between words
  or after a slash and have no marks. A command keeps them, and every character. On a small output the
  box gives way before Deny and Allow do.
- **Folders in a question.** `permtext` writes them for every surface: up to three plain ones on a
  line, else one on each, first those that lead elsewhere or hold other programs' settings. The
  warning is a line of its own right under its folder and starts with "Careful". The Plugins page adds
  its warning color, and on Linux its triangle. Screen readers hear it at Cancel, where the focus
  starts. Turn on reads "Show the rest" and goes on with the list until all of it was
  on screen. A part counts once the page stood still there, not while it scrolls past.
- **Reply.** Three lines, then Expand up to 264 px of them (`hud/layout`). The rest scrolls. On
  Windows and macOS (`winhud/reply.go`) the capsule never has the keyboard, so Copy beside Expand
  takes the mouse's selection or the whole reply, and answers on its own label without changing
  width. The scrollbar is 4 px in the right inset, so it moves no text. Under a question the reply
  gets the room left, with its buttons at the left, clear of the columns of Deny and Allow.
- **Entry.** "What should I do?", the field, and what Enter and Esc do in it.

## Icons

`internal/ui/icon` holds every icon as an outline on a 24 by 24 field, stroked 1.5 px wide at
16 px in the widget's CSS color. None comes from the icon theme except GTK's own window controls.

## Main window

Open it with `fazai ctl show window`, or on its Conversations page with
`fazai ctl show conversations`.

- **Appearance.** The Theme setting picks light or dark; on System, the default, the window
  follows the desktop. The HUD is always dark. For the desktop, an explicit dark or light color
  scheme wins. Without one, a dark preference or a theme name ending in "-dark"
  or ":dark" means dark, and anything else means light. Each setting is read and watched only
  where this GTK provides it. Both stylesheets are parsed when the window is built, so a change
  while it is open swaps them without an unstyled frame.
- **Appearance on Windows and macOS.** The same setting colours every native window. On Windows
  the colours are by role in `winhud/looks.go`, and each window asks its `skin` for them. In the
  dark look fazai draws the buttons, checks, sliders, edges and scroll bars, because Windows has
  no documented dark mode for them. High contrast always wins, in the system's own colours; a plugin's window only turns light or dark with it. On
  macOS, Increase contrast isn't a theme: the chosen look stays, words turn black or white, and a
  plugin's window also gets outlines of at least 3:1 (`viewColors.stronger`). There the window's `NSAppearance` sets the look, and `cocoa/theme.go` has the few text colours that
  the system's own don't make readable. Text has at least 4.5:1 in both looks; tests check it.
- **Showing.** The window is built on the first show and reused. A page is built the first time
  it is shown. Conversations comes first, and later shows return to the page last shown. Opening
  from hidden puts keyboard focus on the current page's sidebar button.
- **Size.** It maps at 960 × 650 px, or at the size it last had, capped per axis by the smallest
  monitor less 48 px. The size is fixed for the first two frames so tiling compositors float it,
  then released so the user can resize.
- **Closing.** Closing hides the window and keeps it built. The daemon keeps running.
- **Capture.** The window takes part in capture hiding like the HUD. It unmaps for a capture and
  is mapped again after it, without a raise. Which window has focus then is up to the
  compositor. A window closed during a capture stays closed, and a show during a capture waits
  for it to end.
- **Layout.** The sidebar holds the brand row, which is also the drag handle, and the page
  buttons (32 px, selected on press). Its foot shows the version and the saved agent. The panel
  has a hairline edge, stays 8 px clear of the window edge on its free sides and clips its pages
  to its corners. Each page has its own 56 px header with a hairline under it, 32 px gutters
  and scrolling, and navigation is instant. Settings and Setup are cards of rows under muted
  headings. A row starts with its icon, and a short choice is a track of segments whose chosen
  one is an outlined chip.
- **Conversations.** The list is beside the transcript from a page width of about 600 px and one
  pane at a time below that. It is 224 px wide, or 288 px where the transcript keeps its room. A
  row has the title, how long ago ("5m ago", then the day after a week) and the start of the last
  reply. The current conversation says so instead. The last replies of the 50 newest are read one
  at a time, off the main thread. In the transcript each step starts with its mark: a check,
  a circled exclamation (failed), a barred circle (denied) or a small ring (didn't finish). A step
  that worked needs no word, and its outcome and time are in the tooltip. Delete asks for one
  confirmation. Windows and macOS have the page as a window of native controls, with the same
  rules, words and widths. There the transcript is one text to select from: the outcome and time
  are written after a step, a long step ends in a "Show more" link (with a button for the step at the caret), and one checkbox opens them
  all for the keyboard. It follows new messages only while its end is in view, and nothing that
  arrives moves the text, the selection or the focus.
- **Settings.** Controls edit a draft. The draft is saved only by Save or by Enter in the
  language or follow-up field. Save and Discard changes are enabled only while it differs from
  the saved settings. Before writing, untouched fields follow the current settings and deliberate
  edits win. A save is validated first. On success the header says "Applied" until the next edit
  or reopen, and the HUD edge and overlay follow at once. Applied means in effect, since the
  disk write comes later and a failed one arrives as a notice. A refused save keeps every draft
  and shows its error. Reopening the page keeps edited fields and takes the rest from the current
  settings. Fields the page does not edit are saved unchanged.
- **Agent and model.** "Conversation agent" offers Claude Code, Codex and OpenCode. An empty
  saved agent means Claude Code. Agent and model stay paired. Switching agents clears the draft
  model and model search. Choosing the same agent does not. The setup line describes only the
  saved agent. A returned model list does not mean that agent's login check passed. The inline
  picker asks for vision models on demand. It pages them eight at a time and caps the list at
  six plain row heights. "Default model" is separate from every returned ID. Rows show names
  and exact IDs. The picker shows loading, failure with Retry, no models and no matches.
  "Search models" only filters the cached list. It never edits the draft or enables Save. A
  selection missing from the list or hidden by search stays selected. Effort is visible only
  for Claude Code and Codex. Up and Down move between the default row and the filtered models,
  crossing page edges. Home and End jump to the first and last match. Page Up and Page Down
  turn pages and keep the row position where possible. Enter and Space keep GTK's normal
  activation. Hiding effort moves focus to the agent choice. Focus on Save, Discard changes
  or Dismiss moves on when they become unavailable. When activating a paging button disables
  it, focus moves to the first model row.
- **Custom HTML screens.** A switch under Screen, off by default, lets plugins and the agent show
  pages of their own. When WebKitGTK 6 or its sandbox can't be used, the row says why; the check
  runs off the main thread each time the page opens. The Windows and macOS settings windows have the
  switch too, and ask what is missing when they open or get the focus. The switch can be used
  whatever the row says. Turning it off closes open pages.
- **Voice.** Two switches, both off by default: "Say what fazai is doing" and "Read the start of the
  answer". The first one's description is the privacy promise, so it is always in sight: names of
  buttons and windows are said, typed text and commands never are, and all of it stays on this
  computer. The other rows show only while a switch is on. "Voice engine" says what the local model
  and the system voice bring before either is chosen. Neither is pressed until the user chooses,
  and the page never changes it, also when it fails: the reason shows beside it, with "Look again"
  and, for the local model, "Use the system voice". The local model's row shows size, source and
  licence, then Download with a progress bar and Cancel, then Test and "Remove the model". Nothing
  is fetched before Download is pressed. The system voice has a list each for English and Portuguese,
  "Default voice" first, four rows high at most, and says how many voices it leaves out because they
  may not work offline. Switching engines clears the chosen voices, since they belong to an engine.
  Test uses the draft and becomes Stop while it is heard. Downloading, removing and testing act at
  once; the rest waits for Save. The engine is asked off the main thread, and never while both
  switches are off. The Windows and macOS settings
  windows have all of this in native controls: progress is text, "Test the English voice" names what
  it tests, and Download reads Retry after a failure. There the system voice is the suggested one.
  When `fazai-voice` is missing, as in a build without Rust, the window says so and offers no download.
- **Approvals.** The choices are "Important steps", "Every change", "Commands only" and "Yolo".
  Commands only still asks before shell commands. Yolo asks for nothing and warns that even
  shell commands run without asking. "Require takeover detection" means fazai acts only while
  it can tell when the user touches the mouse or keyboard. Physical takeover pauses a turn.
  With keyboard focus in the HUD, Enter submits a non-blank open entry or allows a live
  approval. Esc dismisses an open entry. Without an open entry, it denies a live approval,
  cancels a busy turn, or closes the resting HUD. Key repeats do nothing. Closing the resting
  HUD leaves the Yolo idle marker while Yolo is on.
- **Plugins.** Between Settings and Setup, and absent when fazai runs without plugins. One row
  per plugin: name, a line about it and the switch. Pressing the row opens, in this order, its
  settings, its folders, what it may do, what one can say, its version and author ("Comes with
  fazai" for the built-in ones) and Remove: what one uses comes before what one reads. Turning on a
  plugin that asks for anything opens a question under its row with the full list, and only
  "Turn on" there does it. If the list changed meanwhile, the row asks again. Turning off never
  asks. Remove asks once, and built-in plugins have no Remove. A plugin that is on but failed shows
  its error, open or not. With none installed the page shows `fazai plugin install file.zip`. Every
  call to the plugin host runs off the main thread, and text from a plugin has its hidden characters
  made visible.
- **A plugin's settings.** The plugin declares them. A toggle is a switch, a number an entry with
  its unit, a slider a slider with its value beside it, a text an entry, and a choice a segmented
  control. When its labels don't fit side by side it is a menu instead: one line high like the other
  controls, long labels cut with "…" and whole in the tooltip, a check mark on the chosen line of the
  open list. Changes apply at once,
  without Save: an entry sends on Enter or when the focus leaves, a slider when it has rested for
  300 ms. A refusal shows under its control in the host's words, and the control goes back to the
  true value. "Reset" is there only while a value differs from its default. The list is read again
  every two seconds, which never touches a slider being held, text being typed or an open menu; a menu
  shows what changed meanwhile once it closes. A control that waits for the host stays sensitive and
  ignores presses, because GTK takes the focus off an insensitive one. The mouse wheel
  scrolls the page and never turns a slider.
- **Lists of paths.** A plugin's folders and its settings of paths look the same: a line that says
  what being in the list allows, one line per path, and "Add folder…" or "Add file…". That line is a
  warning when the plugin can also change and delete, and the chooser's title says it again, since
  adding is the user's yes. Folders the plugin asks for have a switch, paths the user added have
  Remove. Folders are added for reading only. Paths that aren't on this computer are still allowed,
  so one quiet line always counts them, and opens to show them with their Remove. A list with more
  than 6 others shows 5 and "Show all 9". A path the user just added and one with a warning or an
  error never fold away, and folding changes nothing about what is stored. A long path loses its
  start, not its end, and shows whole in its tooltip. Each change is applied to the list as it is
  then, so of several quick ones a refused one takes nothing else with it. When the desktop's
  chooser can't open, an entry takes its place.
- **Setup.** A card on top says whether anything needs fixing. Then eight checks in fixed order,
  each with a mark: a circled check, a circled exclamation, a triangle for an optional check that
  fails, or a small ring while unchecked. The first six match `fazai doctor`. They are the saved
  agent, Hex, takeover detection, virtual input, screen capture and accessibility. Browser
  extension and speaking aloud follow. These two and accessibility are optional and never count in
  the problem summary. Speaking aloud passes while it is off. The first row uses the saved agent's name. When the saved agent changes, that
  row is unchecked until the next report. The page shows the backend's text as written, and Check
  again asks the controller to run them again. It never probes or runs anything itself. Detail
  text is selectable and keyboard-focusable while shown. If hiding a detail or the browser link
  removes the focused control, focus moves to Check again. A disconnected browser extension shows
  "Install the browser extension", a keyboard-focusable link to
  [the extension page](https://nathabonfim59.github.io/fazai/browser). The shortcuts for the
  compositor fazai runs in (niri, sway or Hyprland) have a Copy button and mirror its file in
  `packaging/`, which is where the bindings are defined.
  On Windows and macOS the pane shows the chosen shortcuts instead.
- **Start at login.** The last group of Settings on Linux and Windows, and in the setup part on
  macOS. The switch acts at once, outside the draft, and shows what the system has: it looks again
  when the window comes back to the front. It is disabled, with the reason, for anything the user
  set up by hand, which fazai never changes.
- **Answering by shortcut.** The native capsule never has the focus, so Deny and Allow name a
  system-wide shortcut. A button keeps its size when its shortcut goes away.

## Views

`internal/ui/stage` draws what plugins show with GTK on Linux, and `internal/ui/winhud/stage_*.go`
draws the same on Windows and macOS, in pixels of its own. What they share without a toolkit, such
as columns, key names and image limits, is in `internal/ui/stage/kit`. [The plugin
API](plugins-api.md) says what authors can put in a view; this is how it looks and behaves.

- **Places.** Full screen is a layer surface under the capsule, on the monitor where it opened.
  A window opens at 1100 × 760 px or what the monitor has room for. The panel is 360 px wide, as
  high as its content, in the bottom right corner, or the top right one when the HUD is at the
  bottom. Full screen and panel are always dark, like the HUD. A window follows the theme.
- **Frame.** Title and quiet subtitle at the top left, a cross at the top right, the hint at the
  bottom right. Nothing lies in the capsule's place, and the capsule stays on top.
- **Slides.** One item, as large as fits. The next two and the one before are read ahead, and so
  are the images a plugin names in `preload`.
- **Grid.** Cards of 280 px or more with a 16:10 picture. Headings and dividers take a row. The
  item in focus has the blue ring and is scrolled into sight.
- **Stack.** One centered column, 760 px wide, or up to 1280 px when it has rows.
- **Rows.** Parts with a weight share the width that the others leave. When a part would get less
  than 140 px the row folds: its parts go below each other. Lines of text stay under 760 px.
- **Buttons.** The accent tone is the white primary button. A view starts with no button focused,
  so Space and Enter go to the plugin. Tab moves to the buttons, and from then on Space and Enter
  press the focused one.
- **Updates.** Showing a view again changes only what differs. Pictures stay until their
  successors are ready, so nothing flickers. Reduced motion turns off the scrolling animation.
- **Keyboard.** Esc always closes, before the content sees it. Full screen takes the keyboard,
  except while fazai thinks or acts, when keys belong to the windows underneath, and while the
  HUD asks for something. A panel never takes it. Where a system can leave the keyboard with a
  window the full screen covers (Windows, macOS), the takeover watcher tells of the user's Esc. It
  closes the full screen in front, once per press, and never one that also stopped a turn.
- **Images.** PNG, JPEG and GIF always work; a GIF shows its first frame. WebP needs
  webp-pixbuf-loader or glycin, and SVG needs librsvg or glycin. A file is known by its content,
  not its name. Images are decoded on two workers at the size they are shown, up to 100
  megapixels, and at most 160 MB of pixels are kept, except that the image on screen always is.
  Small images grow four times at most. See-through ones lie on a gray checkerboard. A missing,
  damaged or unsupported file is a plain sentence in the image's place. Windows and macOS decode
  in Go, so WebP always works there, and an animated one shows its first frame. SVG is drawn there
  by resvg, built to WebAssembly without any access to the system (`internal/ui/svg`): no scripts,
  nothing loaded from outside the file, 512 MB and 20 seconds at most. On macOS a large SVG is
  drawn at 1.6 megapixels and stretched.
- **HTML pages.** With "Custom HTML screens" on, a view can be a page, drawn by WebKitGTK 6 below
  the title bar. In a panel it is 270 px high. The library is opened the first time a page is
  shown and is no dependency. A page has no network, no clipboard, no dialogs and no files but
  its own folder. Only the user's own keys for copying put something of a page on the clipboard;
  fazai refuses what a script writes, also on Linux to the one of the middle button. fazai's own
  use of the pointer passes a page by. Its menus close and can't reopen while the HUD wants the keyboard. A page that
  hangs, crashes or sends too much is covered or replaced by one plain sentence, and Esc closes
  it as usual. Windows draws pages with WebView2 in a window inside the view's, and macOS with its
  own WebKit, under the same rules (`webview/page`). Both change with the system, so each page
  starts with a check of fazai's that looks for ways out; if it finds one, no page is shown until
  fazai starts again. Where the engine lacks something the rules need, no page is shown either.

Views take part in screenshot hiding and pointer pass-through like every surface.
`fazai-stage.css` holds their rules on Linux, scoped under `.fazai-stage` with `.fz-dark` or
`.fz-light`. The same colors for Windows and macOS are in `winhud/stage_type.go`; a test compares
them with the stylesheet.

## System tray

The tray is a StatusNotifierItem on the session bus. It registers with
`org.kde.StatusNotifierWatcher` at `/StatusNotifierWatcher`. Without a session bus or watcher,
no tray icon appears and fazai continues without a warning. While the bus stays available,
registration is tried again when a watcher appears or restarts. Primary activation is the Open
fazai action.

- **Icon.** A dark rounded square carries the state mark. Idle uses the capsule mark, listening
  a microphone, transcribing a waveform, thinking dots, acting a bolt, waiting an attention
  triangle, paused two bars, done a check and error a cross. Yolo adds a small triangle. Waiting,
  paused and error report NeedsAttention. The other states report Active.
- **Menu.** The flat order is "Talk", "Type a request", "New conversation", "Open fazai",
  "Yolo mode", "Pause" or "Resume", and "Quit". Type a request is enabled only in idle, done
  and error. Talk is enabled in those states and while listening, where it becomes "Stop
  listening". New conversation, Open fazai, Yolo mode and Quit are always enabled. Pause is
  enabled only while thinking, acting or paused, and paused changes it to Resume. Yolo mode is
  checked while on. Turning it off returns approvals to "Important steps". Disabled entries do
  nothing.

## Motion

- Morphs (size, scale): spring, 0.30 s, bounce 0.15. Opacity: same duration, no bounce.
- Windows and macOS draw the capsule on its way themselves, with the same `layout.Pose`. The plate
  grows around content that already stands in its final place. A button takes clicks once the plate
  covers it and is opaque. A guard ends every animation where it was heading, so no capture and no
  click of fazai's waits for one.
- With reduced motion, fades take 0.16 s. It follows the desktop's animation setting live, for
  the HUD and the overlay together, and applies from the first frame. Windows and macOS read it
  when the capsule opens, once a second while it moves, and for each click pulse.
  - The HUD jumps to its target size without a spring. The dot field’s braid stops and the
    working glint holds still. The exit fade and the state tint take 0.16 s.
  - A click pulse started in reduced mode stays at full radius, holds full opacity and fades
    over its last 0.16 s. The lead before the click is unchanged.
  - Switching on while visible ends a morph at its target. A running fade finishes from where
    it is within 0.16 s and is never lengthened. A tint already in flight keeps its duration.
    Rings on screen stop growing and keep their own fade.
  - Switching off moves nothing. The next morph springs and new pulses grow again.
- Exit fade 120 ms. "Done" confirmation 100 ms minimum; failure shown ≥ 600 ms.
- Hover is instant (no fade). Selection on press.
- Click pulse: ring expands 0 → 28 px radius and fades over ~450 ms, starting ~300 ms before the
  click is sent.

## HUD stylesheet

`internal/ui/style` is the single source for every value on this page. `fazai-hud.css` there
holds the authored rules with `fz_*` placeholders for metrics; `style.HUDCSS()` substitutes
them and prepends the generated `fazai_*` `@define-color`s. Every rule is scoped under the
`.fazai-hud` root class so the provider can load application-wide without leaking into the
window. The capsule is always dark: no media queries, all fills from the dark palette.

Classes on the root: `.fazai-hud` plus at most one state class — `.fazai-listening`,
`.fazai-transcribing`, `.fazai-thinking`, `.fazai-acting`, `.fazai-waiting`, `.fazai-paused`,
`.fazai-done`, `.fazai-error` (idle carries none). The state class recolors `.fazai-status-dot`
(component contrast) only. `.fazai-state-label` keeps the label color in every state.

Element classes: `.fazai-label`, `.fazai-tentative` (unstable words, still ≥ 4.5:1),
`.fazai-meta`, `.fazai-tabular` (numbers that change in place), `.fazai-command`,
`.fazai-approval-title`, `.fazai-approval-risk`, `.fazai-approval-box` and `.fazai-approval-detail`
in it (exact text, with hidden characters shown as U+FFFD), `button` (+`.fazai-primary` for the one
primary action, `.fazai-answer` for a button that answers, `.fazai-early` for a dimmed Allow,
`.fazai-close` for the corner button), `.fazai-key` (a key in a hint), `entry.fazai-entry`.
Focus is a 2 px `@fazai_focus` ring on interactive children only.

## Copy

Sentence case, plain words, present tense for steps ("Clicking “Send”", "Looking at the screen"),
no exclamation marks, "…" as one character.
