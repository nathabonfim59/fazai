package tools

import (
	"context"

	"github.com/nathabonfim59/fazai/internal/ownproc"
)

// behind lets a stop return at once while a command's programs are still being ended.
type behind struct {
	stop <-chan struct{}
	take func(over <-chan error)
}

type behindKey struct{}

// EndBehind returns ctx for a tool whose stop must be immediate. When ctx itself is cancelled (not
// when a time limit set inside it is up), a ReapAll command returns at once, and take gets a
// channel that brings its outcome once everything it started has ended: nil or a cancel when all
// is gone, a *GroupKillError when something may still run. take must not block on it. Without
// EndBehind a command returns only when its programs have ended.
func EndBehind(ctx context.Context, take func(over <-chan error)) context.Context {
	return context.WithValue(ctx, behindKey{}, &behind{stop: ctx.Done(), take: take})
}

func runBehind(ctx context.Context, c Cmd, b *behind) (CmdResult, error) {
	type outcome struct {
		res CmdResult
		err error
	}
	// What is still being ended is the command's until it is gone, also when the tool has returned.
	release := ownproc.From(ctx).Keep()
	done := make(chan outcome, 1)
	go func() {
		defer release()
		res, err := runProcess(ctx, c)
		done <- outcome{res, err}
	}()
	select {
	case o := <-done:
		return o.res, o.err
	case <-b.stop:
	}
	over := make(chan error, 1)
	go func() { over <- (<-done).err }()
	b.take(over)
	return CmdResult{ExitCode: -1}, context.Canceled
}
