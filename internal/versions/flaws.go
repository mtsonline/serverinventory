package versions

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Known flaws come from OSV as one archive for a whole distribution, so
// nobody learns which packages there are. They are compared here.

// distributions with their own lists. Others are too large for that
// (Ubuntu: 1 GB) or say nothing about their packages: there it stays unknown.
var distributions = map[string]struct {
	name    string
	prefix  string // of the IDs that count
	compare func(a, b string) int
}{
	"flaws-debian": {"Debian", "DEBIAN-", CompareDebian},
	"flaws-alpine": {"Alpine", "ALPINE-", CompareAlpine},
}

// piece of a large file that is read at once
const piece = 8 << 20

// remote reads a large file in pieces, so that it never is in memory or on
// a disk as a whole.
type remote struct {
	ctx     context.Context
	client  *http.Client
	address string
	etag    string
	size    int64
	pieces  [2]struct { // the directory at the end and the place where we are
		at   int64
		data []byte
	}
	last int
}

func (s *Service) open(ctx context.Context, address string) (*remote, error) {
	req, err := http.NewRequestWithContext(ctx, "HEAD", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "serverinventory")
	res, err := s.Client.Do(req)
	if err != nil {
		return nil, err
	}
	_ = res.Body.Close()
	r := &remote{ctx: ctx, client: s.Client, address: address, etag: res.Header.Get("ETag"), size: res.ContentLength}
	if res.StatusCode != http.StatusOK || r.size <= 0 || r.size > 1<<30 || r.etag == "" {
		return nil, fmt.Errorf("status %d, %d bytes", res.StatusCode, r.size)
	}
	return r, nil
}

func (r *remote) load(at int64) ([]byte, error) {
	for i, p := range r.pieces {
		if p.data != nil && p.at == at {
			r.last = i
			return p.data, nil
		}
	}
	end := min(at+piece, r.size)
	req, err := http.NewRequestWithContext(r.ctx, "GET", r.address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "serverinventory")
	req.Header.Set("Range", "bytes="+strconv.FormatInt(at, 10)+"-"+strconv.FormatInt(end-1, 10))
	req.Header.Set("If-Match", r.etag) // never half of the old and half of the new one
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("status %d for a part", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, end-at+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != end-at {
		return nil, errors.New("a part has the wrong size")
	}
	r.last = 1 - r.last
	r.pieces[r.last].at, r.pieces[r.last].data = at, data
	return data, nil
}

func (r *remote) ReadAt(b []byte, off int64) (n int, err error) {
	for n < len(b) {
		if off >= r.size {
			return n, io.EOF
		}
		at := off / piece * piece
		data, err := r.load(at)
		if err != nil {
			return n, err
		}
		c := copy(b[n:], data[off-at:])
		n, off = n+c, off+int64(c)
	}
	return n, nil
}

type flaw struct {
	ID        string  `json:"id"`
	Withdrawn *string `json:"withdrawn"`
	Affected  []struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Ranges []struct {
			Type   string `json:"type"`
			Events []struct {
				Introduced *string `json:"introduced"`
				Fixed      *string `json:"fixed"`
			} `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
}

// span is a range of versions with the flaw; fixed "": there is no correction.
type span struct{ system, pkg, introduced, fixed string }

// spans of one flaw in the form that is stored.
func (f flaw) spans(distribution string, compare func(a, b string) int) []span {
	out := []span{}
	for _, a := range f.Affected {
		if !strings.HasPrefix(a.Package.Ecosystem, distribution+":") || a.Package.Name == "" {
			continue
		}
		for _, r := range a.Ranges {
			if r.Type != "ECOSYSTEM" {
				continue
			}
			from, until := []string{}, []string{}
			for _, e := range r.Events {
				if e.Introduced != nil {
					from = append(from, *e.Introduced)
				}
				if e.Fixed != nil {
					until = append(until, *e.Fixed)
				}
			}
			slices.SortFunc(until, compare)
			for _, start := range from {
				s := span{a.Package.Ecosystem, a.Package.Name, start, ""}
				if start == "0" {
					s.introduced = ""
				}
				for _, u := range until { // the first correction after it
					if s.introduced == "" || compare(u, start) > 0 {
						s.fixed = u
						break
					}
				}
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// flawRows feeds the archive into COPY.
type flawRows struct {
	files        []*zip.File
	distribution string
	prefix       string
	compare      func(a, b string) int
	id           string
	left         []span
	count        int
	err          error
}

func (r *flawRows) Next() bool {
	if len(r.left) > 1 {
		r.left = r.left[1:]
		r.count++
		return true
	}
	r.left = nil
	for len(r.files) > 0 {
		f := r.files[0]
		r.files = r.files[1:]
		name := path.Base(f.Name)
		if !strings.HasPrefix(name, r.prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		var in flaw
		if r.err = readJSON(f, &in); r.err != nil {
			return false
		}
		if in.Withdrawn != nil || len(in.ID) > 100 {
			continue
		}
		r.id = strings.TrimPrefix(in.ID, r.prefix)
		if r.left = in.spans(r.distribution, r.compare); len(r.left) > 0 {
			r.count++
			return true
		}
	}
	return false
}

func readJSON(f *zip.File, v any) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	return json.NewDecoder(io.LimitReader(in, 20<<20)).Decode(v)
}

func (r *flawRows) Values() ([]any, error) {
	s := r.left[0]
	return []any{s.system, s.pkg, r.id, s.introduced, s.fixed}, nil
}

func (r *flawRows) Err() error { return r.err }

// flaws loads the list of a distribution, if there is a new one.
func (s *Service) flaws(ctx context.Context, id string) error {
	d := distributions[id]
	file, err := s.open(ctx, s.OSV+"/"+d.name+"/all.zip")
	if err != nil {
		return err
	}
	var had string
	if err := s.Pool.QueryRow(ctx, `SELECT etag FROM version_lists WHERE id=$1`, id).Scan(&had); err != nil || had == file.etag {
		return err
	}
	archive, err := zip.NewReader(file, file.size)
	if err != nil {
		return err
	}
	rows := &flawRows{files: archive.File, distribution: d.name, prefix: d.prefix, compare: d.compare}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM flaws WHERE starts_with(system, $1)`, d.name+":"); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"flaws"}, []string{"system", "package", "flaw", "introduced", "fixed"}, rows); err != nil {
			return err
		}
		if rows.count == 0 { // an empty answer must not wipe what is known
			return errors.New("no flaws in the archive")
		}
		_, err := tx.Exec(ctx, `UPDATE version_lists SET etag=$2, loaded_at=now() WHERE id=$1`, id, file.etag)
		return err
	})
}

// match compares the packages of containers with the lists: of those that
// changed and, after a new list, of all of its distribution.
func (s *Service) match(ctx context.Context) error {
	for {
		again := false
		err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
			var id int64
			var system string
			err := tx.QueryRow(ctx, `SELECT c.id, flaw_system(c.os_id, c.os_version) FROM containers c JOIN version_lists l ON l.id='flaws-' || c.os_id
				WHERE c.gone_at IS NULL AND c.packages IS NOT NULL AND l.loaded_at IS NOT NULL AND (c.compared_at IS NULL OR c.compared_at < l.loaded_at)
				AND EXISTS (SELECT 1 FROM flaws f WHERE f.system=flaw_system(c.os_id, c.os_version)) ORDER BY c.id LIMIT 1 FOR UPDATE OF c SKIP LOCKED`).Scan(&id, &system)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			again = true
			compare := CompareDebian
			if strings.HasPrefix(system, "Alpine:") {
				compare = CompareAlpine
			}
			// a container uses the kernel of the server, so flaws of its headers do not count
			rows, err := tx.Query(ctx, `SELECT p.name, p.version, p.source_version, f.flaw, f.introduced, f.fixed FROM container_packages p JOIN flaws f ON f.system=$2 AND f.package=p.source WHERE p.container_id=$1 AND p.source <> 'linux'`, id, system)
			if err != nil {
				return err
			}
			found := [][]any{}
			var name, version, source, flaw, introduced, fixed string
			if _, err := pgx.ForEachRow(rows, []any{&name, &version, &source, &flaw, &introduced, &fixed}, func() error {
				if (introduced == "" || compare(source, introduced) >= 0) && (fixed == "" || compare(source, fixed) < 0) {
					found = append(found, []any{id, flaw, name, version, fixed})
				}
				return nil
			}); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM container_flaws WHERE container_id=$1`, id); err != nil {
				return err
			}
			slices.SortFunc(found, func(a, b []any) int { return strings.Compare(fmt.Sprint(a...), fmt.Sprint(b...)) })
			found = slices.CompactFunc(found, func(a, b []any) bool { return a[1] == b[1] && a[2] == b[2] && a[3] == b[3] })
			if _, err := tx.CopyFrom(ctx, pgx.Identifier{"container_flaws"}, []string{"container_id", "flaw", "package", "version", "fixed"}, pgx.CopyFromRows(found)); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE containers SET compared_at=clock_timestamp(), flaws_fixed=(SELECT count(DISTINCT flaw) FROM container_flaws WHERE container_id=$1 AND fixed <> ''),
				flaws_open=(SELECT count(DISTINCT flaw) FROM container_flaws WHERE container_id=$1 AND fixed = '') WHERE id=$1`, id)
			return err
		})
		if err != nil || !again {
			return err
		}
	}
}
