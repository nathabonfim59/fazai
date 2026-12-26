package plugin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nathabonfim59/fazai/docs"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/permtext"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// The tools that let the agent work on plugins themselves, for "make a plugin out of this".
const (
	toolGuide  = "plugin_guide"
	toolCreate = "plugin_create"
	toolList   = "plugin_list"

	base64Prefix = "base64:" // a file of plugin_create that isn't text
)

// SeesRequests is said wherever the user agrees to a plugin: no permission covers it.
const SeesRequests = "Like every plugin, it sees what you ask fazai and what fazai answers."

func agentTools() []mcp.Tool {
	none := json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
	return []mcp.Tool{
		{Name: toolGuide, InputSchema: none, Description: "Read how to write a fazai plugin: the manifest, permissions and every function, and whether HTML pages can be shown now. Read it before plugin_create."},
		{Name: toolList, InputSchema: none, Description: "List the installed fazai plugins: whether each is on, why it isn't running, its tools, phrases and permissions."},
		{Name: toolCreate, Description: "Install a fazai plugin you wrote and turn it on, for example when the user asks to make a plugin out of what you just did together, or for a screen of their own. " +
			"The user is always asked first and sees every permission, so ask for no more than the plugin needs. Read plugin_guide before. " +
			"The files are checked before the user is asked; an error says what to fix.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"The plugin's id, the same as in plugin.json"},` +
				`"files":{"type":"object","description":"Every file of the plugin: its path, such as plugin.json, main.lua or web/board.html, and its text. For a file that isn't text, such as a small picture, write base64: and then the data","additionalProperties":{"type":"string"}},` +
				`"replace":{"type":"boolean","description":"Replace the installed plugin with this id. Its data is kept"}` +
				`},"required":["id","files"],"additionalProperties":false}`)},
	}
}

func (m *Manager) prepareAgentTool(ctx context.Context, name string, raw json.RawMessage) (tools.Prepared, bool, error) {
	switch name {
	case toolGuide, toolList:
		var args struct{}
		if err := strictArgs(raw, &args); err != nil {
			return tools.Prepared{}, true, fmt.Errorf("%s: %w", name, err)
		}
		title, text := "Reading how plugins work", m.guideText
		if name == toolList {
			title, text = "Looking at your plugins", m.listText
		}
		return tools.Prepared{
			Step: core.Step{Tool: name, Title: title},
			Run:  func(context.Context) (mcp.CallResult, error) { return textResult(text(), false), nil },
		}, true, nil
	case toolCreate:
		p, err := m.prepareCreate(ctx, raw)
		if err != nil && ctx.Err() == nil {
			err = fmt.Errorf("%s: %w", toolCreate, err)
		}
		return p, true, err
	}
	return tools.Prepared{}, false, nil
}

func (m *Manager) guideText() string {
	now := "HTML pages can be shown right now."
	if why := m.htmlOff(); why != "" {
		now = "HTML pages can't be shown right now: " + why + ". Only the user can change that; you can't. Use a view made of blocks."
	}
	return now + "\n\n" + docs.PluginsAPI
}

func strictArgs(raw json.RawMessage, into any) error {
	if s := strings.TrimSpace(string(raw)); s == "" || s == "null" {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("the arguments aren't right: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

func createFiles(in map[string]string) (map[string][]byte, error) {
	files := make(map[string][]byte, len(in))
	for n, s := range in {
		data := []byte(s)
		if enc, ok := strings.CutPrefix(s, base64Prefix); ok {
			var err error
			if data, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(enc), "")); err != nil {
				return nil, fmt.Errorf("the file %q isn't valid base64", clip(n, 80))
			}
		}
		files[n] = data
	}
	return files, nil
}

// prepareCreate checks the plugin fully, short of installing it: what the user is asked about is
// a plugin that loads.
func (m *Manager) prepareCreate(ctx context.Context, raw json.RawMessage) (tools.Prepared, error) {
	var none tools.Prepared
	var args struct {
		ID      string            `json:"id"`
		Files   map[string]string `json:"files"`
		Replace bool              `json:"replace"`
	}
	if len(raw) > 8<<20 {
		return none, errors.New("the plugin is larger than 8 MB")
	}
	if err := strictArgs(raw, &args); err != nil {
		return none, err
	}
	if err := CheckID(args.ID); err != nil {
		return none, err
	}
	files, err := createFiles(args.Files)
	if err != nil {
		return none, err
	}
	b, err := newBundle(files, false)
	if err != nil {
		return none, err
	}
	mf := b.manifest
	if mf.ID != args.ID {
		return none, fmt.Errorf("plugin.json has the id %q, not %q", mf.ID, args.ID)
	}
	if m.isBuiltIn(mf.ID) {
		return none, fmt.Errorf("%q comes with fazai and can't be replaced; choose another id", mf.ID)
	}
	in, _, err := m.dryLoad(ctx, b)
	if err != nil {
		return none, err
	}
	for _, d := range in.tools {
		if ref, taken := m.snap.Load().byName[d.full]; m.reserved[d.full] || taken && ref.in.id != mf.ID {
			return none, fmt.Errorf("there is already a tool called %s; choose another name", d.full)
		}
	}
	var agree agreement
	title := "Making the plugin " + mf.Name
	detail := "Install a new plugin and turn it on: "
	if old := m.current(mf.ID); old != nil {
		if !args.Replace {
			return none, fmt.Errorf("the plugin %q is already installed; pass \"replace\": true to replace it, or choose another id", mf.ID)
		}
		if old.entry.Link != "" {
			return none, fmt.Errorf("%q is linked to the folder %s, where the user is working on it; it can't be replaced", mf.ID, old.entry.Link)
		}
		agree.replaces = unreadable
		version := unreadable
		if old.b != nil {
			agree.replaces, version = old.b.hash, old.b.manifest.Version
		}
		title = "Replacing the plugin " + mf.Name
		detail = fmt.Sprintf("REPLACE the installed plugin %s, version %s, and turn on the new one: ", mf.ID, version)
	}
	detail += fmt.Sprintf("“%s”, id %s, version %s.\n", mf.Name, mf.ID, mf.Version)
	you, err := m.asking(mf, m.choices(mf.ID)) // it keeps what the user chose
	if err != nil {
		return none, err
	}
	agree.places = you.places
	s := sentences(mf, m.opt.Home, you, true)
	if len(s) > 0 {
		detail += "It will be allowed to:\n• " + strings.Join(s, "\n• ") + "\n"
	} else {
		detail += "It asks for no permissions.\n"
	}
	detail += SeesRequests
	return tools.Prepared{
		Step:    core.Step{Tool: toolCreate, Title: cleanLine(title, maxTitle), Detail: detail},
		Mutates: true, MandatoryApproval: true, AlwaysAsk: true, // it stays installed, so yolo asks too
		Prose: true,
		Run: func(ctx context.Context) (mcp.CallResult, error) {
			if err := ctx.Err(); err != nil {
				return mcp.CallResult{}, err
			}
			res, err := m.install(b, "", &agree)
			if err != nil {
				return textResult("The plugin was not installed: "+err.Error(), true), nil
			}
			return createdText(res, b.warnings()), nil
		},
	}, nil
}

func createdText(res Installed, warnings []string) mcp.CallResult {
	i := res.Info
	if i.Error != "" {
		return textResult(fmt.Sprintf("The plugin %s is installed but has a problem: %s\nFix the files and call %s again with \"replace\": true.", i.ID, i.Error, toolCreate), true)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The plugin %s is installed and on.\n", i.ID)
	writeList(&b, "Tools, from the next request on", i.Tools)
	writeList(&b, "The user can say", i.Phrases)
	for _, s := range i.Secrets {
		if !s.Set {
			fmt.Fprintf(&b, "The user still has to set a secret, in a terminal: fazai plugin secret %s %s\n", i.ID, s.Name)
		}
	}
	for _, w := range warnings {
		b.WriteString("Warning: " + w + "\n")
	}
	return textResult(strings.TrimSpace(b.String()), false)
}

func writeList(b *strings.Builder, what string, items []string) {
	const most = 40
	if len(items) == 0 {
		return
	}
	more := ""
	if len(items) > most {
		more = fmt.Sprintf(" and %d more", len(items)-most)
		items = items[:most]
	}
	fmt.Fprintf(b, "%s: %s%s\n", what, strings.Join(items, ", "), more)
}

func (m *Manager) listText() string {
	infos := m.snap.Load().infos
	if len(infos) == 0 {
		return "There are no plugins."
	}
	var b strings.Builder
	for _, i := range infos {
		state := "on"
		if !i.Enabled {
			state = "off"
		}
		if i.BuiltIn {
			state += ", comes with fazai"
		}
		fmt.Fprintf(&b, "%s: %s %s (%s)\n", i.ID, i.Name, i.Version, state)
		if i.Description != "" {
			b.WriteString(i.Description + "\n")
		}
		if i.Error != "" && i.Enabled {
			b.WriteString("Problem: " + i.Error + "\n")
		}
		writeList(&b, "Tools", i.Tools)
		writeList(&b, "Phrases", i.Phrases)
		may := make([]string, len(i.Permissions))
		for n, s := range i.Permissions {
			may[n] = permtext.Flat(s)
		}
		writeList(&b, "Allowed to", may)
		b.WriteByte('\n')
	}
	return clipBytes(strings.TrimSpace(b.String()), maxResult)
}
