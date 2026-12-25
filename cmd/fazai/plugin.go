package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/plugin"
	"github.com/nathabonfim59/fazai/plugins"
)

const pluginUsage = `usage: fazai plugin <command>

  list                          show every plugin
  info <id>                     what a plugin does and may do
  install <zip or folder>       install or update a plugin, then ask to turn it on
      --yes                     turn it on without asking
      --link                    use the folder where it is, for writing a plugin
  on <id>, off <id>             turn a plugin on or off
  remove <id>                   delete an installed plugin
  folder <id>                   show the folders you let a plugin read
  folder <id> add <folder>      let it read one more; remove takes it back
      --write                   let it also change and delete the files in it
  secret <id> <NAME>            set a value the plugin uses, typed or from stdin; empty forgets it
  send <id> [text]              give a message to a running plugin and print its answer
  new <id> [folder]             start a plugin
  check <folder or zip>         look for mistakes without installing
  test <folder or zip> [script] try it without installing, screen or agent; the steps come from
                                the script, its test.txt, or stdin ("-")
  pack <folder> [out.zip]       make a zip to share
`

// pluginCmd is one run of `fazai plugin`; tests replace its streams.
type pluginCmd struct {
	in      *os.File
	out     io.Writer
	builtIn fs.FS
	ctx     context.Context
}

func runPlugin(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	c := &pluginCmd{in: os.Stdin, out: os.Stdout, builtIn: plugins.FS, ctx: ctx}
	return c.run(args)
}

func (c *pluginCmd) run(args []string) error {
	if len(args) == 0 {
		return errors.New(pluginUsage)
	}
	name, args := args[0], args[1:]
	flags := flag.NewFlagSet("plugin "+name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	yes := flags.Bool("yes", false, "")
	link := flags.Bool("link", false, "")
	write := flags.Bool("write", false, "")
	var rest []string
	// Flags may come before or after the other arguments. A message is taken as it is.
	for len(args) > 0 && name != "send" {
		if err := flags.Parse(args); err != nil {
			return fmt.Errorf("plugin %s: %w\n\n%s", name, err, pluginUsage)
		}
		if args = flags.Args(); len(args) > 0 {
			rest = append(rest, args[0])
			args = args[1:]
		}
	}
	if name == "send" {
		rest = args
	}
	if (*yes || *link) && name != "install" {
		return fmt.Errorf("--yes and --link are for plugin install\n\n%s", pluginUsage)
	}
	if *write && name != "folder" {
		return fmt.Errorf("--write is for plugin folder\n\n%s", pluginUsage)
	}
	need := func(min, max int) error {
		if len(rest) < min || len(rest) > max {
			return fmt.Errorf("plugin %s: wrong number of arguments\n\n%s", name, pluginUsage)
		}
		return nil
	}
	type command struct {
		min, max int
		run      func() error
	}
	cmd, ok := map[string]command{
		"list":    {0, 0, c.list},
		"info":    {1, 1, func() error { return c.info(rest[0]) }},
		"install": {1, 1, func() error { return c.install(rest[0], *link, *yes) }},
		"on":      {1, 1, func() error { return c.turnOn(rest[0]) }},
		"off":     {1, 1, func() error { return c.turnOff(rest[0]) }},
		"remove":  {1, 1, func() error { return c.remove(rest[0]) }},
		"folder":  {1, 3, func() error { return c.folder(rest, *write) }},
		"secret":  {2, 2, func() error { return c.secret(rest[0], rest[1]) }},
		"send":    {1, 1 << 20, func() error { return c.send(rest[0], rest[1:]) }},
		"new":     {1, 2, func() error { return c.scaffold(rest) }},
		"check":   {1, 1, func() error { return c.check(rest[0]) }},
		"test":    {1, 2, func() error { return c.test(rest) }},
		"pack":    {1, 2, func() error { return c.pack(rest) }},
	}[name]
	if !ok {
		return fmt.Errorf("unknown plugin command %q\n\n%s", name, pluginUsage)
	}
	if err := need(cmd.min, cmd.max); err != nil {
		return err
	}
	if err := cmd.run(); err != nil {
		// The text may quote a plugin's files: nothing in it may reach the terminal as a command.
		return errors.New(plugin.Printable(err.Error()))
	}
	return nil
}

func (c *pluginCmd) printf(format string, args ...any) {
	fmt.Fprint(c.out, plugin.Printable(fmt.Sprintf(format, args...)))
}

// manager works on the plugin folder without running anything.
func (c *pluginCmd) manager() (*plugin.Manager, error) {
	return plugin.New(plugin.Options{BuiltIn: c.builtIn,
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))})
}

// admin is the running daemon, so that a change applies at once, or else the plugin folder.
func (c *pluginCmd) admin() (plugin.Admin, func(), error) {
	client, err := ipc.Dial(c.ctx, "")
	if err == nil {
		return plugin.Remote(client), func() { client.Close() }, nil
	}
	if !errors.Is(err, ipc.ErrNotRunning) {
		return nil, nil, err
	}
	m, err := c.manager()
	if err != nil {
		return nil, nil, err
	}
	return m.Local(), func() { m.Close() }, nil
}

// with runs fn with the admin.
func (c *pluginCmd) with(fn func(plugin.Admin) error) error {
	a, done, err := c.admin()
	if err != nil {
		return err
	}
	defer done()
	return fn(a)
}

func pluginState(i plugin.Info) string {
	switch {
	case !i.Enabled:
		return "off"
	case i.Error != "":
		return "problem"
	}
	return "on"
}

func (c *pluginCmd) list() error {
	return c.with(func(a plugin.Admin) error {
		all, err := a.All(c.ctx)
		if err != nil {
			return err
		}
		width := 0
		for _, i := range all {
			width = max(width, len(i.ID))
		}
		for _, i := range all {
			from := "installed"
			switch {
			case i.BuiltIn:
				from = "comes with fazai"
			case i.Linked:
				from = "linked to " + i.Folder
			}
			c.printf("%-*s  %-7s  %s %s (%s)\n", width, i.ID, pluginState(i), i.Name, i.Version, from)
			if i.Enabled && i.Error != "" {
				c.printf("%-*s  %s\n", width, "", i.Error)
			}
		}
		return nil
	})
}

func (c *pluginCmd) info(id string) error {
	return c.with(func(a plugin.Admin) error {
		i, err := a.Get(c.ctx, id)
		if err != nil {
			return err
		}
		c.printf("%s %s (%s), %s\n", i.Name, i.Version, i.ID, pluginState(i))
		if i.Description != "" {
			c.printf("%s\n", i.Description)
		}
		if i.Author != "" {
			c.printf("By %s\n", i.Author)
		}
		if i.Error != "" {
			c.printf("Problem: %s\n", i.Error)
		}
		c.permissions(i)
		c.section("Tools", i.Tools)
		c.section("Phrases", i.Phrases)
		for _, s := range i.Secrets {
			state := "not set"
			if s.Set {
				state = "set"
			}
			c.printf("Secret %s: %s\n", s.Name, state)
		}
		if i.Folder != "" {
			c.printf("Folder: %s\n", i.Folder)
		}
		c.printf("Data: %s\n", i.DataDir)
		return nil
	})
}

func (c *pluginCmd) section(title string, items []string) {
	if len(items) == 0 {
		return
	}
	c.printf("%s:\n", title)
	for _, s := range items {
		c.printf("  %s\n", s)
	}
}

func (c *pluginCmd) permissions(i plugin.Info) {
	if len(i.Permissions) == 0 {
		c.printf("It asks for no permissions.\n")
	} else {
		c.section("It may", i.Permissions)
	}
	c.printf("%s\n", plugin.SeesRequests)
}

func (c *pluginCmd) install(path string, link, yes bool) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return c.with(func(a plugin.Admin) error {
		res, err := a.Install(c.ctx, path, link)
		if err != nil {
			return err
		}
		i := res.Info
		if res.Replaced != "" {
			c.printf("Updated %s from %s to %s.\n", i.Name, res.Replaced, i.Version)
		} else {
			c.printf("Installed %s %s.\n", i.Name, i.Version)
		}
		if res.Kept {
			c.printf("It stays on: it asks for nothing new.\n")
			return c.problem(a, i.ID)
		}
		return c.offer(a, i, yes)
	})
}

// offer shows what a plugin may do and turns it on when the user agrees.
func (c *pluginCmd) offer(a plugin.Admin, i plugin.Info, yes bool) error {
	c.permissions(i)
	if !yes {
		if !isTerminal(c.in) {
			c.printf("It is off. To turn it on: fazai plugin on %s\n", i.ID)
			return nil
		}
		c.printf("Turn it on? [y/N] ")
		line, err := bufio.NewReader(c.in).ReadString('\n')
		if err != nil && line == "" {
			return nil
		}
		if s := strings.ToLower(strings.TrimSpace(line)); s != "y" && s != "yes" {
			c.printf("It is off.\n")
			return nil
		}
	}
	// The hash ties the answer to the files whose permissions were just shown.
	if err := a.Enable(c.ctx, i.ID, i.Hash); err != nil {
		return err
	}
	return c.problem(a, i.ID)
}

// problem reports how a plugin that was turned on is doing.
func (c *pluginCmd) problem(a plugin.Admin, id string) error {
	i, err := a.Get(c.ctx, id)
	if err != nil {
		return err
	}
	if i.Error != "" {
		return fmt.Errorf("%s has a problem: %s", i.Name, i.Error)
	}
	c.printf("%s is on.\n", i.Name)
	for _, s := range i.Secrets {
		if !s.Set {
			c.printf("It needs a value from you: fazai plugin secret %s %s\n", id, s.Name)
		}
	}
	return nil
}

func (c *pluginCmd) turnOn(id string) error {
	return c.with(func(a plugin.Admin) error {
		i, err := a.Get(c.ctx, id)
		if err != nil {
			return err
		}
		// Naming the plugin is the yes; the list says to what.
		c.permissions(i)
		if err := a.Enable(c.ctx, id, i.Hash); err != nil {
			return err
		}
		return c.problem(a, id)
	})
}

func (c *pluginCmd) turnOff(id string) error {
	return c.with(func(a plugin.Admin) error {
		if err := a.Disable(c.ctx, id); err != nil {
			return err
		}
		c.printf("%s is off.\n", id)
		return nil
	})
}

func (c *pluginCmd) remove(id string) error {
	return c.with(func(a plugin.Admin) error {
		i, err := a.Get(c.ctx, id)
		if err != nil {
			return err
		}
		if err := a.Remove(c.ctx, id); err != nil {
			return err
		}
		c.printf("Removed %s.\n", id)
		if entries, err := os.ReadDir(i.DataDir); err == nil && len(entries) > 0 {
			c.printf("The files it made are still in %s\n", i.DataDir)
		}
		return nil
	})
}

func (c *pluginCmd) folder(args []string, write bool) error {
	return c.with(func(a plugin.Admin) error {
		id := args[0]
		if len(args) > 1 {
			if len(args) != 3 || args[1] != "add" && args[1] != "remove" {
				return fmt.Errorf("say plugin folder %s add <folder>, or remove <folder>", id)
			}
			if write && args[1] != "add" {
				return errors.New("--write goes with add; remove takes back everything")
			}
			path, err := filepath.Abs(args[2])
			if err != nil {
				return err
			}
			if err := a.SetFolder(c.ctx, id, path, args[1] == "add", write); err != nil {
				return err
			}
		}
		i, err := a.Get(c.ctx, id)
		if err != nil {
			return err
		}
		if len(i.Folders) == 0 {
			c.printf("%s has no folders from you.\n", i.Name)
		}
		for _, f := range i.Folders {
			if slices.Contains(i.Changes, f) {
				f += "  (read, change and delete)"
			}
			c.printf("%s\n", f)
		}
		return nil
	})
}

func (c *pluginCmd) secret(id, name string) error {
	return c.with(func(a plugin.Admin) error {
		var value string
		if isTerminal(c.in) {
			c.printf("%s: ", name)
			line, err := readHidden(c.in)
			c.printf("\n")
			if err != nil {
				return err
			}
			value = line
		} else {
			data, err := io.ReadAll(io.LimitReader(c.in, 1<<20))
			if err != nil {
				return err
			}
			value = string(data)
		}
		value = strings.TrimRight(value, "\r\n")
		if err := a.SetSecret(c.ctx, id, name, value); err != nil {
			return err
		}
		if value == "" {
			c.printf("%s is forgotten.\n", name)
		} else {
			c.printf("%s is set.\n", name)
		}
		return nil
	})
}

func (c *pluginCmd) send(id string, words []string) error {
	return c.with(func(a plugin.Admin) error {
		text := strings.Join(words, " ")
		if len(words) == 0 {
			if isTerminal(c.in) {
				return errors.New("give the message as text, or on stdin")
			}
			data, err := io.ReadAll(io.LimitReader(c.in, 1<<20+1))
			if err != nil {
				return err
			}
			text = string(data)
		}
		if len(text) > 1<<20 {
			return errors.New("the message is larger than 1 MB")
		}
		out, err := a.Send(c.ctx, id, text)
		if err != nil {
			return err
		}
		// Meant for a program: as it is, unless a person is looking.
		if f, ok := c.out.(*os.File); ok && isTerminal(f) {
			out = plugin.Printable(out)
		}
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		_, err = io.WriteString(c.out, out)
		return err
	})
}

func (c *pluginCmd) check(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	m, err := c.manager()
	if err != nil {
		return err
	}
	defer m.Close()
	rep, err := m.Check(c.ctx, path)
	if err != nil {
		return err
	}
	c.printf("%s %s (%s): %d files, no mistakes found.\n", rep.Name, rep.Version, rep.ID, len(rep.Files))
	c.permissions(plugin.Info{PluginInfo: rep.PluginInfo})
	c.section("Tools", rep.Tools)
	c.section("Phrases", rep.Phrases)
	for _, w := range rep.Warnings {
		c.printf("Warning: %s\n", w)
	}
	return nil
}

func (c *pluginCmd) test(args []string) error {
	path, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	opt := plugin.TryOptions{Path: path, In: c.in, Out: c.out, Typed: isTerminal(c.in)}
	if len(args) > 1 {
		opt.Script = args[1]
	}
	problems, err := plugin.Try(c.ctx, opt)
	if err == nil && problems > 0 {
		err = fmt.Errorf("the test found %s", plural(problems, "problem"))
	}
	return err
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func (c *pluginCmd) pack(args []string) error {
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	var buf strings.Builder
	rep, err := plugin.Pack(dir, &buf)
	if err != nil {
		return err
	}
	out := rep.ID + "-" + rep.Version + ".zip"
	if len(args) > 1 {
		out = args[1]
	} else if strings.ContainsAny(out, `/\:`) {
		out = rep.ID + ".zip"
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists", out)
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, buf.String())
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(out))
	}
	c.printf("Packed %d files into %s\n", len(rep.Files), out)
	for _, w := range rep.Warnings {
		c.printf("Warning: %s\n", w)
	}
	return nil
}

const newPluginMain = `-- What this can do is described in the plugin reference:
-- https://github.com/nathabonfim59/fazai/blob/main/docs/plugins-api.md

fazai.tool {
  name = "hello",
  description = "Say hello to someone. Replace this with what your plugin does.",
  params = {
    name = { type = "string", description = "Who to greet", required = true },
  },
  title = "Saying hello",
  run = function(args)
    return "Hello, " .. args.name
  end,
}

fazai.phrase {
  match = "say hello to {name}",
  run = function(c)
    return "Hello, " .. c.name
  end,
}
`

func (c *pluginCmd) scaffold(args []string) error {
	id := args[0]
	if err := plugin.CheckID(id); err != nil {
		return err
	}
	dir := id
	if len(args) > 1 {
		dir = args[1]
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err != nil {
		return err
	} else if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() != ".git" }) {
		return fmt.Errorf("the folder %s isn't empty", dir)
	}
	title := strings.ReplaceAll(id, "-", " ")
	manifest, err := json.MarshalIndent(plugin.Manifest{
		ID: id, Name: strings.ToUpper(title[:1]) + title[1:], Version: "0.1.0", API: 1,
		Description: "Says hello", Main: "main.lua",
	}, "", "  ")
	if err != nil {
		return err
	}
	for name, text := range map[string]string{"plugin.json": string(manifest) + "\n", "main.lua": newPluginMain} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return err
		}
	}
	c.printf("Made %s. Try it with: fazai plugin install --link %s\n", dir, dir)
	return nil
}

// restoreOnInterrupt keeps Ctrl+C from leaving a terminal that shows nothing one types.
func restoreOnInterrupt(restore func()) (stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	go func() {
		if _, ok := <-ch; ok {
			restore()
			os.Exit(130)
		}
	}()
	return func() { signal.Stop(ch); close(ch) }
}
