package collect

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/hostlogin"
	"github.com/mtsonline/serverinventory/internal/tunnel"
	"golang.org/x/crypto/ssh"
)

const (
	awayPause  = 5 * time.Second // shorter than the web part waits before it lets hosts be checked again (remote.backWait)
	ticketTime = time.Minute
)

var (
	errAway     = fail("outpost", "offline")
	errNotThere = fail("outpost", "not_allowed") // its own configuration does not name this network or port
)

// appClient goes straight to the web part, whatever proxy the environment names for the internet.
var appClient = &http.Client{Transport: &http.Transport{TLSHandshakeTimeout: 10 * time.Second}}

// openOutpost logs in to an outpost over a connection it has made to the web
// part. Both sides know the key of the other one, so the web part in between
// can neither listen nor take the place of one of them.
func (c *Collector) openOutpost(ctx context.Context, id int64) (*link, error) {
	var key []byte
	err := c.Pool.QueryRow(ctx, `SELECT host_key FROM outposts WHERE id=$1`, id).Scan(&key)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, fail("outpost", "gone")
	case err != nil:
		return nil, err
	case key == nil:
		return nil, fail("outpost", "not_set_up")
	}
	conn, err := c.meet(ctx, id)
	if err != nil {
		return nil, err
	}
	signer, err := c.Key.Signer()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	client, _, err := hostlogin.Handshake(ctx, conn, "collector", []ssh.AuthMethod{ssh.PublicKeys(signer)}, false, key, ssh.KeyAlgoED25519)
	if err != nil {
		_ = conn.Close()
		slog.Warn("outpost", "id", id, "err", err)
		if errors.Is(err, hostlogin.ErrOtherKey) || hostlogin.IsRefused(err) {
			return nil, fail("outpost", "other_key")
		}
		return nil, errAway
	}
	return &link{client: client, closeHost: func() { _ = client.Close() }, closeJump: func() {}}, nil
}

// askOutpost lets an outpost log in with a credential only it can open.
func (c *Collector) askOutpost(ctx context.Context, id int64, r hostlogin.Request) (*link, error) {
	j, release, err := c.jumps.get(ctx, c, via{outpost: true, id: id})
	if err != nil {
		return nil, err
	}
	h, err := hostlogin.Ask(ctx, j.client, r)
	if err != nil {
		release()
		var o *ssh.OpenChannelError
		var p *hostlogin.Problem
		switch {
		case errors.As(err, &p), ctx.Err() != nil:
			return nil, err
		case errors.As(err, &o) && o.Reason == ssh.UnknownChannelType:
			return nil, fail("outpost", "old_program")
		}
		slog.Warn("outpost", "id", id, "err", err)
		return nil, errAway
	}
	l := &link{on: h, closeHost: h.Close, closeJump: release}
	if r.Credential != nil {
		l.cred = r.Credential.ID
	}
	return l, nil
}

// meet asks the web part for a connection of the outpost.
func (c *Collector) meet(ctx context.Context, id int64) (net.Conn, error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	ticket := base64.RawURLEncoding.EncodeToString(b)
	hash := sha256.Sum256([]byte(ticket))
	if _, err := c.Pool.Exec(ctx, `INSERT INTO outpost_tickets (hash, outpost_id, expires_at) VALUES ($1,$2,now() + $3::interval)`, hash[:], id, ticketTime); err != nil {
		return nil, err
	}
	conn, err := tunnel.Dial(ctx, appClient, c.App+"/api/v1/outpost/meet", "Ticket "+ticket, "serverinventory-collector/"+c.Version, false)
	var no *tunnel.Refused
	switch {
	case errors.As(err, &no) && no.Message == "err.outpost_offline":
		return nil, errAway
	case err != nil:
		slog.Error("the collector does not reach the web part (SI_APP_URL)", "url", c.App, "err", err)
		return nil, fail("outpost", "no_app")
	}
	return conn, nil
}
