package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/local"
	"github.com/nathabonfim59/fazai/internal/speech/system"
)

const voiceUsage = `usage: fazai voice <command>

  list                    show the voices on this computer
  download                get the local voice model (Phonon 31M, 65 MB, English only)
  remove                  delete the local voice model
  test "text"             say something with the local voice model
      --wav <file>        write it to a sound file instead of playing it
`

// voiceCmd is one run of `fazai voice`; tests replace its parts.
type voiceCmd struct {
	out    io.Writer
	system speech.Engine
	// Where the helper and the voices are; "" is where they belong.
	helper, dir string
}

func runVoice(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := &voiceCmd{out: os.Stdout, system: system.New()}
	defer c.system.Close()
	return c.run(ctx, args)
}

func (c *voiceCmd) run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(voiceUsage)
	}
	name, args := args[0], args[1:]
	if name == "help" || name == "-h" || name == "--help" {
		_, err := io.WriteString(c.out, voiceUsage)
		return err
	}
	flags := flag.NewFlagSet("voice "+name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	wav := ""
	if name == "test" {
		flags.StringVar(&wav, "wav", "", "")
	}
	var rest []string
	// Flags may come before or after the text.
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return fmt.Errorf("voice %s: %w\n\n%s", name, err, voiceUsage)
		}
		if args = flags.Args(); len(args) > 0 {
			rest = append(rest, args[0])
			args = args[1:]
		}
	}
	if (name == "test") != (len(rest) > 0) {
		return errors.New(voiceUsage)
	}
	model, err := local.NewModel(c.dir)
	if err != nil {
		return err
	}
	switch name {
	case "list":
		return c.list(ctx)
	case "download":
		return c.download(ctx, model)
	case "remove":
		if err := model.Remove(); err != nil {
			return err
		}
		fmt.Fprintln(c.out, "The local voice model is removed.")
		return nil
	case "test":
		return c.test(ctx, strings.Join(rest, " "), wav)
	}
	return fmt.Errorf("unknown voice command %q\n\n%s", name, voiceUsage)
}

func (c *voiceCmd) list(ctx context.Context) error {
	engine := local.New(c.helper, c.dir)
	defer engine.Close()
	c.listEngine(ctx, "Local model", engine)
	c.listEngine(ctx, "System voices", c.system)
	return ctx.Err()
}

func (c *voiceCmd) listEngine(ctx context.Context, title string, e speech.Engine) {
	fmt.Fprintln(c.out, title)
	if err := e.Status(ctx); err != nil {
		fmt.Fprintf(c.out, "  not ready: %v\n", err)
		if errors.Is(err, local.ErrNotDownloaded) {
			fmt.Fprintln(c.out, `  run "fazai voice download" to get it`)
		}
		return
	}
	voices, hidden, err := e.Voices(ctx)
	if err != nil {
		fmt.Fprintf(c.out, "  can't list them: %v\n", err)
		return
	}
	for _, v := range voices {
		fmt.Fprintf(c.out, "  %-7s %-30s %s\n", v.Lang, v.Name, v.ID)
	}
	switch {
	case hidden == 1:
		fmt.Fprintln(c.out, "  1 voice isn't listed because fazai can't tell that it works offline")
	case hidden > 1:
		fmt.Fprintf(c.out, "  %d voices aren't listed because fazai can't tell that they work offline\n", hidden)
	case len(voices) == 0:
		fmt.Fprintln(c.out, "  none")
	}
}

func (c *voiceCmd) download(ctx context.Context, model *local.Model) error {
	if model.Status() == nil {
		fmt.Fprintf(c.out, "Checking %s in %s\n", local.ModelName, model.Path())
	} else {
		fmt.Fprintf(c.out, "Downloading %s: %d MB from %s, %s licence\n", local.ModelName, model.Size()/1e6, local.ModelSource, model.Licence())
	}
	shown := int64(-1)
	err := model.Download(ctx, func(done, total int64) {
		// One line per tenth reads well in a terminal and in a log.
		if tenth := done * 10 / total; tenth > shown {
			shown = tenth
			fmt.Fprintf(c.out, "  %3d%%\n", tenth*10)
		}
	})
	if errors.Is(err, context.Canceled) {
		return errors.New("the download was cancelled")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The voice model is ready in %s\n", model.Path())
	return nil
}

func (c *voiceCmd) test(ctx context.Context, text, wav string) error {
	if !local.Speakable(text) {
		return errors.New("there is nothing to say in this text")
	}
	engine := local.New(c.helper, c.dir)
	if wav != "" {
		path, err := filepath.Abs(wav)
		if err != nil {
			return err
		}
		engine = local.NewWAV(c.helper, c.dir, path)
	}
	defer engine.Close()
	if err := engine.Status(ctx); err != nil {
		return err
	}
	err := engine.Speak(ctx, speech.Utterance{Text: text, Lang: "en", Speed: 100, Volume: 80})
	switch detail := local.Detail(err); {
	case errors.Is(err, speech.ErrStopped):
		return errors.New("stopped")
	case detail != "":
		return fmt.Errorf("%w (%s)", err, detail)
	case err != nil:
		return err
	}
	if wav != "" {
		fmt.Fprintf(c.out, "Written to %s\n", wav)
	}
	return nil
}
