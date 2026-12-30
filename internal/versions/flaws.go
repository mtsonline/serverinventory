package versions

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Known flaws come from OSV as one archive for a whole distribution, so
// nobody learns which packages there are. They are compared here.

// distribution is one with a list of its own. The others say nothing about
// their packages, or in a way that would lead to wrong answers (Red Hat and
// SUSE Linux Enterprise: which fix counts depends on the subscription):
// there it stays unknown.
type distribution struct {
	name     string   // of the archive
	prefixes []string // of the IDs that count
	compare  func(a, b string) int
	// advisory: an entry is a notice of the distribution about several flaws.
	advisory bool
	// binary: it names the installed package and not the source it was built from.
	binary bool
	// built: every entry lists the packages built from the source with the
	// version of each. The one it names itself is that of any of them.
	built bool
}

var distributions = map[string]distribution{
	"flaws-debian": {name: "Debian", prefixes: []string{"DEBIAN-"}, compare: CompareDebian},
	"flaws-alpine": {name: "Alpine", prefixes: []string{"ALPINE-"}, compare: CompareAlpine},
	// The whole archive has 1 GB, but the notices are only a small part at one place.
	"flaws-ubuntu":    {name: "Ubuntu", prefixes: []string{"USN-"}, compare: CompareDebian, advisory: true},
	"flaws-rocky":     {name: "Rocky Linux", prefixes: []string{"RLSA-"}, compare: CompareRelease, advisory: true},
	"flaws-almalinux": {name: "AlmaLinux", prefixes: []string{"ALSA-"}, compare: CompareRPM, advisory: true, binary: true},
	"flaws-opensuse":  {name: "openSUSE", prefixes: []string{"openSUSE-SU-", "SUSE-SU-"}, compare: CompareRelease, advisory: true, binary: true, built: true},
}

// lists in the order they are loaded, the small ones first.
var lists = []string{"flaws-alpine", "flaws-rocky", "flaws-almalinux", "flaws-opensuse", "flaws-ubuntu", "flaws-debian"}

// system is the name under which the flaws of an ecosystem are kept, "" for
// another one. paid: its corrections need a subscription.
func (d distribution) system(ecosystem string) (system string, paid bool) {
	rest, ok := strings.CutPrefix(ecosystem, d.name+":")
	if !ok || rest == "" {
		return "", false
	}
	if d.name != "Ubuntu" {
		return ecosystem, false
	}
	rest, paid = strings.CutPrefix(rest, "Pro:")
	rest = strings.TrimSuffix(rest, ":LTS")
	if strings.Trim(rest, "0123456789.") != "" { // for special kernels, FIPS and so on
		return "", false
	}
	return d.name + ":" + rest, paid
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
	if res.StatusCode != http.StatusOK || r.size <= 0 || r.size > 8<<30 || r.etag == "" {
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
	ID        string   `json:"id"`
	Withdrawn *string  `json:"withdrawn"`
	Summary   string   `json:"summary"`
	Aliases   []string `json:"aliases"`
	Upstream  []string `json:"upstream"`
	Related   []string `json:"related"`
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
				Last       *string `json:"last_affected"`
			} `json:"events"`
		} `json:"ranges"`
		Specific struct {
			Binaries []map[string]string `json:"binaries"`
		} `json:"ecosystem_specific"`
	} `json:"affected"`
}

// span is a range of versions with the flaw; fixed "": there is no
// correction, or nobody says so and upto is the last version with it.
type span struct {
	system, pkg, introduced, fixed, upto string
	// module: only for packages of a module, streams like "nodejs:20"; none: not known which
	module  bool
	streams string
	paid    bool
}

// ranges are the spans of the flaw, system says how to keep an ecosystem.
func (f flaw) ranges(system func(string) (string, bool), compare func(a, b string) int) []span {
	out := []span{}
	for _, a := range f.Affected {
		name, paid := system(a.Package.Ecosystem)
		if name == "" || a.Package.Name == "" || len(a.Package.Name) > 200 {
			continue
		}
		for _, r := range a.Ranges {
			if r.Type != "ECOSYSTEM" {
				continue
			}
			from, until, last := []string{}, []string{}, []string{}
			for _, e := range r.Events {
				if e.Introduced != nil {
					from = append(from, *e.Introduced)
				}
				if e.Fixed != nil {
					until = append(until, *e.Fixed)
				}
				if e.Last != nil {
					last = append(last, *e.Last)
				}
			}
			slices.SortFunc(until, compare)
			slices.SortFunc(last, compare)
			for _, start := range from {
				s := span{system: name, pkg: a.Package.Name, introduced: start, paid: paid}
				if start == "0" {
					s.introduced = ""
				}
				for _, u := range until { // the first correction after it
					if s.introduced == "" || compare(u, start) > 0 {
						s.fixed = u
						break
					}
				}
				for _, l := range last {
					if s.fixed == "" && (s.introduced == "" || compare(l, start) >= 0) {
						s.upto = l // the last of them: rather one too many than one missing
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

var (
	cve = regexp.MustCompile(`^CVE-[0-9]{4}-[0-9]{4,}$`)
	// "Important: nodejs:20 security update": only of this stream of the module
	stream = regexp.MustCompile(`\b([A-Za-z0-9_.+-]+:[A-Za-z0-9_.+-]+)`)
	// how packages of modules are marked in their version
	moduleRelease = regexp.MustCompile(`\.module[+_]`)
)

// names are the flaws a notice is about; without one it stands for itself.
func (f flaw) names() []string {
	out := []string{}
	for _, l := range [][]string{f.Upstream, f.Related, f.Aliases} {
		for _, id := range l {
			if cve.MatchString(id) {
				out = append(out, id)
			}
		}
	}
	if len(out) == 0 {
		out = append(out, f.ID)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// streams of the modules a notice is about.
func (f flaw) streams() []string {
	out := []string{}
	for _, m := range stream.FindAllStringSubmatch(f.Summary, -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// unfolded has an entry for every package instead of one for their source.
func (f flaw) unfolded() flaw {
	all := f.Affected
	f.Affected = nil
	for _, a := range all {
		for _, built := range a.Specific.Binaries {
			for name, version := range built {
				x := a
				x.Package.Name, x.Ranges = name, slices.Clone(a.Ranges[:min(len(a.Ranges), 1)])
				for i := range x.Ranges {
					x.Ranges[i].Events = slices.Clone(x.Ranges[i].Events)
					for j := range x.Ranges[i].Events {
						if x.Ranges[i].Events[j].Fixed != nil {
							x.Ranges[i].Events[j].Fixed = &version
						}
					}
				}
				f.Affected = append(f.Affected, x)
			}
		}
	}
	return f
}

// spans of one flaw in the form that is stored.
func (d distribution) spans(f flaw) []span {
	if d.built {
		f = f.unfolded()
	}
	all := f.ranges(d.system, d.compare)
	if !d.advisory {
		return all
	}
	streams := strings.Join(f.streams(), " ")
	at := map[span]int{}
	out := []span{}
	for _, s := range all {
		if s.fixed == "" { // a notice is always about a correction
			continue
		}
		if s.module = moduleRelease.MatchString(s.fixed); s.module {
			s.streams = streams
		}
		// built several times, for example for the next minor release: the first one has the correction
		key := s
		key.fixed = ""
		if i, ok := at[key]; !ok {
			at[key] = len(out)
			out = append(out, s)
		} else if d.compare(s.fixed, out[i].fixed) < 0 {
			out[i] = s
		}
	}
	return out
}

// flawRows feeds the archive into COPY.
type flawRows struct {
	files []*zip.File
	want  func(name string) bool
	// read gives the ID to keep and the rows
	read  func(f flaw) (id string, rows []span)
	id    string
	left  []span
	count int
	err   error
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
		if !strings.HasSuffix(name, ".json") || !r.want(name) {
			continue
		}
		var in flaw
		if r.err = readJSON(f, &in); r.err != nil {
			return false
		}
		if in.Withdrawn != nil || in.ID == "" || len(in.ID) > 100 {
			continue
		}
		if r.id, r.left = r.read(in); len(r.left) > 0 {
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
	return []any{s.system, s.pkg, r.id, s.introduced, s.fixed, s.upto, strings.Fields(s.streams), s.module, s.paid}, nil
}

func (r *flawRows) Err() error { return r.err }

// load replaces the flaws of a list, if there is a new one. names is filled
// while the rows are read.
func (s *Service) load(ctx context.Context, id, archive string, systems []string, rows *flawRows, names map[string][]string) error {
	file, err := s.open(ctx, s.OSV+"/"+url.PathEscape(archive)+"/all.zip")
	if err != nil {
		return err
	}
	var had string
	if err := s.Pool.QueryRow(ctx, `SELECT etag FROM version_lists WHERE id=$1`, id).Scan(&had); err != nil || had == file.etag {
		return err
	}
	all, err := zip.NewReader(file, file.size)
	if err != nil {
		return err
	}
	rows.files = all.File
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, system := range systems {
			if _, err := tx.Exec(ctx, `DELETE FROM flaws WHERE starts_with(system, $1)`, system); err != nil {
				return err
			}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"flaws"}, []string{"system", "package", "flaw", "introduced", "fixed", "upto", "streams", "module", "paid"}, rows); err != nil {
			return err
		}
		if rows.count == 0 { // an empty answer must not wipe what is known
			return errors.New("no flaws in the archive")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM flaw_names WHERE list=$1`, id); err != nil {
			return err
		}
		list := make([][]any, 0, len(names))
		for flaw, n := range names {
			list = append(list, []any{id, flaw, n})
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"flaw_names"}, []string{"list", "flaw", "names"}, pgx.CopyFromRows(list)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE version_lists SET etag=$2, loaded_at=clock_timestamp() WHERE id=$1`, id, file.etag)
		return err
	})
}

// flaws loads the list of a distribution.
func (s *Service) flaws(ctx context.Context, id string) error {
	d := distributions[id]
	names := map[string][]string{}
	return s.load(ctx, id, d.name, []string{d.name + ":"}, &flawRows{
		want: func(name string) bool {
			return slices.ContainsFunc(d.prefixes, func(p string) bool { return strings.HasPrefix(name, p) })
		},
		read: func(f flaw) (string, []span) {
			rows := d.spans(f)
			if !d.advisory {
				return strings.TrimPrefix(f.ID, d.prefixes[0]), rows
			}
			if len(rows) > 0 {
				names[f.ID] = f.names()
			}
			return f.ID, rows
		},
	}, names)
}
