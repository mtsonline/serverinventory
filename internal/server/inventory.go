package server

import (
	"net/http"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

type personFunc = func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error

// inventoryRoutes adds hosts, lists, networks, contacts and comments.
func (s *Server) inventoryRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/hosts", s.seen(s.hosts))
	h("POST /api/v1/hosts", s.user(s.saveHost))
	h("GET /api/v1/hosts/{id}", s.user(s.getHost))
	h("PUT /api/v1/hosts/{id}", s.user(s.saveHost))
	h("GET /api/v1/hosts/{id}/flaws", s.user(s.hostFlaws))
	h("GET /api/v1/hosts/{id}/responsible", s.user(s.hostDuties))
	h("POST /api/v1/hosts/change", s.user(s.changeHosts))
	h("POST /api/v1/hosts/import", s.user(s.importHosts))
	h("GET /api/v1/hosts/export.csv", s.user(s.exportHosts))
	h("GET /api/v1/tags", s.user(s.tags))
	h("GET /api/v1/systems", s.user(s.systems))
	h("GET /api/v1/contacts", s.user(s.contacts))
	h("POST /api/v1/contacts", s.user(s.saveContact))
	h("PUT /api/v1/contacts/{id}", s.user(s.saveContact))
	h("DELETE /api/v1/contacts/{id}", s.user(s.deleteContact))
	h("PUT /api/v1/comments/{id}", s.user(s.editComment))
	h("DELETE /api/v1/comments/{id}", s.user(s.deleteComment))
	h("GET /api/v1/comments/{id}/versions", s.user(s.commentVersions))
	for _, kind := range []string{"lists", "networks"} {
		h("GET /api/v1/"+kind, s.seen(s.areas(kind)))
		h("POST /api/v1/"+kind, s.user(s.saveArea(kind)))
		h("GET /api/v1/"+kind+"/{id}", s.user(s.area(kind)))
		h("PUT /api/v1/"+kind+"/{id}", s.user(s.saveArea(kind)))
		h("DELETE /api/v1/"+kind+"/{id}", s.user(s.deleteArea(kind)))
	}
	for kind := range inventory.Kinds {
		h("GET /api/v1/"+kind+"/{id}/comments", s.user(s.comments(kind)))
		h("POST /api/v1/"+kind+"/{id}/comments", s.user(s.addComment(kind)))
		h("GET /api/v1/"+kind+"/{id}/duties", s.user(s.objectDuties(kind)))
		h("PUT /api/v1/"+kind+"/{id}/duties", s.user(s.saveDuties(kind)))
	}
	for _, kind := range inventory.Areas {
		h("GET /api/v1/"+kind+"/{id}/access", s.user(s.access(kind)))
		h("PUT /api/v1/"+kind+"/{id}/access", s.fresh(s.saveAccess(kind)))
	}
	for _, kind := range []string{"hosts", "sites", "apps", "containers"} {
		h("POST /api/v1/"+kind+"/test", s.user(s.changeTests(kind)))
	}
	for _, kind := range []string{"sites", "apps", "containers"} {
		h("DELETE /api/v1/"+kind+"/{id}", s.user(s.forget(kind)))
		h("GET /api/v1/"+kind+"/{id}/responsible", s.user(s.itemDuties(kind)))
	}
	h("GET /api/v1/sites", s.seen(s.sites))
	h("GET /api/v1/sites/{id}", s.user(s.website))
	h("GET /api/v1/site-kinds", s.user(s.siteKinds))
	h("GET /api/v1/apps", s.seen(s.apps))
	h("GET /api/v1/containers", s.seen(s.containers))
	h("GET /api/v1/containers/{id}", s.user(s.container))
	h("GET /api/v1/apps/{id}", s.user(s.app))
	h("GET /api/v1/app-versions", s.user(s.appVersions))
	h("GET /api/v1/online", s.user(s.online))
	h("PUT /api/v1/online", s.user(s.saveOnline))
}

func ok(w http.ResponseWriter, err error) error {
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]bool{"ok": true})
}

// answer writes v, or returns the error.
func answer(w http.ResponseWriter, v any, err error) error {
	if err != nil {
		return err
	}
	return writeJSON(w, 200, v)
}

// number reads an optional number of the query; words are the allowed words
// that stand for a negative one ("none" = -1).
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

func (s *Server) hostFilter(r *http.Request) (inventory.Filter, error) {
	q := r.URL.Query()
	f := inventory.Filter{Search: q.Get("q"), Tag: q.Get("tag"), Trash: q.Get("trash") == "true", Sort: q.Get("sort"), State: q.Get("state"), Test: q.Get("test"), OS: q.Get("os"), Support: q.Get("support"), Expires: q.Get("expires"), Update: q.Get("update"), Updates: q.Get("updates"), Flaws: q.Get("flaws"), Backup: q.Get("backup"), Flaw: q.Get("flaw"), App: q.Get("app"), AppVersion: q.Get("app_version"), Site: q.Get("site"), Level: q.Get("level")}
	var page, limit int64
	for name, dst := range map[string]*int64{"network": &f.Network, "list": &f.List, "contact": &f.Contact, "page": &page, "limit": &limit} {
		n, err := number(r, name)
		if err != nil {
			return f, err
		}
		*dst = n
	}
	f.Page, f.Limit = int(min(page, 1_000_000)), int(min(limit, 1_000_000))
	if f.Backup != "" {
		return f, s.Backups.Needed(r.Context())
	}
	return f, nil
}

func (s *Server) hosts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := s.hostFilter(r)
	if err != nil {
		return err
	}
	l, err := s.Inventory.Hosts(r.Context(), p, f)
	return answer(w, l, err)
}

func (s *Server) getHost(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	h, err := s.Inventory.Host(r.Context(), p, id)
	return answer(w, h, err)
}

func (s *Server) hostFlaws(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	f, err := s.Inventory.HostFlaws(r.Context(), p, id)
	return answer(w, f, err)
}

func (s *Server) saveHost(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := optID(r, "id")
	if err != nil {
		return err
	}
	var in inventory.HostInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err = s.Inventory.SaveHost(r.Context(), p, id, in)
	return answer(w, map[string]int64{"id": id}, err)
}

func (s *Server) hostDuties(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	d, err := s.Inventory.HostDuties(r.Context(), p, id)
	return answer(w, d, err)
}

func (s *Server) changeHosts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in inventory.Change
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Inventory.ChangeHosts(r.Context(), p, in))
}

// changeTests marks test systems.
func (s *Server) changeTests(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in inventory.TestChange
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Inventory.ChangeTests(r.Context(), p, kind, in))
	}
}

func (s *Server) importHosts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in inventory.Import
	if err := readJSON(r, &in); err != nil {
		return err
	}
	l, err := s.Inventory.ImportHosts(r.Context(), p, in)
	return answer(w, l, err)
}

func (s *Server) exportHosts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := s.hostFilter(r)
	if err != nil {
		return err
	}
	return s.Inventory.ExportHosts(r.Context(), p, f, separator(r), &csvAnswer{w: w, name: "hosts.csv"})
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

func (s *Server) tags(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	l, err := s.Inventory.Tags(r.Context(), p)
	return answer(w, l, err)
}

func (s *Server) contacts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	l, err := s.Inventory.Contacts(r.Context(), p)
	return answer(w, l, err)
}

func (s *Server) saveContact(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := optID(r, "id")
	if err != nil {
		return err
	}
	var in inventory.ContactInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err = s.Inventory.SaveContact(r.Context(), p, id, in)
	return answer(w, map[string]int64{"id": id}, err)
}

func (s *Server) deleteContact(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	replace, err := number(r, "replace") // "none": those places then have nobody
	if err != nil {
		return err
	}
	return ok(w, s.Inventory.DeleteContact(r.Context(), p, id, max(replace, 0), replace < 0))
}

func (s *Server) areas(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		l, err := s.Inventory.Areas(r.Context(), p, kind)
		return answer(w, l, err)
	}
}

func (s *Server) area(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		a, err := s.Inventory.Area(r.Context(), p, kind, id)
		return answer(w, a, err)
	}
}

func (s *Server) saveArea(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := optID(r, "id")
		if err != nil {
			return err
		}
		var in inventory.AreaInput
		if err := readJSON(r, &in); err != nil {
			return err
		}
		id, err = s.Inventory.SaveArea(r.Context(), p, kind, id, in)
		return answer(w, map[string]int64{"id": id}, err)
	}
}

func (s *Server) deleteArea(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Inventory.DeleteArea(r.Context(), p, kind, id))
	}
}

func (s *Server) comments(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		l, err := s.Inventory.Comments(r.Context(), p, kind, id)
		return answer(w, l, err)
	}
}

func (s *Server) addComment(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct{ Field, Body string }
		if err := readJSON(r, &in); err != nil {
			return err
		}
		cid, err := s.Inventory.AddComment(r.Context(), p, kind, id, in.Field, in.Body)
		return answer(w, map[string]int64{"id": cid}, err)
	}
}

func (s *Server) editComment(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct{ Body string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Inventory.EditComment(r.Context(), p, id, in.Body))
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Inventory.DeleteComment(r.Context(), p, id))
}

func (s *Server) commentVersions(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	l, err := s.Inventory.CommentVersions(r.Context(), p, id)
	return answer(w, l, err)
}

func (s *Server) objectDuties(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		l, err := s.Inventory.ObjectDuties(r.Context(), p, kind, id)
		return answer(w, l, err)
	}
}

func (s *Server) saveDuties(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in []inventory.Assigned
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Inventory.SaveDuties(r.Context(), p, kind, id, in))
	}
}

func (s *Server) access(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		l, err := s.Inventory.Access(r.Context(), p, kind, id)
		return answer(w, l, err)
	}
}

func (s *Server) saveAccess(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in []inventory.Access
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Inventory.SaveAccess(r.Context(), p, kind, id, in))
	}
}

func (s *Server) systems(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Inventory.Systems(r.Context(), p)
	return answer(w, v, err)
}
