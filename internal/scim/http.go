package scim

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/db"
)

const (
	maxBody  = 8 << 20 // a group with many thousand members
	maxCount = 200     // resources in one answer
)

// Serve answers a request to Path. It has its own access: only a token of the
// provider counts, no session and no API key. again is asked after a request
// without a valid token: false when there were too many from this address.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, again func() bool) {
	token, _ := cutBearer(r.Header.Get("Authorization"))
	if err := s.allowed(r.Context(), token); err != nil {
		if errors.Is(err, errToken) {
			if !again() {
				w.Header().Set("Retry-After", "60")
				err = &Error{http.StatusTooManyRequests, "", "Too many requests without a valid token."}
			} else {
				w.Header().Set("WWW-Authenticate", `Bearer realm="scim"`)
			}
		}
		fail(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := s.route(w, r); err != nil {
		fail(w, r, err)
	}
}

func cutBearer(h string) (string, bool) {
	kind, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(kind, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(token), true
}

func (s *Service) route(w http.ResponseWriter, r *http.Request) error {
	kind, id, _ := strings.Cut(strings.Trim(strings.TrimPrefix(r.URL.Path, Path), "/"), "/")
	switch kind {
	case "Users", "Groups":
		if id == "" {
			switch r.Method {
			case http.MethodGet:
				return s.list(w, r, kind == "Users")
			case http.MethodPost:
				return s.add(w, r, kind == "Users")
			}
			return notAllowed(w, "GET, POST")
		}
		if kind == "Users" {
			return s.oneUser(w, r, id)
		}
		return s.oneGroup(w, r, id)
	case "ServiceProviderConfig", "ResourceTypes", "Schemas":
		if r.Method != http.MethodGet {
			return notAllowed(w, "GET")
		}
		if kind == "ServiceProviderConfig" {
			return send(w, http.StatusOK, s.config())
		}
		list := s.schemas()
		if kind == "ResourceTypes" {
			list = s.resourceTypes()
		}
		if id == "" {
			return send(w, http.StatusOK, listOf(list, len(list), 1))
		}
		for _, x := range list {
			if x["id"] == id {
				return send(w, http.StatusOK, x)
			}
		}
	case "Bulk", "Me":
		return &Error{http.StatusNotImplemented, "", kind + " is not supported."}
	}
	return missingOne("This address does not exist.")
}

func (s *Service) add(w http.ResponseWriter, r *http.Request, people bool) error {
	body, err := read(r)
	if err != nil {
		return err
	}
	pick, err := picked(r)
	if err != nil {
		return err
	}
	var out object
	if people {
		u, err := s.create(r.Context(), body)
		if err != nil {
			return err
		}
		out = s.userOut(u)
	} else {
		g, err := s.createGroup(r.Context(), body)
		if err != nil {
			return err
		}
		out = s.groupOut(g, true)
	}
	if m, ok := out["meta"].(object); ok {
		if at, ok := m["location"].(string); ok {
			w.Header().Set("Location", at)
		}
	}
	return send(w, http.StatusCreated, pick.of(out))
}

func (s *Service) oneUser(w http.ResponseWriter, r *http.Request, id string) error {
	pick, err := picked(r)
	if err != nil {
		return err
	}
	var u user
	switch r.Method {
	case http.MethodGet:
		u, err = getUser(r.Context(), s.Pool, id)
	case http.MethodPut, http.MethodPatch:
		var body object
		if body, err = read(r); err != nil {
			return err
		}
		edit := replace(body)
		if r.Method == http.MethodPatch {
			ops, err := readOps(body)
			if err != nil {
				return err
			}
			edit = func(u *user) error { return u.patch(ops) }
		}
		u, err = s.update(r.Context(), id, edit)
	case http.MethodDelete:
		if err := s.remove(r.Context(), id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	default:
		return notAllowed(w, "GET, PUT, PATCH, DELETE")
	}
	if err != nil {
		return err
	}
	return send(w, http.StatusOK, pick.of(s.userOut(u)))
}

func (s *Service) oneGroup(w http.ResponseWriter, r *http.Request, id string) error {
	pick, err := picked(r)
	if err != nil {
		return err
	}
	members := pick.wants("members")
	var g group
	switch r.Method {
	case http.MethodGet:
		g, err = getGroup(r.Context(), s.Pool, id, members)
	case http.MethodPut, http.MethodPatch:
		body, e := read(r)
		if e != nil {
			return e
		}
		var list []groupChange
		if r.Method == http.MethodPatch {
			ops, e := readOps(body)
			if e != nil {
				return e
			}
			list, err = patchGroup(ops)
		} else {
			var c groupChange
			c, err = readGroup(body)
			list = []groupChange{c}
		}
		if err != nil {
			return err
		}
		// a change of one member need not send back all of them
		quiet := r.Method == http.MethodPatch && len(pick.only) == 0
		if g, err = s.updateGroup(r.Context(), id, members && !quiet, list); err == nil && quiet {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
	case http.MethodDelete:
		if err := s.removeGroup(r.Context(), id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	default:
		return notAllowed(w, "GET, PUT, PATCH, DELETE")
	}
	if err != nil {
		return err
	}
	return send(w, http.StatusOK, pick.of(s.groupOut(g, members)))
}

// list answers with the people or groups that a filter leaves, page by page.
func (s *Service) list(w http.ResponseWriter, r *http.Request, people bool) error {
	q := r.URL.Query()
	number := func(name string, def int) (int, error) {
		if q.Get(name) == "" {
			return def, nil
		}
		n, err := strconv.Atoi(q.Get(name))
		if err != nil {
			return 0, badValue(name + " must be a number.")
		}
		return n, nil
	}
	start, err := number("startIndex", 1)
	if err != nil {
		return err
	}
	count, err := number("count", 100)
	if err != nil {
		return err
	}
	start, count = min(max(start, 1), 1_000_000_000), min(max(count, 0), maxCount)
	pick, err := picked(r)
	if err != nil {
		return err
	}
	from, cols := groupFrom, groupColumns
	if people {
		from, cols = userFrom, userColumns
	}
	cond, args := "", []any{}
	if f := q.Get("filter"); f != "" {
		tree, err := parseFilter(f)
		if err != nil {
			return err
		}
		if cond, err = tree.where(cols, &args); err != nil {
			return err
		}
		cond = " AND " + cond
	}
	total, out := 0, []object{}
	// one view of the data for the number and the page
	err = pgx.BeginTxFunc(r.Context(), s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT count(*)`+from+cond, args...).Scan(&total); err != nil || count == 0 || total < start {
			return err
		}
		n := len(args)
		page := cond + ` ORDER BY x.id LIMIT $` + strconv.Itoa(n+1) + ` OFFSET $` + strconv.Itoa(n+2)
		args = append(args, count, start-1)
		if people {
			return collect(r.Context(), tx, scanUser, userSelect+page, args, func(u user) { out = append(out, pick.of(s.userOut(u))) })
		}
		members := pick.wants("members")
		return collect(r.Context(), tx, scanGroup, groupSelect(members)+page, args, func(g group) { out = append(out, pick.of(s.groupOut(g, members))) })
	})
	if err != nil {
		return err
	}
	return send(w, http.StatusOK, listOf(out, total, start))
}

func collect[T any](ctx context.Context, q db.Querier, scan pgx.RowToFunc[T], sql string, args []any, each func(T)) error {
	l, err := db.List(ctx, q, scan, sql, args...)
	for _, x := range l {
		each(x)
	}
	return err
}

func listOf(list []object, total, start int) object {
	return object{"schemas": []string{schemaMsg + "ListResponse"}, "totalResults": total, "startIndex": start, "itemsPerPage": len(list), "Resources": list}
}

// ---- attributes and excludedAttributes (RFC 7644, 3.4.2.5)

type selection struct{ only, without []string }

func picked(r *http.Request) (selection, error) {
	names := func(name string) []string {
		var out []string
		for f := range strings.SplitSeq(r.URL.Query().Get(name), ",") {
			if f = strings.TrimSpace(f); f != "" {
				out = append(out, attrName(f))
			}
		}
		return out
	}
	p := selection{names("attributes"), names("excludedAttributes")}
	if len(p.only) > 0 && len(p.without) > 0 {
		return p, badValue("attributes and excludedAttributes cannot be used together.")
	}
	return p, nil
}

func (p selection) wants(attr string) bool {
	if len(p.only) > 0 {
		return slices.ContainsFunc(p.only, func(o string) bool { return o == attr || strings.HasPrefix(o, attr+".") })
	}
	return !slices.Contains(p.without, attr)
}

// of leaves only the chosen attributes; id and schemas are always there.
func (p selection) of(m object) object {
	for k, v := range m {
		name := strings.ToLower(k)
		if name == "id" || name == "schemas" {
			continue
		}
		if !p.wants(name) {
			delete(m, k)
			continue
		}
		if slices.Contains(p.only, name) {
			continue // all of it
		}
		keep := func(o object) {
			for sub := range o {
				if !p.wants(name + "." + strings.ToLower(sub)) {
					delete(o, sub)
				}
			}
		}
		switch v := v.(type) {
		case object:
			keep(v)
		case []object:
			for _, o := range v {
				keep(o)
			}
		case []ref:
			list := make([]object, 0, len(v))
			for _, x := range v {
				o := object{"value": x.Value, "$ref": x.Ref, "display": x.Display}
				put(o, "type", x.Type)
				keep(o)
				list = append(list, o)
			}
			m[k] = list
		}
	}
	return m
}

// ---- reading and answering

func read(r *http.Request) (object, error) {
	dec := json.NewDecoder(r.Body)
	var v any
	err := dec.Decode(&v)
	if err == nil {
		if _, e := dec.Token(); !errors.Is(e, io.EOF) {
			err = errors.New("more than one value")
		}
	}
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return nil, &Error{http.StatusRequestEntityTooLarge, "", "The request is too large."}
	}
	body, ok := v.(object)
	if err != nil || !ok {
		return nil, bad("invalidSyntax", "The body must be one JSON object.")
	}
	return body, nil
}

func send(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/scim+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func notAllowed(w http.ResponseWriter, methods string) error {
	w.Header().Set("Allow", methods)
	return &Error{http.StatusMethodNotAllowed, "", "Only " + methods + " work here."}
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		slog.Error("SCIM request failed", "method", r.Method, "err", err)
		e = &Error{http.StatusInternalServerError, "", "Internal error; the log of the server tells more."}
	}
	out := object{"schemas": []string{schemaMsg + "Error"}, "status": strconv.Itoa(e.Status), "detail": e.Detail}
	put(out, "scimType", e.Type)
	_ = send(w, e.Status, out)
}
