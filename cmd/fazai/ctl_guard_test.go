package main

// What a command that fazai runs may do through `fazai ctl`: a child process calls the daemon's
// real socket, and the socket has to tell from the kernel whose child it is.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/ownproc"
	"github.com/nathabonfim59/fazai/internal/tools"
)

func TestCtlHelper(t *testing.T) {
	i := slices.Index(os.Args, "ctl-call")
	if i < 0 {
		t.Skip("only as a helper")
	}
	// The parent sends a line once it knows this process.
	if _, err := os.Stdin.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if args := os.Args[i+1:]; args[0] == "raw" {
		c, err := ipc.Dial(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := c.Call(t.Context(), args[1], mcp.CallParams{Session: "s", RequestID: "r", Name: "screenshot"}, nil); err != nil {
			t.Fatal("refused: ", err)
		}
		return
	}
	if err := runCtl(os.Args[i+1:]); err != nil {
		t.Fatal("refused: ", err)
	}
}

// fromCommand runs `fazai ctl args` as a child of a command, or as the user's own program. answer
// is what the user says to a question; the questions are returned.
func (h *harness) fromCommand(ours, answer bool, args ...string) (out string, asked []tools.Prepared) {
	h.t.Helper()
	reg, err := tools.New(tools.Dependencies{})
	if err != nil {
		h.t.Fatal(err)
	}
	ctx := tools.WithInvoker(h.t.Context(), func(ctx context.Context, name string, raw json.RawMessage) (mcp.CallResult, error) {
		p, err := reg.Prepare(ctx, name, raw)
		if err != nil {
			return mcp.CallResult{}, err
		}
		if asked = append(asked, p); !answer {
			return mcp.CallResult{IsError: true}, nil
		}
		return p.Run(ctx)
	})
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestCtlHelper", "ctl-call"}, args...)...)
	cmd.Env = append(os.Environ(), "FAZAI_SOCKET="+h.sock)
	in, err := cmd.StdinPipe()
	if err != nil {
		h.t.Fatal(err)
	}
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		h.t.Fatal(err)
	}
	if ours {
		_, own := ownproc.Begin(ctx, "A command", "")
		own.Started(cmd.Process.Pid, nil)
		defer own.End()
	}
	if _, err := in.Write([]byte("\n")); err != nil {
		h.t.Fatal(err)
	}
	_ = cmd.Wait() // what it printed tells
	return buf.String(), asked
}

func TestCtlFromACommand(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	mode := func() core.ApprovalMode { return h.ctl.Settings().Approvals }

	for _, args := range [][]string{{"approve"}, {"deny"}, {"resume"}, {"new"}, {"ask", "say hi"}, {"talk"}, {"talk", "start"}, {"talk", "stop"}} {
		if out, asked := h.fromCommand(true, true, args...); !strings.Contains(out, "only you can do this") || len(asked) != 0 {
			t.Errorf("%v from a command: %q, %d questions", args, out, len(asked))
		}
		if args[0] == "ask" || args[0] == "talk" {
			if st := h.ctl.Status(); st.State != core.StateIdle || len(st.Conversation.Messages) != 0 {
				t.Errorf("%v from a command: %q, %d messages", args, st.State, len(st.Conversation.Messages))
			}
			continue // TestCtl… runs the user's own
		}
		if out, _ := h.fromCommand(false, true, args...); strings.Contains(out, "only you can do this") {
			t.Errorf("%v of the user's own was refused: %q", args, out)
		}
	}
	for _, args := range [][]string{{"yolo", "on"}, {"yolo", "toggle"}} {
		out, asked := h.fromCommand(true, false, args...)
		if len(asked) != 1 || !asked[0].AlwaysAsk || !strings.Contains(asked[0].Step.Detail, "A command asked for this, not you.") {
			t.Fatalf("%v: asked %+v", args, asked)
		}
		if !strings.Contains(out, "didn't agree") || mode() == core.ApproveYolo {
			t.Errorf("%v after a no: %q, now %q", args, out, mode())
		}
	}
	for _, free := range []string{"status", "cancel"} {
		if out, asked := h.fromCommand(true, false, free); strings.Contains(out, "refused") || len(asked) != 0 {
			t.Errorf("%s: %q", free, out)
		}
	}
	// A yes waits for the request to end; any change of the user's meanwhile wins.
	if out, _ := h.fromCommand(true, true, "yolo", "on"); !strings.Contains(out, "when this request is over") || mode() == core.ApproveYolo {
		t.Errorf("after a yes: %q, now %q", out, mode())
	}
	if out, asked := h.fromCommand(false, false, "yolo", "on"); len(asked) != 0 || mode() != core.ApproveYolo {
		t.Errorf("the user's own: %q, %d questions, now %q", out, len(asked), mode())
	}
	if out, asked := h.fromCommand(true, false, "yolo", "off"); len(asked) != 0 || mode() != core.ApproveConsequential {
		t.Errorf("off from a command: %q, %d questions, now %q", out, len(asked), mode())
	}
}

// A command could read the agent's capability from its environment. That must not give it the tools.
func TestToolsFromACommand(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	for _, method := range []string{"tools.list", "tools.call", "tools.cancel"} {
		for _, ours := range []bool{true, false} {
			if out, _ := h.fromCommand(ours, true, "raw", method); strings.Contains(out, "only you can do this") != ours {
				t.Errorf("%s, from a command %v: %q", method, ours, out)
			}
		}
	}
}

func TestYoloLater(t *testing.T) {
	h := newHarness(t, harnessOpts{})
	if ipc.Origin(context.Background()).Ours {
		t.Fatal("a request without an origin counts as a command's")
	}
	yoloLater(h.ctl)
	evs, stop := h.ctl.Subscribe()
	defer stop()
	if !h.ctl.(*orchestrator.Controller).AskChange(tools.Change{Title: "A request"}, func(error) {}) {
		t.Fatal("not idle")
	}
	for ev := range evs {
		if ev.Kind == core.EvApprovalRequested {
			if h.ctl.Settings().Approvals == core.ApproveYolo {
				t.Fatal("yolo during the request")
			}
			h.ctl.Answer(ev.Approval.ID, false)
			break
		}
	}
	for end := time.Now().Add(5 * time.Second); h.ctl.Settings().Approvals != core.ApproveYolo; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("yolo never came on")
		}
	}
}
