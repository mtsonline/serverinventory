package remote

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/tunnel"
)

const (
	lineWait = 5 * time.Second // the collector waits that long for an outpost; normally a line is open already
	maxLines = 32              // open at the same time, of one outpost
	backWait = 6 * time.Second // longer than the collector remembers that an outpost was away
)

// lines are the open connections of the outposts. Each outpost keeps one
// waiting; once the collector talks through it, it opens the next one.
type lines struct {
	sync.Mutex
	open map[int64][]*line
	news chan struct{} // closed when a line has come
}

type line struct {
	ws    *websocket.Conn
	peer  *websocket.Conn // nil: waits
	taken bool
	end   context.CancelFunc
}

// add notes a new line. first: there was none before.
func (l *lines) add(id int64, x *line) (first, ok bool) {
	l.Lock()
	defer l.Unlock()
	if len(l.open[id]) >= maxLines {
		return false, false
	}
	if l.open == nil {
		l.open = map[int64][]*line{}
	}
	l.open[id] = append(l.open[id], x)
	if l.news != nil {
		close(l.news)
		l.news = nil
	}
	return len(l.open[id]) == 1, true
}

func (l *lines) drop(id int64, x *line) {
	l.Lock()
	defer l.Unlock()
	if l.open[id] = slices.DeleteFunc(l.open[id], func(o *line) bool { return o == x }); len(l.open[id]) == 0 {
		delete(l.open, id)
	}
}

// take returns the newest waiting line; older ones may be dead without anybody knowing yet.
func (l *lines) take(ctx context.Context, id int64) *line {
	for {
		l.Lock()
		for _, x := range slices.Backward(l.open[id]) {
			if !x.taken {
				x.taken = true
				l.Unlock()
				return x
			}
		}
		if l.news == nil {
			l.news = make(chan struct{})
		}
		news := l.news
		l.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-news:
		}
	}
}

func (l *lines) join(x *line, peer *websocket.Conn) { l.Lock(); defer l.Unlock(); x.peer = peer }

func (l *lines) other(x *line) *websocket.Conn { l.Lock(); defer l.Unlock(); return x.peer }

// cut ends all lines of an outpost.
func (l *lines) cut(id int64) {
	l.Lock()
	defer l.Unlock()
	for _, x := range l.open[id] {
		x.end()
	}
}

// connected says which outposts have a line.
func (l *lines) connected(id int64) bool { l.Lock(); defer l.Unlock(); return len(l.open[id]) > 0 }

// OutpostCaller finds the outpost with this token.
func (s *Service) OutpostCaller(ctx context.Context, token string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `SELECT id FROM outposts WHERE token_hash=$1`, auth.Hash(token)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, apperr.Unauthorized("err.outpost_token")
	}
	return id, err
}

// Line serves one connection of an outpost until it ends.
func (s *Service) Line(ctx context.Context, id int64, token, address string, ws *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { _ = ws.CloseNow() }()
	x := &line{ws: ws, end: cancel}
	first, ok := s.lines.add(id, x)
	if !ok {
		return ws.Close(websocket.StatusTryAgainLater, "too many connections")
	}
	defer func() {
		s.lines.drop(id, x)
		if peer := s.lines.other(x); peer != nil {
			_ = peer.CloseNow()
		}
	}()
	if err := s.outpostSeen(ctx, id, token, address); err != nil {
		return err
	}
	if first {
		go s.outpostBack(ctx)
	}
	go func() {
		defer cancel()
		_ = tunnel.Keep(ctx, ws, func(ctx context.Context) error { return s.outpostSeen(ctx, id, token, address) })
	}()
	return tunnel.Copy(ctx, ws, func() (*websocket.Conn, error) {
		if peer := s.lines.other(x); peer != nil {
			return peer, nil
		}
		return nil, errors.New("the outpost spoke first")
	})
}

// outpostSeen notes a sign of life. Whoever is blocked meanwhile is out.
func (s *Service) outpostSeen(ctx context.Context, id int64, token, address string) error {
	n, err := s.Pool.Exec(ctx, `UPDATE outposts SET seen_at=now(), address=$3 WHERE id=$1 AND token_hash=$2`, id, auth.Hash(token), address)
	if err == nil && n.RowsAffected() == 0 {
		err = apperr.Unauthorized("err.outpost_token")
	}
	return err
}

// outpostBack: what could not be checked because an outpost was away is due now.
func (s *Service) outpostBack(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(backWait):
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE host_checks SET next_at=now() WHERE state='outpost' AND next_at > now()`); err != nil && ctx.Err() == nil {
		slog.Error("checks behind outposts", "err", err)
	}
}

// Ticket trades the ticket of the collector for a line of the outpost it is about.
func (s *Service) Ticket(ctx context.Context, ticket string) (*Meeting, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `DELETE FROM outpost_tickets WHERE hash=$1 AND expires_at > now() RETURNING outpost_id`, auth.Hash(ticket)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Unauthorized("err.outpost_token")
	}
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, lineWait)
	defer cancel()
	x := s.lines.take(wait, id)
	if x == nil {
		return nil, apperr.Conflict("err.outpost_offline")
	}
	return &Meeting{s: s, x: x}, nil
}

// Meeting is a line the collector has got.
type Meeting struct {
	s *Service
	x *line
}

// End gives the line up.
func (m *Meeting) End() { m.x.end() }

// Serve connects both sides until one ends.
func (m *Meeting) Serve(ctx context.Context, peer *websocket.Conn) error {
	defer m.End() // the line then closes the other side
	defer func() { _ = peer.CloseNow() }()
	m.s.lines.join(m.x, peer)
	return tunnel.Copy(ctx, peer, func() (*websocket.Conn, error) { return m.x.ws, nil })
}
