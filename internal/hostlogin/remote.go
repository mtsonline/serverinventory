package hostlogin

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

// Channel is the kind of SSH channel over which the collector lets an outpost
// log in itself. It carries messages: a length and JSON. First a Request and
// the outcome, then the commands, one after the other. They come as names from
// the manifests and values, never as a text to execute, so a collector in
// wrong hands gets nothing done that the outpost does not know itself.
const Channel = "login@serverinventory"

const (
	maxAsk = 1 << 20 // a request or an order
	openIn = 45 * time.Second
	spare  = 30 * time.Second // more than a command may take, until the outpost counts as lost
)

type opened struct {
	Problem *Problem `json:"problem"`
}

type answered struct {
	Out    []byte `json:"out"` // not always valid UTF-8
	Reason string `json:"reason"`
	Lost   string `json:"lost"` // the connection to the host broke
}

func send(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...)) // #nosec G115 -- an answer has at most some MiB
	return err
}

func receive(r io.Reader, limit int64, v any) error {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return err
	}
	n := int64(binary.BigEndian.Uint32(head[:]))
	if n > limit {
		return errors.New("message is too large")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Remote is a connection to a host that an outpost holds.
type Remote struct{ ch ssh.Channel }

// Close ends it.
func (r *Remote) Close() { _ = r.ch.Close() }

// within waits for an answer; when it takes too long the channel is of no use any more.
func within[T any](ctx context.Context, ch ssh.Channel, limit time.Duration, fn func() (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = ch.Close() })
	defer stop()
	v, err := fn()
	if err != nil && ctx.Err() != nil {
		err = errors.New("no answer in time")
	}
	return v, err
}

// Ask lets the outpost behind client log in. Problems of the host come back as Problem.
func Ask(ctx context.Context, client *ssh.Client, r Request) (*Remote, error) {
	ch, requests, err := client.OpenChannel(Channel, nil)
	if err != nil {
		return nil, err
	}
	go ssh.DiscardRequests(requests)
	o, err := within(ctx, ch, openIn, func() (o opened, err error) {
		if err = send(ch, r); err == nil {
			err = receive(ch, maxAsk, &o)
		}
		return o, err
	})
	switch {
	case err != nil:
		_ = ch.Close()
		return nil, err
	case o.Problem != nil:
		_ = ch.Close()
		return nil, o.Problem
	}
	return &Remote{ch}, nil
}

// Run lets the outpost execute a command of a module.
func (r *Remote) Run(ctx context.Context, o probe.Order) (probe.Answer, error) {
	cmd := o.Command()
	a, err := within(ctx, r.ch, cmd.Time()+spare, func() (a answered, err error) {
		if err = send(r.ch, o.Recipe()); err == nil {
			err = receive(r.ch, 2*cmd.Limit()+maxAsk, &a) // as base64
		}
		return a, err
	})
	switch {
	case err != nil:
		return probe.Answer{}, err
	case a.Lost != "":
		return probe.Answer{}, errors.New(probe.Clean(a.Lost, 300))
	}
	return probe.Answer{Out: string(a.Out), Reason: a.Reason}, nil
}

// Serve does what the collector asks for on such a channel, until it ends.
func Serve(ctx context.Context, ch ssh.Channel, key *vault.PrivateKey, dial Dial) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer func() { _ = ch.Close() }()
	defer cancel()
	var r Request
	if err := receive(ch, maxAsk, &r); err != nil {
		return err
	}
	orders := make(chan probe.Recipe)
	wg.Add(1)
	go func() { // reads on during a command, so that it ends with the channel
		defer wg.Done()
		defer cancel()
		for {
			var x probe.Recipe
			if receive(ch, maxAsk, &x) != nil {
				return
			}
			select {
			case orders <- x:
			case <-ctx.Done():
				return
			}
		}
	}()
	l, err := Open(ctx, key, r, dial)
	if err != nil {
		var p *Problem
		if !errors.As(err, &p) {
			p = &Problem{Kind: Failed, Text: err.Error()}
		}
		return send(ch, opened{p})
	}
	defer l.Close()
	if err := send(ch, opened{}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case x := <-orders:
			o, ok := x.Order()
			a := answered{Reason: probe.OldProgram}
			if ok {
				got, err := l.Run(ctx, o)
				if a = (answered{Out: []byte(got.Out), Reason: got.Reason}); err != nil {
					a.Lost = err.Error()
				}
			}
			if err := send(ch, a); err != nil {
				return err
			}
		}
	}
}
