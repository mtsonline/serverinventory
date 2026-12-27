package helper

import (
	"bytes"
	"context"
	"errors"
	"os/exec"

	"github.com/mtsonline/serverinventory/internal/probe"
)

// local executes the commands of the modules on this host.
type local struct{ privilege string }

// limited keeps the first bytes and drops the rest, so that a command never waits for a reader.
type limited struct {
	bytes.Buffer
	max int64
}

func (l *limited) Write(p []byte) (int, error) {
	if left := l.max - int64(l.Len()); left > 0 {
		_, _ = l.Buffer.Write(p[:min(int64(len(p)), left)])
	}
	return len(p), nil
}

// Run executes one command. The order can only come from a manifest.
func (l *local) Run(ctx context.Context, o probe.Order) (probe.Answer, error) {
	cmd := o.Command()
	if a, ok := l.uname(cmd); ok {
		return a, nil
	}
	name, args, reason := l.line(cmd)
	if reason != "" {
		return probe.Answer{Reason: reason}, nil
	}
	run, cancel := context.WithTimeout(ctx, probe.CommandTime)
	defer cancel()
	c := exec.CommandContext(run, name, args...) // #nosec G204 -- an order holds nothing but a command of a manifest and checked values
	out, errs := &limited{max: cmd.Limit() + 1}, &limited{max: probe.MaxErrors}
	c.Stdout, c.Stderr = out, errs
	contain(c)
	err := c.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return probe.Answer{}, ctx.Err()
	case run.Err() != nil:
		return probe.Answer{Reason: "timeout"}, nil
	case errors.As(err, &exit):
		code := exit.ExitCode()
		if code <= 0 { // killed
			code = 137
		}
		return probe.Judge(cmd, out.String(), errs.String(), code), nil
	case err != nil:
		return probe.Answer{Reason: "failed"}, nil
	}
	return probe.Judge(cmd, out.String(), errs.String(), 0), nil
}
