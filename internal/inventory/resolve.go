package inventory

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// resolve returns the IP address of a host: the address itself or the first
// one its name has (IPv4 before IPv6).
func (s *Service) resolve(ctx context.Context, address string) (*netip.Addr, error) {
	if ip, err := netip.ParseAddr(address); err == nil {
		return &ip, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	lookup := s.Lookup
	if lookup == nil {
		lookup = func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name+".") // the full name: no search domains of the server
		}
	}
	all, err := lookup(ctx, address)
	if err != nil {
		return nil, err
	}
	var six *netip.Addr
	for _, ip := range all {
		ip = ip.Unmap().WithZone("")
		if ip.Is4() {
			return &ip, nil
		}
		if six == nil {
			six = &ip
		}
	}
	if six == nil {
		return nil, &net.DNSError{Err: "no address", Name: address, IsNotFound: true}
	}
	return six, nil
}

// ResolveDue looks up the names of hosts whose address is unknown or older
// than an hour. A name that cannot be resolved keeps its last address.
func (s *Service) ResolveDue(ctx context.Context) (int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, address FROM hosts WHERE deleted_at IS NULL AND (ip_at IS NULL OR ip_at < now() - interval '1 hour')
		AND (ip IS NULL OR host(ip) <> address) ORDER BY ip_at NULLS FIRST LIMIT 500`)
	if err != nil {
		return 0, err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID      int64
		Address string
	}])
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 20)
	var mu sync.Mutex
	var first error
	for _, h := range due {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			ip, _ := s.resolve(ctx, h.Address)
			_, err := s.Pool.Exec(ctx, `UPDATE hosts SET ip=coalesce($3, ip), ip_at=now() WHERE id=$1 AND address=$2`, h.ID, h.Address, ip)
			mu.Lock()
			defer mu.Unlock()
			if first == nil {
				first = err
			}
		}()
	}
	wg.Wait()
	return len(due), first
}

// Wake lets Run look for work at once.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run keeps the addresses up to date until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		n, err := s.ResolveDue(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("resolve host names", "err", err)
		}
		if n == 500 && err == nil {
			continue // more is waiting
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

func isIP(address string) bool {
	_, err := netip.ParseAddr(address)
	return err == nil
}
