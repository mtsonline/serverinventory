package collect

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/ownnet"
	"github.com/mtsonline/serverinventory/internal/probe"
	"golang.org/x/crypto/ssh"
)

const (
	scanBatch  = 256 // addresses at a time; after each the progress is written down
	scanDial   = 2 * time.Second
	scanJump   = 5 * time.Second // the jump host itself waits, too
	scanBanner = 1500 * time.Millisecond
	scanLease  = 10 * time.Minute // a batch at the slowest pace takes less, see batchSize
)

// scan is a search for hosts in a network.
type scan struct {
	Network   int64
	CIDR      netip.Prefix
	Ports     []int
	PerSecond int
	Done      int
	Lease     time.Time
}

// scans searches the networks that are due, one after the other.
func (c *Collector) scans(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s, err := c.claimScan(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			slog.Error("look for searches", "err", err)
		case s != nil:
			c.scan(ctx, s)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// claimScan takes the next search. One that was cut off by a restart goes on where it was.
func (c *Collector) claimScan(ctx context.Context) (*scan, error) {
	var s scan
	err := c.Pool.QueryRow(ctx, `UPDATE network_scans s SET lease_until=now() + $1::interval, 
		done=CASE WHEN s.started_at > coalesce(s.finished_at, '-infinity') THEN s.done ELSE 0 END, started_at=CASE WHEN s.started_at > coalesce(s.finished_at, '-infinity') THEN s.started_at ELSE now() END
		FROM networks n WHERE n.id=s.network_id AND s.network_id = (SELECT network_id FROM network_scans WHERE next_at <= now() AND (lease_until IS NULL OR lease_until < now())
		ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING s.network_id, n.cidr, s.ports, s.per_second, s.done, s.lease_until`, scanLease).
		Scan(&s.Network, &s.CIDR, &s.Ports, &s.PerSecond, &s.Done, &s.Lease)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// span returns the first address to try and how many there are: without the
// address of the network and the broadcast address, which are no hosts.
func span(n netip.Prefix) (first netip.Addr, count int) {
	n = n.Masked()
	bits := n.Addr().BitLen() - n.Bits()
	first, count = n.Addr(), 1<<bits
	if bits > 1 {
		if first = first.Next(); n.Addr().Is4() {
			return first, count - 2
		}
		return first, count - 1
	}
	return first, count
}

// batchSize keeps a batch well below the lease, also with many ports and a slow pace.
func (s *scan) batchSize() int {
	return max(1, min(scanBatch, s.PerSecond*60/len(s.Ports)))
}

var errStopped = errors.New("the search was stopped")

func (c *Collector) scan(ctx context.Context, s *scan) {
	err := c.search(ctx, s)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	state, detail := "ok", ""
	var f *failure
	switch {
	case errors.Is(err, errStopped):
		return
	case ctx.Err() != nil: // the program ends: go on after the start
		if _, err := c.Pool.Exec(save, `UPDATE network_scans SET lease_until=NULL WHERE network_id=$1 AND lease_until=$2`, s.Network, s.Lease); err != nil {
			slog.Error("give back a search", "network", s.Network, "err", err)
		}
		return
	case errors.As(err, &f):
		state, detail = f.state, f.detail
	case err != nil:
		slog.Error("search", "network", s.Network, "err", err)
		state, detail = "error", "internal error, see the log of the collector"
	}
	// what could not be searched to the end is not "nothing found": the state says so
	if _, err := c.Pool.Exec(save, `UPDATE network_scans SET lease_until=NULL, state=$3, detail=$4, finished_at=now(), done=CASE WHEN $3='ok' THEN 0 ELSE done END,
		next_at=CASE WHEN every_hours > 0 THEN now() + make_interval(hours => every_hours) END WHERE network_id=$1 AND lease_until=$2`, s.Network, s.Lease, state, detail); err != nil {
		slog.Error("end of a search", "network", s.Network, "err", err)
	}
	if _, err := c.Pool.Exec(save, `DELETE FROM found_hosts f WHERE NOT EXISTS (SELECT 1 FROM networks n WHERE f.ip <<= n.cidr)`); err != nil {
		slog.Error("tidy found hosts", "err", err)
	}
}

// search tries all addresses. It only opens connections; it never logs in.
func (c *Collector) search(ctx context.Context, s *scan) error {
	if !connect.Scannable(s.CIDR) {
		return fail("error", "the network is too large")
	}
	e, err := connect.ResolveNetwork(ctx, c.Pool, s.Network)
	if err != nil {
		return err
	}
	if v, between := way(e); between && v.id == 0 {
		return fail(v.state(), "gone")
	}
	own, err := ownnet.Read(ctx, c.Pool)
	if err != nil {
		return err
	}
	if own.Covers(s.CIDR) == "none" {
		return errOutside
	}
	first, count := span(s.CIDR)
	if s.Done >= count {
		s.Done = 0
	}
	ip := first
	for range s.Done {
		ip = ip.Next()
	}
	if err := c.keep(ctx, s, count, nil); err != nil { // how many there are
		return err
	}
	pace := time.NewTicker(time.Second / time.Duration(s.PerSecond))
	defer pace.Stop()
	for s.Done < count {
		size := min(s.batchSize(), count-s.Done)
		ips := make([]netip.Addr, 0, size)
		for range size {
			ips = append(ips, ip)
			ip = ip.Next()
		}
		found, err := c.batch(ctx, s, e, ips, pace)
		if err != nil {
			return err
		}
		s.Done += size
		if err := c.keep(ctx, s, count, found); err != nil {
			return err
		}
	}
	return nil
}

// find is a host that answered.
type find struct {
	ip     netip.Addr
	ports  []int
	name   string
	banner string
}

// batch tries the ports of some addresses at the pace of the network.
func (c *Collector) batch(ctx context.Context, s *scan, e *connect.Effective, ips []netip.Addr, pace *time.Ticker) ([]*find, error) {
	dial := c.direct
	v, between := way(e)
	if between {
		j, release, err := c.jumps.get(ctx, c, v)
		if err != nil {
			return nil, err
		}
		defer release()
		dial = func(ctx context.Context, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, scanJump)
			defer cancel()
			return j.client.DialContext(ctx, "tcp", address)
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	all := map[netip.Addr]*find{}
	own, err := ownnet.Read(ctx, c.Pool) // for each batch again: a change counts at once
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if own.On() && !own.IP(ip) {
			continue
		}
		for _, port := range s.Ports {
			select {
			case <-ctx.Done():
				wg.Wait()
				return nil, context.Cause(ctx)
			case <-pace.C:
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				conn, err := dial(ctx, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
				if err != nil {
					if f := broken(err, v, between); f != nil && ctx.Err() == nil {
						cancel(f)
					}
					return
				}
				banner := greeting(conn)
				mu.Lock()
				defer mu.Unlock()
				if all[ip] == nil {
					all[ip] = &find{ip: ip}
				}
				all[ip].ports = append(all[ip].ports, port)
				if banner != "" {
					all[ip].banner = banner
				}
			}()
		}
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	out := []*find{}
	for _, f := range all {
		slices.Sort(f.ports)
		wg.Add(1)
		go func() { defer wg.Done(); f.name = c.nameOf(ctx, f.ip) }()
		out = append(out, f)
	}
	wg.Wait()
	return out, nil
}

func (c *Collector) direct(ctx context.Context, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, scanDial)
	defer cancel()
	if c.Dial != nil {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		conn, _, err := c.Dial(ctx, host, port)
		return conn, err
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", address)
}

// broken tells an address without an answer (nil) from a search that cannot
// work at all: then it ends, instead of saying that nothing is there.
func broken(err error, v via, between bool) *failure {
	if between {
		var o *ssh.OpenChannelError
		switch {
		case errors.As(err, &o) && o.Reason == ssh.Prohibited && v.outpost:
			return errNotThere
		case errors.As(err, &o) && o.Reason == ssh.Prohibited:
			return fail("jump", "the jump host does not allow forwarding")
		case errors.As(err, &o) && o.Reason == ssh.ResourceShortage:
			return fail("error", "too many connections at once")
		case errors.As(err, &o), errors.Is(err, context.DeadlineExceeded):
			return nil
		}
		if v.outpost {
			return errAway
		}
		return fail("jump", "the connection to the jump host broke")
	}
	for _, e := range []syscall.Errno{syscall.ENETUNREACH, syscall.ENETDOWN, syscall.EPERM, syscall.EACCES} {
		if errors.Is(err, e) {
			return fail("unreachable", "no way into this network")
		}
	}
	if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.EADDRNOTAVAIL) {
		return fail("error", "too many connections at once")
	}
	return nil
}

// greeting reads how an SSH server introduces itself; it speaks first. The connection is closed.
func greeting(conn net.Conn) string {
	stop := time.AfterFunc(scanBanner, func() { _ = conn.Close() }) // connections through a jump host know no deadline
	defer stop.Stop()
	defer func() { _ = conn.Close() }()
	b := make([]byte, 0, 255)
	for len(b) < cap(b) {
		n, err := conn.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil || strings.Contains(string(b), "\n") {
			if err != nil && !errors.Is(err, io.EOF) && n == 0 && len(b) == 0 {
				return ""
			}
			break
		}
	}
	l, _, _ := strings.Cut(string(b), "\n")
	if !strings.HasPrefix(l, "SSH-") {
		return ""
	}
	return probe.Clean(strings.TrimSpace(l), 200)
}

var dnsName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,62}\.?)+$`)

// nameOf asks DNS for the name of an address: a hint, nothing more.
func (c *Collector) nameOf(ctx context.Context, ip netip.Addr) string {
	ctx, cancel := context.WithTimeout(ctx, scanDial)
	defer cancel()
	lookup := c.Lookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupAddr
	}
	names, err := lookup(ctx, ip.String())
	if err != nil || len(names) == 0 {
		return ""
	}
	name := strings.ToLower(strings.TrimSuffix(names[0], "."))
	if len(name) > 253 || !dnsName.MatchString(name) {
		return ""
	}
	return name
}

// keep writes down what a batch found and how far the search is.
func (c *Collector) keep(ctx context.Context, s *scan, total int, found []*find) error {
	b := &pgx.Batch{}
	for _, f := range found {
		b.Queue(`INSERT INTO found_hosts (ip, ports, name, banner) VALUES ($1,$2,$3,$4)
			ON CONFLICT (ip) DO UPDATE SET ports=$2, name=CASE WHEN $3='' THEN found_hosts.name ELSE $3 END, banner=$4, last_seen=now()`, f.ip, f.ports, f.name, f.banner)
	}
	if err := c.Pool.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	err := c.Pool.QueryRow(ctx, `UPDATE network_scans SET done=$3, total=$4, lease_until=now() + $5::interval WHERE network_id=$1 AND lease_until=$2 RETURNING lease_until`,
		s.Network, s.Lease, s.Done, total, scanLease).Scan(&s.Lease)
	if errors.Is(err, pgx.ErrNoRows) { // stopped, or the network was deleted
		return errStopped
	}
	return err
}
