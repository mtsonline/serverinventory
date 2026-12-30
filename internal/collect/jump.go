package collect

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/ownnet"
)

const (
	jumpAge   = 2 * time.Minute // then changed settings count, and an idle connection is closed
	jumpPause = time.Minute     // a jump host that did not answer is not asked again for each host behind it
)

// via is what stands between the collector and a host: a jump host or an outpost.
type via struct {
	outpost bool
	id      int64
}

// state is that of a host, or of a search, that could not be reached this way.
func (v via) state() string {
	if v.outpost {
		return "outpost"
	}
	return "jump"
}

// way returns what the settings put between; false: nothing.
func way(e *connect.Effective) (via, bool) {
	switch e.Route {
	case "jump":
		return via{id: e.JumpHost}, true
	case "outpost":
		return via{outpost: true, id: e.Outpost}, true
	}
	return via{}, false
}

// jumpPool shares one connection per jump host or outpost among all hosts behind it.
type jumpPool struct {
	mu  sync.Mutex
	all map[via]*jump
}

type jump struct {
	ready chan struct{}
	link  *link
	err   error
	made  time.Time
	own   string // the own network it was opened with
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
		pause := time.Duration(0)
		switch {
		case errors.Is(j.err, errSilent):
			pause = jumpPause
		case errors.Is(j.err, errAway):
			pause = awayPause
		}
		return time.Since(j.made) < pause
	}
	return !j.gone && time.Since(j.made) < jumpAge
}

// get returns the connection to a jump host or an outpost; release gives it back.
func (p *jumpPool) get(ctx context.Context, c *Collector, v via) (*link, func(), error) {
	entries, err := ownnet.Entries(ctx, c.Pool, "")
	if err != nil {
		return nil, nil, err
	}
	own := strings.Join(entries, "\n") // after a change even an open connection does not count any more
	p.mu.Lock()
	j := p.all[v]
	if j == nil || !j.usable() || j.own != own {
		if j != nil {
			j.gone = true
			j.drop()
		}
		j = &jump{ready: make(chan struct{}), made: time.Now(), own: own}
		if p.all == nil {
			p.all = map[via]*jump{}
		}
		p.all[v] = j
		go func() { // not bound to the check that came first: others wait for it as well
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			open := c.openJump
			if v.outpost {
				open = c.openOutpost
			}
			l, err := open(ctx, v.id)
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
		return nil, nil, fail(v.state(), "no answer in time")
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
	for v, j := range p.all {
		if !j.usable() && j.refs == 0 {
			j.gone = true
			j.drop()
			delete(p.all, v)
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
	if !slices.Contains([]string{"new", "ok", "partial", "unreachable", "jump", "error", "unsupported", "no_helper", "outside"}, t.State) && t.Next.After(time.Now()) {
		return nil, fail("jump", t.State)
	}
	l, err := c.login(ctx, t)
	if err == nil && l.client == nil { // an outpost that logs in itself holds this connection, there is no way on from here
		l.close()
		return nil, fail("jump", "own_login")
	}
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
