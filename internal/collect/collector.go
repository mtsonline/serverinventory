package collect

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sources"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

const (
	checkTime = 25 * time.Minute // one check at most
	leaseTime = 27 * time.Minute // after that another collector may take it over
	maxChain  = 5                // jump hosts one after the other
)

// Collector checks the hosts that are due.
type Collector struct {
	Pool    *pgxpool.Pool
	Key     *vault.PrivateKey
	Version string
	App     string        // address of the web part, where the outposts are met
	Sources string        // folder with the folders people may name as a source
	Model   *model.Client // nil: none
	// Dial replaces the network in tests.
	Dial  func(ctx context.Context, address, port string) (net.Conn, netip.Addr, error)
	Every time.Duration // how often to look for work (0: 2 seconds)
	// Lookup replaces the reverse DNS lookup in tests.
	Lookup func(ctx context.Context, ip string) ([]string, error)
	// Names replaces the DNS lookup of targets in tests.
	Names  func(ctx context.Context, name string) ([]netip.Addr, error)
	jumps  jumpPool
	sumsMu sync.Mutex
	sums   map[string]map[string]string // checksums by version and language
	noSums map[string]time.Time         // when waiting for them was in vain
	// PluginTime replaces how long to wait for the checksums of plugins in tests.
	PluginTime time.Duration
}

// target is a host to check.
type target struct {
	ID         int64
	Address    string
	IP         *netip.Addr
	State      string
	Next       time.Time
	Failures   int
	Skip       int
	Credential *int64
	Lease      *time.Time
}

const targetCols = `h.id, h.address, h.ip, k.state, k.next_at, k.failures, k.skip, k.credential_id, k.lease_until`

// LoadKey reads the key file or makes a new one, but only while there is
// nothing encrypted for an older key.
func LoadKey(ctx context.Context, pool *pgxpool.Pool, file string) (*vault.PrivateKey, error) {
	k, err := vault.Load(file)
	if !errors.Is(err, os.ErrNotExist) {
		return k, err
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM credentials WHERE outpost_id IS NULL) + (SELECT count(*) FROM sources WHERE sealed IS NOT NULL)`).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, errors.New("the key file " + file + " is missing, but credentials are stored for it. Restore it from the backup. " +
			"If it is lost for good: make a new one with \"serverinventory collector-key\", then enter all credentials again")
	}
	slog.Info("new key for the collector; keep a copy apart from the backup of the database", "file", file)
	return vault.Create(file)
}

// Announce publishes the public key, so the web part can encrypt for it.
func (c *Collector) Announce(ctx context.Context) error {
	pub := c.Key.Public()
	signer, err := c.Key.Signer()
	if err != nil {
		return err
	}
	login := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	return db.Tx(ctx, c.Pool, func(tx pgx.Tx) error {
		var before string
		err := tx.QueryRow(ctx, `SELECT fingerprint FROM collector FOR UPDATE`).Scan(&before)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO collector (public_key, fingerprint, version, login_key) VALUES ($1,$2,$3,$4)
			ON CONFLICT (id) DO UPDATE SET public_key=$1, fingerprint=$2, version=$3, login_key=$4, started_at=now(), seen_at=now()`, pub.Bytes(), pub.Fingerprint(), c.Version, login); err != nil {
			return err
		}
		if before == pub.Fingerprint() {
			return nil
		}
		return audit.Log(ctx, tx, 0, "collector.key", "settings", 0, map[string]string{"fingerprint": before}, map[string]string{"fingerprint": pub.Fingerprint()})
	})
}

// Run checks hosts until ctx ends.
func (c *Collector) Run(ctx context.Context) error {
	if err := c.Announce(ctx); err != nil {
		return err
	}
	slog.Info("collector started", "version", c.Version, "key", c.Key.Public().Fingerprint())
	every := c.Every
	if every == 0 {
		every = 2 * time.Second
	}
	var wg sync.WaitGroup
	defer func() { wg.Wait(); c.jumps.closeAll() }()
	for _, work := range []func(context.Context, time.Duration){c.scans, c.sources, c.visits, c.targets, c.model} {
		wg.Add(1)
		go func() { defer wg.Done(); work(ctx, every) }()
	}
	free := make(chan struct{}, 1)
	var mu sync.Mutex
	running := 0
	t := time.NewTicker(every)
	defer t.Stop()
	seen := time.Now()
	for {
		if time.Since(seen) > 20*time.Second {
			if _, err := c.Pool.Exec(ctx, `UPDATE collector SET seen_at=now() WHERE fingerprint=$1`, c.Key.Public().Fingerprint()); err != nil && ctx.Err() == nil {
				slog.Error("collector sign of life", "err", err)
			}
			c.jumps.tidy()
			seen = time.Now()
		}
		mu.Lock()
		n := running
		mu.Unlock()
		due, err := c.claim(ctx, n)
		if err != nil && ctx.Err() == nil {
			slog.Error("look for checks", "err", err)
		}
		mu.Lock()
		running += len(due)
		mu.Unlock()
		for _, x := range due {
			wg.Add(1)
			go func() {
				defer func() {
					mu.Lock()
					running--
					mu.Unlock()
					select {
					case free <- struct{}{}:
					default:
					}
					wg.Done()
				}()
				c.check(ctx, x)
			}()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		case <-free:
		}
	}
}

func scanTarget(r pgx.CollectableRow) (*target, error) {
	var t target
	err := r.Scan(&t.ID, &t.Address, &t.IP, &t.State, &t.Next, &t.Failures, &t.Skip, &t.Credential, &t.Lease)
	return &t, err
}

// claim takes hosts that are due, as many as there is room for: those a
// person asked for first.
func (c *Collector) claim(ctx context.Context, running int) ([]*target, error) {
	rows, err := c.Pool.Query(ctx, `UPDATE host_checks k SET lease_until = now() + $2::interval, started_at = now() FROM hosts h WHERE h.id = k.host_id AND k.host_id IN (
		SELECT q.host_id FROM host_checks q JOIN hosts x ON x.id=q.host_id WHERE x.deleted_at IS NULL AND q.next_at <= now() AND (q.lease_until IS NULL OR q.lease_until < now())
		AND NOT EXISTS (SELECT 1 FROM helpers f WHERE f.host_id=q.host_id AND f.used AND f.seen_at > now() - `+helperSilent+`)
		ORDER BY q.asked_at IS NULL, q.next_at LIMIT greatest(0, (SELECT check_parallel FROM settings) - $1) FOR UPDATE OF q SKIP LOCKED) RETURNING `+targetCols, running, leaseTime)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanTarget)
}

// check does one host and writes down what came out.
func (c *Collector) check(ctx context.Context, t *target) {
	run, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	os, cred, partial, err := c.examine(run, t)
	// a stop of the program must not lose the result, nor leave the host marked as running
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	if ctx.Err() != nil && err != nil || errors.Is(err, errByHelper) {
		if _, err := c.Pool.Exec(save, `UPDATE host_checks SET lease_until=NULL WHERE host_id=$1 AND lease_until=$2`, t.ID, t.Lease); err != nil {
			slog.Error("give back a check", "host", t.ID, "err", err)
		}
		return
	}
	r := result{state: "ok", os: os, credential: cred}
	if partial {
		r.state = "partial"
	}
	if err != nil {
		var f *failure
		switch {
		case errors.As(err, &f):
			r = result{state: f.state, detail: f.detail, tried: f.tried}
		case run.Err() != nil:
			r = result{state: "unreachable", detail: "the check took too long"}
		default:
			slog.Error("check", "host", t.ID, "err", err)
			r = result{state: "error", detail: "internal error, see the log of the collector"}
		}
	}
	if err := record(save, c.Pool, t, r); err != nil {
		slog.Error("record a check", "host", t.ID, "err", err)
	}
}

// result of a check.
type result struct {
	state, detail, os string
	credential        int64
	tried             int
}

func (r result) good() bool { return r.state == "ok" || r.state == "partial" }

// wait returns how long until the next check.
func wait(state string, failures, minutes int) time.Duration {
	normal := time.Duration(minutes) * time.Minute
	double := func(start, limit time.Duration) time.Duration {
		return min(limit, time.Duration(float64(start)*math.Pow(2, float64(min(max(failures-1, 0), 20)))))
	}
	const day = 24 * time.Hour
	d := normal
	switch state {
	case "ok", "partial":
	case "login_failed": // hosts lock out who tries too often
		d = double(max(time.Hour, normal), max(day, normal))
	case "unreachable", "jump", "outpost", "error":
		d = double(min(15*time.Minute, normal), max(6*time.Hour, normal))
	default: // only a person can help; a change of the settings starts a check at once
		d = max(day, normal)
	}
	return time.Duration(float64(d) * (0.9 + 0.2*rand.Float64())) // #nosec G404 -- spreads the load, no secret
}

// record writes the end of a check and plans the next one.
func record(ctx context.Context, pool *pgxpool.Pool, t *target, r result) error {
	failures, skip := 0, 0
	if !r.good() {
		failures, skip = t.Failures+1, t.Skip
		if r.state == "login_failed" {
			skip += r.tried
		}
	}
	var minutes int
	if err := pool.QueryRow(ctx, `SELECT check_minutes FROM settings`).Scan(&minutes); err != nil {
		return err
	}
	var cred *int64
	if r.credential != 0 {
		cred = &r.credential
	}
	// Asked for or settings changed while it was running: again at once. Without a lease it was
	// only used as a jump host: a check somebody asked for is still to come.
	_, err := pool.Exec(ctx, `UPDATE host_checks SET state=$3, detail=$4, state_at=CASE WHEN state=$3 THEN state_at ELSE now() END, finished_at=now(),
		ok_at=CASE WHEN $5 THEN now() ELSE ok_at END, failures=$6, skip=$7, credential_id=coalesce((SELECT id FROM credentials WHERE id=$8), credential_id), os=CASE WHEN $9='' THEN os ELSE $9 END,
		next_at=CASE WHEN $2::timestamptz IS NULL AND asked_at IS NOT NULL THEN next_at WHEN $2 IS NOT NULL AND (asked_at > started_at OR next_at > started_at) THEN now() ELSE now() + $10::interval END,
		asked_at=CASE WHEN $2 IS NULL OR asked_at > started_at THEN asked_at END, lease_until=NULL
		WHERE host_id=$1 AND lease_until IS NOT DISTINCT FROM $2`,
		t.ID, t.Lease, r.state, r.detail, r.good(), failures, skip, cred, r.os, wait(r.state, failures, minutes))
	return err
}

// examine logs in to a host and lets all modules read.
func (c *Collector) examine(ctx context.Context, t *target) (os string, cred int64, partial bool, err error) {
	if err := c.byHelper(ctx, t.ID); err != nil {
		return "", 0, false, err
	}
	if err := c.chain(ctx, t.ID); err != nil {
		return "", 0, false, err
	}
	l, err := c.login(ctx, t)
	if err != nil {
		return "", 0, false, err
	}
	defer l.close()
	if _, err := c.Pool.Exec(ctx, `UPDATE credentials SET used_at=now() WHERE id=$1`, l.cred); err != nil {
		return "", 0, false, err
	}
	rests, err := breaks(ctx, c.Pool, t.ID)
	if err != nil {
		return "", 0, false, err
	}
	watches, err := folders.Due(ctx, c.Pool, t.ID)
	if err != nil {
		return "", 0, false, err
	}
	folder, err := sources.DueFolders(ctx, c.Pool, t.ID)
	if err != nil {
		return "", 0, false, err
	}
	places, err := backups.Due(ctx, c.Pool, t.ID)
	if err != nil {
		return "", 0, false, err
	}
	err = probe.Check{Runner: l, Watches: watches, Texts: folder, Backups: places,
		KeepBackup: func(b probe.Backed) error { return backups.Keep(ctx, c.Pool, t.ID, b) },
		KeepTexts:  func(x probe.Texts) error { return sources.KeepFolder(ctx, c.Pool, t.ID, x) },
		KeepFolder: func(f probe.Folder) error { _, err := folders.Keep(ctx, c.Pool, t.ID, f); return err },
		Sums:       func(version, locale string) map[string]string { return c.checksums(ctx, version, locale) },
		Plugins:    c.plugins(ctx),
		Rests:      func(m *probe.Module) bool { return rests(m.Manifest) },
		Keep: func(r probe.Result) error {
			if r.Module == "system" {
				os, _ = r.Values["os_name"].(string)
			}
			partial = partial || r.Partial()
			return Store(ctx, c.Pool, t.ID, r)
		}}.Do(ctx)
	var broken *lost
	var unknown *probe.Unsupported
	switch {
	case ctx.Err() != nil:
		return "", 0, false, ctx.Err()
	case errors.As(err, &unknown):
		return "", 0, false, fail("unsupported", unknown.Reason)
	case errors.As(err, &broken):
		return "", 0, false, fail("unreachable", broken.Error())
	case err != nil:
		return "", 0, false, err
	}
	return os, l.cred, partial, nil
}

// rested says when the modules last read a host, without those that have to
// run again: somebody asked for a check, or it is due. New programs in the
// folder of a WordPress are a reason to look at all of it again, too.
func rested(ctx context.Context, pool *pgxpool.Pool, host int64) (map[string]time.Time, error) {
	rows, err := pool.Query(ctx, `SELECT r.module, r.checked_at FROM host_results r JOIN host_checks k ON k.host_id=r.host_id WHERE r.host_id=$1 AND k.asked_at IS NULL
		AND NOT (r.module = 'wordpress' AND EXISTS (SELECT 1 FROM host_folders f JOIN folder_changes c ON c.folder_id=f.id WHERE f.host_id=$1 AND f.automatic AND f.watched AND c.settled_at IS NULL AND c.found_at > r.checked_at AND c.path ~* '[.]ph[^/]*$'))`, host)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// Store keeps the values of a module and what changed since the last time.
// What could not be read keeps its last known value and is marked as unread:
// it neither counts as gone nor as in order.
func Store(ctx context.Context, pool *pgxpool.Pool, host int64, r probe.Result) error {
	m := probe.Find(r.Module)
	if m == nil {
		return errors.New("collect: no module " + r.Module)
	}
	if backups.Reads(m.ID) { // an older helper reads it all the same, and it may have been switched off since the check began
		if on, err := backups.On(ctx, pool); err != nil || !on {
			return err
		}
	}
	v, unread := r.Values, r.Unread
	shown := maps.Clone(v)
	for _, f := range m.Fields {
		if f.Quiet {
			delete(shown, f.ID)
		}
	}
	now, err := plain(shown)
	if err != nil {
		return err
	}
	err = db.Tx(ctx, pool, func(tx pgx.Tx) error {
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT data FROM host_results WHERE host_id=$1 AND module=$2 FOR UPDATE`, host, m.ID).Scan(&raw)
		first := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !first {
			return err
		}
		old := map[string]any{}
		if !first {
			if err := json.Unmarshal(raw, &old); err != nil {
				return err
			}
		}
		changed := false
		for _, f := range m.Fields {
			if f.Quiet {
				continue
			}
			was, had := old[f.ID]
			is, have := now[f.ID]
			if !have && had && unread[f.ID] != "" {
				now[f.ID] = was
				continue
			}
			if first || f.Volatile || f.Same(was, is) {
				continue
			}
			changed = true
			if _, err := tx.Exec(ctx, `INSERT INTO host_changes (host_id, module, field, old, new) VALUES ($1,$2,$3,$4,$5)`, host, m.ID, f.ID, jsonb(was, had), jsonb(is, have)); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO host_results (host_id, module, data, unread) VALUES ($1,$2,$3,$4)
			ON CONFLICT (host_id, module) DO UPDATE SET data=$3, unread=$4, checked_at=now(), changed_at=CASE WHEN $5 THEN now() ELSE host_results.changed_at END`,
			host, m.ID, now, unread, changed)
		if err != nil {
			return err
		}
		return found(ctx, tx, host, m.ID, v, unread)
	})
	if err != nil || m.ID != "wordpress" {
		return err
	}
	return folders.Official(ctx, pool, host)
}

func jsonb(v any, have bool) []byte {
	if !have {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// plain turns values into what comes back from the database.
func plain(v probe.Values) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	return out, json.Unmarshal(b, &out)
}

// credentials loads the enabled ones in the given order: those of an outpost
// that logs in itself, or those of the collector. Neither gets those of the other.
func (c *Collector) credentials(ctx context.Context, e *connect.Effective) ([]credential, error) {
	var outpost *int64
	if e.OutpostLogsIn {
		outpost = &e.Outpost
	}
	rows, err := c.Pool.Query(ctx, `SELECT id, kind, username, privilege, networks::text[], sealed_login, sealed_sudo FROM credentials
		WHERE id = ANY($1) AND enabled AND outpost_id IS NOT DISTINCT FROM $2 ORDER BY array_position($1, id)`, e.Credentials, outpost)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[credential])
}

// trusted returns the confirmed key of a host, nil if there is none.
func (c *Collector) trusted(ctx context.Context, host int64) (key []byte, kind string, err error) {
	err = c.Pool.QueryRow(ctx, `SELECT public_key, key_type FROM host_keys WHERE host_id=$1 AND state='trusted'`, host).Scan(&key, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	return key, kind, err
}

// showKey notes a host key that is not confirmed, for a person to decide.
func (c *Collector) showKey(ctx context.Context, host int64, key ssh.PublicKey, changed bool) (string, error) {
	var state string
	// a key that was replaced before and comes back needs a new decision
	err := c.Pool.QueryRow(ctx, `INSERT INTO host_keys (host_id, key_type, public_key, fingerprint) VALUES ($1,$2,$3,$4)
		ON CONFLICT (host_id, fingerprint) DO UPDATE SET last_seen=now(), state=CASE WHEN host_keys.state='old' THEN 'new' ELSE host_keys.state END RETURNING state`,
		host, probe.Clean(key.Type(), 100), key.Marshal(), ssh.FingerprintSHA256(key)).Scan(&state)
	switch {
	case err != nil:
		return "", err
	case state == "rejected":
		return "key_rejected", nil
	case changed:
		return "key_changed", nil
	}
	return "key_new", nil
}

// chain checks the way to a host before anything is opened: no loop, not too long.
func (c *Collector) chain(ctx context.Context, host int64) error {
	seen := []int64{host}
	for {
		e, err := connect.Resolve(ctx, c.Pool, host)
		if err != nil {
			return err
		}
		if e.Route != "jump" || e.JumpHost == 0 || e.Method == "off" || len(e.Conflicts) > 0 {
			return nil // login says what is wrong
		}
		host = e.JumpHost
		if slices.Contains(seen, host) {
			return fail("jump", "loop")
		}
		if len(seen) > maxChain {
			return fail("jump", "too many jump hosts")
		}
		seen = append(seen, host)
	}
}
