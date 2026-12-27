package helper

import (
	"context"
	"log/slog"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

// AsService runs fn, as a service if Windows has started it as one.
func AsService(ctx context.Context, p Part, fn func(context.Context)) error {
	is, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !is {
		fn(ctx)
		return nil
	}
	if l, err := eventlog.Open(p.Name); err == nil {
		defer func() { _ = l.Close() }()
		slog.SetDefault(slog.New(slog.NewTextHandler(events{l}, nil)))
	}
	return svc.Run(p.Name, service{ctx, fn})
}

type events struct{ log *eventlog.Log }

func (e events) Write(p []byte) (int, error) { return len(p), e.log.Info(1, string(p)) }

type service struct {
	ctx context.Context //nolint:containedctx // Execute has a fixed form
	fn  func(context.Context)
}

func (s service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.fn(ctx) }()
	const takes = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.Running, Accepts: takes}
	for {
		select {
		case <-done:
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
			}
		}
	}
}
