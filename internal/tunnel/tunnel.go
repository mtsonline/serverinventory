// Package tunnel carries the connection between the collector and an outpost
// through the web part. Both sides come to it over WebSocket, which passes
// the usual proxies. What goes through is SSH from end to end: the web part
// can neither read nor change it.
package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

const (
	pingEvery = 25 * time.Second // proxies close what is silent for a minute
	pingWait  = 45 * time.Second
	maxFrame  = 1 << 20
)

// Refused is an answer of the web part other than a connection.
type Refused struct {
	Status  int
	Message string // err.… of our API; empty: somebody else answered
}

func (r *Refused) Error() string { return fmt.Sprintf("the server answers %d %s", r.Status, r.Message) }

// Dial opens a connection. The client must have no timeout of its own.
// watched: the web part sends signs of life; without them the connection is closed.
func Dial(ctx context.Context, client *http.Client, url, authorization, agent string, watched bool) (net.Conn, error) {
	o := &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Authorization": {authorization}, "User-Agent": {agent}}}
	var dead *time.Timer
	if watched {
		o.OnPingReceived = func(context.Context, []byte) bool { dead.Reset(pingEvery + pingWait); return true }
	}
	ws, res, err := websocket.Dial(ctx, url, o)
	if err != nil {
		if res != nil && res.StatusCode != http.StatusSwitchingProtocols {
			var e struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
			_ = json.Unmarshal(b, &e)
			return nil, &Refused{res.StatusCode, e.Error.Message}
		}
		return nil, err
	}
	if watched {
		dead = time.AfterFunc(pingEvery+pingWait, func() { _ = ws.CloseNow() })
	}
	// lives as long as it is open, not only while it is being opened
	return websocket.NetConn(context.WithoutCancel(ctx), ws, websocket.MessageBinary), nil
}

// Accept is the other end, in the web part. No browser is meant to come here.
func Accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	ws, err := websocket.Accept(w, r, nil)
	if err == nil {
		ws.SetReadLimit(maxFrame)
	}
	return ws, err
}

// Keep sends a sign of life until ctx ends or the other side does not answer
// any more. alive is asked each time; an error ends it, too.
func Keep(ctx context.Context, ws *websocket.Conn, alive func(context.Context) error) error {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		wait, cancel := context.WithTimeout(ctx, pingWait)
		err := errors.Join(ws.Ping(wait), alive(wait))
		cancel()
		if err != nil {
			return err
		}
	}
}

// Copy passes on what comes in until one side ends. to is asked when
// something has arrived, and says where it goes.
func Copy(ctx context.Context, from *websocket.Conn, to func() (*websocket.Conn, error)) error {
	for {
		kind, r, err := from.Reader(ctx)
		if err != nil {
			return err
		}
		peer, err := to()
		if err != nil {
			return err
		}
		w, err := peer.Writer(ctx, kind)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, r); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
	}
}
