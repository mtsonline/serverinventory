package collect

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	jumpAge   = 2 * time.Minute // then changed settings count, and an idle connection is closed
	jumpPause = time.Minute     // a jump host that did not answer is not asked again for each host behind it
)

// jumpPool shares one connection per jump host among all hosts behind it.
type jumpPool struct {
	mu  sync.Mutex
	all map[int64]*jump
}

type jump struct {
	ready chan struct{}
	link  *link
	err   error
	made  time.Time
	refs  int
	gone  bool // replaced or broken: not given out any more
	shut  bool // closed
}

// drop closes a connection that is out of use as soon as nobody needs it;
// the caller holds the lock.
func (j *jump) drop() {
	if j.gone && j.refs == 0 && j.link != nil && !j.shut {
		j.shut = true
		go j.link.close() // gives back its own jump host, which needs the lock
	}
}

func (j *jump) usable() bool {
	select {
	case <-j.ready:
	default:
		return true // being opened
	}
	if j.err != nil {
		// for all other reasons the state of the jump host in the database decides (openJump)
		return errors.Is(j.err, errSilent) && time.Since(j.made) < jumpPause
	}
	return !j.gone && time.Since(j.made) < jumpAge
}

// get returns the connection to a jump host; release gives it back.
func (p *jumpPool) get(ctx context.Context, c *Collector, host int64) (*link, func(), error) {
	p.mu.Lock()
	j := p.all[host]
	if j == nil || !j.usable() {
		if j != nil {
			j.gone = true
			j.drop()
		}
		j = &jump{ready: make(chan struct{}), made: time.Now()}
		if p.all == nil {
			p.all = map[int64]*jump{}
		}
		p.all[host] = j
		go func() { // not bound to the check that came first: others wait for it as well
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			l, err := c.openJump(ctx, host)
			p.mu.Lock()
			j.link, j.err, j.made = l, err, time.Now()
			close(j.ready)
			p.mu.Unlock()
			if l != nil {
				_ = l.client.Wait()
				p.mu.Lock()
				j.gone = true
				j.drop()
				p.mu.Unlock()
			}
		}()
	}
	j.refs++
	p.mu.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			j.refs--
			j.drop()
		})
	}
	select {
	case <-ctx.Done():
		release()
		return nil, nil, fail("jump", "no answer in time")
	case <-j.ready:
	}
	if j.err != nil {
		release()
		return nil, nil, j.err
	}
	return j.link, release, nil
}

// tidy closes connections nobody needs any more.
func (p *jumpPool) tidy() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for host, j := range p.all {
		if !j.usable() && j.refs == 0 {
			j.gone = true
			j.drop()
			delete(p.all, host)
		}
	}
}

func (p *jumpPool) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, j := range p.all {
		if j.link != nil {
			_ = j.link.client.Close()
		}
	}
	p.all = nil
}

// errSilent: the jump host did not answer.
var errSilent = fail("jump", "unreachable")

// openJump logs in to a jump host. Its own check decides how often that is
// tried: while it waits after a refused login, nobody else tries either.
func (c *Collector) openJump(ctx context.Context, host int64) (*link, error) {
	var t *target
	for {
		rows, err := c.Pool.Query(ctx, `SELECT `+targetCols+` FROM hosts h JOIN host_checks k ON k.host_id=h.id WHERE h.id=$1 AND h.deleted_at IS NULL`, host)
		if err != nil {
			return nil, err
		}
		if t, err = pgx.CollectExactlyOneRow(rows, scanTarget); errors.Is(err, pgx.ErrNoRows) {
			return nil, fail("jump", "gone")
		}
		if err != nil {
			return nil, err
		}
		if t.Lease == nil || t.Lease.Before(time.Now()) {
			t.Lease = nil
			break
		}
		select { // its own check runs right now: what comes out counts here, too
		case <-ctx.Done():
			return nil, errSilent
		case <-time.After(200 * time.Millisecond):
		}
	}
	if !slices.Contains([]string{"new", "ok", "partial", "unreachable", "jump", "error", "unsupported", "no_helper"}, t.State) && t.Next.After(time.Now()) {
		return nil, fail("jump", t.State)
	}
	l, err := c.login(ctx, t)
	var f *failure
	if errors.As(err, &f) {
		if err := c.recordJump(ctx, t, result{state: f.state, detail: f.detail, tried: f.tried}); err != nil {
			return nil, err
		}
		switch f.state {
		case "jump":
			return nil, f
		case "unreachable":
			return nil, errSilent
		}
		return nil, fail("jump", f.state)
	}
	return l, err
}
