package tools

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
)

// appIDRe is the desktop-file ID alphabet (e.g. "firefox", "org.gnome.Nautilus"): it must start
// with an alphanumeric so an ID can never be read as an option, and has no path separator or
// shell metacharacter. The ID is passed as one argv element anyway; this keeps it meaningful.
var appIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

// parseAppID normalizes a desktop-file ID: surrounding space and a ".desktop" suffix are dropped.
func parseAppID(s string) (string, error) {
	id := strings.TrimSuffix(strings.TrimSpace(s), ".desktop")
	if !appIDRe.MatchString(id) {
		return "", fmt.Errorf("tools: launch_app: %q is not a desktop entry ID (letters, digits, \".\", \"_\", \"+\" and \"-\", e.g. \"firefox\" or \"org.gnome.Nautilus\")", s)
	}
	return id, nil
}

func launchAppDef() *toolDef {
	return &toolDef{
		name: "launch_app",
		desc: "Launch an installed application by its desktop entry ID (the .desktop file name without the suffix, e.g. \"firefox\", \"org.gnome.Nautilus\", \"kitty\"). " +
			"It starts the app; use windows afterwards to find its window. Fails if no such entry is installed.",
		args: append([]argSpec{
			{name: "app", typ: "string", required: true, desc: "Desktop entry ID, e.g. \"firefox\" or \"org.gnome.Nautilus.desktop\""},
		}, metaArgs()...),
		mutates: true,
		prepare: func(r *Registry, _ context.Context, args map[string]any) (Prepared, error) {
			id, err := parseAppID(argStr(args, "app"))
			if err != nil {
				return Prepared{}, err
			}
			label := argStr(args, "label")
			if label == "" {
				label = id
			}
			gen := r.generation()
			step := core.Step{Tool: "launch_app", Title: fmt.Sprintf("Launching “%s”", label),
				Detail: "launch desktop entry " + id, Note: agentNote(args)}
			return Prepared{Step: step, Run: func(ctx context.Context) (mcp.CallResult, error) {
				if err := ctx.Err(); err != nil {
					return mcp.CallResult{}, err
				}
				if err := r.verifyTarget(ctx, ground{gen: gen}); err != nil {
					return mcp.CallResult{}, err
				}
				err := r.runHelper(ctx, helper{tool: "launch_app", argv: []string{"gtk-launch", id},
					timeout: helperTimeout, hint: "; check that a desktop entry named " + id + " is installed"})
				if err != nil {
					return mcp.CallResult{}, err
				}
				return textResult(fmt.Sprintf("Launched %s.", id)), nil
			}}, nil
		},
	}
}

// openURLWait is how long open_url and open_file wait for xdg-open to report a failure. Without a desktop
// environment it knows (niri, sway), xdg-open runs the app itself and exits only when the
// app does, so one still running after this has found one.
const openURLWait = 3 * time.Second

// xdgOpen runs xdg-open and never kills it: it may be the user's browser or editor by then, with
// their work in it. target starts with "http" or "/", so it can't be read as an option. running
// means it was still going after the wait.
func (r *Registry) xdgOpen(ctx context.Context, tool, target, hint string) (running bool, err error) {
	c, err := r.newCmd([]string{"xdg-open", target}, nil, 0)
	if err != nil {
		return false, err
	}
	c.Lifetime, c.KeepRunning = Detached, true
	res, waiting, err := r.execute(ctx, c, openURLWait)
	switch {
	case err != nil:
		return false, failure(ctx, tool, err)
	case !waiting && res.ExitCode != 0:
		return false, fmt.Errorf("tools: %s: xdg-open failed (exit %d); %s", tool, res.ExitCode, hint)
	}
	return waiting, nil
}

func (r *Registry) openURL(ctx context.Context, url string) (string, error) {
	running, err := r.xdgOpen(ctx, "open_url", url, "check that a default browser is configured")
	switch {
	case err != nil:
		return "", err
	case running:
		return fmt.Sprintf("Opening %s in the default browser. Take a screenshot to see whether it has loaded.", url), nil
	}
	return fmt.Sprintf("Opened %s in the default browser.", url), nil
}

func (r *Registry) openTarget(ctx context.Context, t openTarget) (string, error) {
	running, err := r.xdgOpen(ctx, "open_file", t.path, "check that an app is set for this kind of file")
	switch {
	case err != nil:
		return "", err
	case running:
		return fmt.Sprintf("Opening %s in its default app. Take a screenshot to see whether it has loaded.", t.path), nil
	}
	return fmt.Sprintf("Opened %s in its default app.", t.path), nil
}

func openURLDef() *toolDef {
	return &toolDef{
		name: "open_url",
		desc: "Open an http or https URL in the user's default browser. Other schemes are refused.",
		args: append([]argSpec{
			{name: "url", typ: "string", required: true, desc: "The http:// or https:// URL to open"},
		}, metaArgs()...),
		mutates: true,
		prepare: func(r *Registry, _ context.Context, args map[string]any) (Prepared, error) {
			s, u, err := validateURL(argStr(args, "url"))
			if err != nil {
				return Prepared{}, err
			}
			gen := r.generation()
			step := core.Step{Tool: "open_url", Title: fmt.Sprintf("Opening %s", u.Hostname()),
				Detail: "open " + s, Note: agentNote(args)}
			return Prepared{Step: step, Run: func(ctx context.Context) (mcp.CallResult, error) {
				if err := ctx.Err(); err != nil {
					return mcp.CallResult{}, err
				}
				if err := r.verifyTarget(ctx, ground{gen: gen}); err != nil {
					return mcp.CallResult{}, err
				}
				text, err := r.openURL(ctx, s)
				if err != nil {
					return mcp.CallResult{}, err
				}
				return textResult(text), nil
			}}, nil
		},
	}
}
