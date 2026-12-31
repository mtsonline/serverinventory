package server

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// Most routes only hand something to a service and send back what it says. The
// functions here make a handler of such a method of a service: the name says
// what comes with the request and what goes back. Whether somebody may do it is
// decided by the service.
//
// What comes with the request is read in this order: numbers of the path, body.

type (
	// handler answers a request; what it returns is sent as an error.
	handler = func(w http.ResponseWriter, r *http.Request) error
	// personFunc is a handler that needs to know who is asking.
	personFunc = func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error
	// register adds a route.
	register = func(pattern string, fn handler)
)

// show answers with what there is once.
func show[T any](get func(context.Context, *auth.Principal) (T, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		v, err := get(r.Context(), p)
		return answer(w, v, err)
	}
}

// showOne answers with what belongs to the {id} of the path.
func showOne[T any](get func(context.Context, *auth.Principal, int64) (T, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		v, err := get(r.Context(), p, id)
		return answer(w, v, err)
	}
}

// showOf answers with what belongs to one of a kind, e.g. the {id} of a
// network; the kind "" is the whole inventory and has no {id}.
func showOf[T any](kind string, get func(context.Context, *auth.Principal, string, int64) (T, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := placeID(r, kind)
		if err != nil {
			return err
		}
		v, err := get(r.Context(), p, kind, id)
		return answer(w, v, err)
	}
}

// ask reads the body and answers with what comes out.
func ask[In, Out any](do func(context.Context, *auth.Principal, In) (Out, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in In
		if err := readJSON(r, &in); err != nil {
			return err
		}
		v, err := do(r.Context(), p, in)
		return answer(w, v, err)
	}
}

// store reads the body and keeps it.
func store[In any](keep func(context.Context, *auth.Principal, In) error) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in In
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, keep(r.Context(), p, in))
	}
}

// storeOne reads the body and keeps it for the {id} of the path.
func storeOne[In any](keep func(context.Context, *auth.Principal, int64, In) error) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in In
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, keep(r.Context(), p, id, in))
	}
}

// storeOf reads the body and keeps it for one of a kind (see showOf).
func storeOf[In any](kind string, keep func(context.Context, *auth.Principal, string, int64, In) error) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := placeID(r, kind)
		if err != nil {
			return err
		}
		var in In
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, keep(r.Context(), p, kind, id, in))
	}
}

// change adds something (a route without {id}) or changes the {id} of the path, and answers with it.
func change[In, Out any](keep func(context.Context, *auth.Principal, int64, In) (Out, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := optID(r, "id")
		if err != nil {
			return err
		}
		var in In
		if err := readJSON(r, &in); err != nil {
			return err
		}
		v, err := keep(r.Context(), p, id, in)
		return answer(w, v, err)
	}
}

// entry is change for what answers with the number of the entry.
func entry[In any](keep func(context.Context, *auth.Principal, int64, In) (int64, error)) personFunc {
	return change(func(ctx context.Context, p *auth.Principal, id int64, in In) (map[string]int64, error) {
		id, err := keep(ctx, p, id, in)
		return map[string]int64{"id": id}, err
	})
}

// entryAt is entry for what belongs to one of a kind (see showOf); its own number is called name in the path.
func entryAt[In any](kind, name string, keep func(ctx context.Context, p *auth.Principal, kind string, at, id int64, in In) (int64, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		at, err := placeID(r, kind)
		if err != nil {
			return err
		}
		id, err := optID(r, name)
		if err != nil {
			return err
		}
		var in In
		if err := readJSON(r, &in); err != nil {
			return err
		}
		id, err = keep(r.Context(), p, kind, at, id, in)
		return answer(w, map[string]int64{"id": id}, err)
	}
}

// act does something with the {id} of the path, e.g. delete it.
func act(do func(context.Context, *auth.Principal, int64) error) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, do(r.Context(), p, id))
	}
}

// actOf is act for one of a kind.
func actOf(kind string, do func(context.Context, *auth.Principal, string, int64) error) personFunc {
	return act(func(ctx context.Context, p *auth.Principal, id int64) error { return do(ctx, p, kind, id) })
}

// actAt is act for what belongs to one of a kind (see entryAt).
func actAt(kind, name string, do func(ctx context.Context, p *auth.Principal, kind string, at, id int64) error) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		at, err := placeID(r, kind)
		if err != nil {
			return err
		}
		id, err := pathID(r, name)
		if err != nil {
			return err
		}
		return ok(w, do(r.Context(), p, kind, at, id))
	}
}

// list answers with the entries that a filter of the query leaves.
func list[F, T any](filter func(*http.Request) (F, error), get func(context.Context, *auth.Principal, F) (T, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := filter(r)
		if err != nil {
			return err
		}
		v, err := get(r.Context(), p, f)
		return answer(w, v, err)
	}
}

// counts answers with how many there are of each value of ?by=.
func counts[F any](filter func(*http.Request) (F, error), get func(context.Context, *auth.Principal, F, string) (*inventory.Shares, error)) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		return list(filter, func(ctx context.Context, p *auth.Principal, f F) (*inventory.Shares, error) {
			return get(ctx, p, f, r.URL.Query().Get("by"))
		})(w, r, p)
	}
}

// export sends such a list as a table.
func export[F any](file string, filter func(*http.Request) (F, error), write func(ctx context.Context, p *auth.Principal, f F, sep rune, to io.Writer) error) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := filter(r)
		if err != nil {
			return err
		}
		return write(r.Context(), p, f, separator(r), &csvAnswer{w: w, name: file})
	}
}

// noting adds the service that notes down who took a table along.
func noting[F any](inv *inventory.Service, write func(ctx context.Context, inv *inventory.Service, p *auth.Principal, f F, sep rune, to io.Writer) error) func(context.Context, *auth.Principal, F, rune, io.Writer) error {
	return func(ctx context.Context, p *auth.Principal, f F, sep rune, to io.Writer) error {
		return write(ctx, inv, p, f, sep, to)
	}
}

// ---- answers

func ok(w http.ResponseWriter, err error) error {
	return answer(w, map[string]bool{"ok": true}, err)
}

// answer writes v, or returns the error.
func answer(w http.ResponseWriter, v any, err error) error {
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, v)
}

// csvAnswer sends the headers with the first bytes, so an error before still gets its own status.
type csvAnswer struct {
	w    http.ResponseWriter
	name string
	sent bool
}

func (c *csvAnswer) Write(b []byte) (int, error) {
	if !c.sent {
		c.sent = true
		c.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		c.w.Header().Set("Content-Disposition", `attachment; filename="`+c.name+`"`)
		c.w.Header().Set("Cache-Control", "no-store")
	}
	return c.w.Write(b)
}

// ---- what comes with a request

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, apperr.NotFound("err.not_found")
	}
	return id, nil
}

// optID reads an optional numeric path value (0 when the route has none).
func optID(r *http.Request, name string) (int64, error) {
	if r.PathValue(name) == "" {
		return 0, nil
	}
	return pathID(r, name)
}

// placeID reads the id of a host, list or network; everywhere has none.
func placeID(r *http.Request, kind string) (int64, error) {
	if kind == "" {
		return 0, nil
	}
	return pathID(r, "id")
}

// number reads an optional number of the query; the word "none" stands for -1.
func number(r *http.Request, name string) (int64, error) {
	v := r.URL.Query().Get(name)
	switch v {
	case "":
		return 0, nil
	case "none":
		return -1, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, apperr.BadRequest("err.filter")
	}
	return n, nil
}

// numbers reads several of them.
func numbers(r *http.Request, to map[string]*int64) error {
	for name, n := range to {
		var err error
		if *n, err = number(r, name); err != nil {
			return err
		}
	}
	return nil
}

// area reads the filter by network and list.
func area(r *http.Request) (network, list int64, err error) {
	err = numbers(r, map[string]*int64{"network": &network, "list": &list})
	return network, list, err
}

// paging reads page and limit; which limits there are, says the list.
func paging(r *http.Request) (page, limit int, err error) {
	for name, to := range map[string]*int{"page": &page, "limit": &limit} {
		n, err := number(r, name)
		if err != nil || n < 0 || name == "limit" && n > 1000 {
			return 0, 0, apperr.BadRequest("err.limit")
		}
		*to = int(min(n, 1_000_000))
	}
	return page, limit, nil
}

// pagingOf is paging for the lists that leave the check of the limit to us.
func pagingOf(r *http.Request) (page, limit int, err error) {
	if page, limit, err = paging(r); err == nil && limit != 0 && !slices.Contains(inventory.Limits, limit) {
		err = apperr.BadRequest("err.limit")
	}
	return page, limit, err
}

// days reads a span counted from today; 0: none was asked for.
func days(r *http.Request) (int, error) {
	n, err := number(r, "days")
	if err != nil || n < 0 || n > 3650 {
		return 0, apperr.BadRequest("err.filter")
	}
	return int(n), nil
}

func separator(r *http.Request) rune {
	if r.URL.Query().Get("sep") == "semicolon" {
		return ';'
	}
	return ','
}
