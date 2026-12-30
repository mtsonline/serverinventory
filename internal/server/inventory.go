package server

import (
	"context"
	"net/http"

	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// inventoryRoutes adds hosts, lists, networks, contacts and comments.
func (s *Server) inventoryRoutes(h register) {
	h("GET /api/v1/hosts", s.seen(list(s.hostFilter, s.Inventory.Hosts)))
	h("POST /api/v1/hosts", s.user(entry(s.Inventory.SaveHost)))
	h("GET /api/v1/hosts/{id}", s.user(showOne(s.Inventory.Host)))
	h("PUT /api/v1/hosts/{id}", s.user(entry(s.Inventory.SaveHost)))
	h("GET /api/v1/hosts/{id}/flaws", s.user(showOne(s.Inventory.HostFlaws)))
	h("GET /api/v1/hosts/{id}/responsible", s.user(showOne(s.Inventory.HostDuties)))
	h("POST /api/v1/hosts/change", s.user(store(s.Inventory.ChangeHosts)))
	h("POST /api/v1/hosts/import", s.user(ask(s.Inventory.ImportHosts)))
	h("GET /api/v1/hosts/export.csv", s.user(export("hosts.csv", s.hostFilter, s.Inventory.ExportHosts)))
	h("GET /api/v1/tags", s.user(show(s.Inventory.Tags)))
	h("GET /api/v1/systems", s.user(show(s.Inventory.Systems)))
	h("GET /api/v1/contacts", s.user(show(s.Inventory.Contacts)))
	h("POST /api/v1/contacts", s.user(entry(s.Inventory.SaveContact)))
	h("PUT /api/v1/contacts/{id}", s.user(entry(s.Inventory.SaveContact)))
	h("DELETE /api/v1/contacts/{id}", s.user(s.deleteContact))
	h("PUT /api/v1/comments/{id}", s.user(storeOne(func(ctx context.Context, p *auth.Principal, id int64, in struct{ Body string }) error {
		return s.Inventory.EditComment(ctx, p, id, in.Body)
	})))
	h("DELETE /api/v1/comments/{id}", s.user(act(s.Inventory.DeleteComment)))
	h("GET /api/v1/comments/{id}/versions", s.user(showOne(s.Inventory.CommentVersions)))
	for _, kind := range []string{"lists", "networks"} {
		h("GET /api/v1/"+kind, s.seen(show(func(ctx context.Context, p *auth.Principal) ([]inventory.Area, error) {
			return s.Inventory.Areas(ctx, p, kind)
		})))
		h("POST /api/v1/"+kind, s.user(entry(func(ctx context.Context, p *auth.Principal, id int64, in inventory.AreaInput) (int64, error) {
			return s.Inventory.SaveArea(ctx, p, kind, id, in)
		})))
		h("GET /api/v1/"+kind+"/{id}", s.user(showOf(kind, s.Inventory.Area)))
		h("PUT /api/v1/"+kind+"/{id}", s.user(entry(func(ctx context.Context, p *auth.Principal, id int64, in inventory.AreaInput) (int64, error) {
			return s.Inventory.SaveArea(ctx, p, kind, id, in)
		})))
		h("DELETE /api/v1/"+kind+"/{id}", s.user(actOf(kind, s.Inventory.DeleteArea)))
	}
	for kind := range inventory.Kinds {
		h("GET /api/v1/"+kind+"/{id}/comments", s.user(showOf(kind, s.Inventory.Comments)))
		h("POST /api/v1/"+kind+"/{id}/comments", s.user(entryAt(kind, "", func(ctx context.Context, p *auth.Principal, kind string, at, _ int64, in struct{ Field, Body string }) (int64, error) {
			return s.Inventory.AddComment(ctx, p, kind, at, in.Field, in.Body)
		})))
		h("GET /api/v1/"+kind+"/{id}/duties", s.user(showOf(kind, s.Inventory.ObjectDuties)))
		h("PUT /api/v1/"+kind+"/{id}/duties", s.user(storeOf(kind, s.Inventory.SaveDuties)))
	}
	for _, kind := range inventory.Areas {
		h("GET /api/v1/"+kind+"/{id}/access", s.user(showOf(kind, s.Inventory.Access)))
		h("PUT /api/v1/"+kind+"/{id}/access", s.fresh(storeOf(kind, s.Inventory.SaveAccess)))
	}
	for _, kind := range []string{"hosts", "sites", "apps", "containers"} {
		h("POST /api/v1/"+kind+"/test", s.user(store(func(ctx context.Context, p *auth.Principal, in inventory.TestChange) error {
			return s.Inventory.ChangeTests(ctx, p, kind, in)
		})))
	}
	for _, kind := range []string{"sites", "apps", "containers"} {
		h("DELETE /api/v1/"+kind+"/{id}", s.user(actOf(kind, s.Inventory.Forget)))
		h("GET /api/v1/"+kind+"/{id}/responsible", s.user(showOf(kind, s.Inventory.ItemDuties)))
	}
	h("GET /api/v1/sites", s.seen(list(itemFilter, s.Inventory.Sites)))
	h("GET /api/v1/sites/{id}", s.user(showOne(s.Inventory.Site)))
	h("GET /api/v1/site-kinds", s.user(show(s.Inventory.SiteKinds)))
	h("GET /api/v1/apps", s.seen(list(itemFilter, s.Inventory.Apps)))
	h("GET /api/v1/containers", s.seen(list(itemFilter, s.Inventory.Containers)))
	h("GET /api/v1/containers/{id}", s.user(showOne(s.Inventory.Container)))
	h("GET /api/v1/apps/{id}", s.user(showOne(s.Inventory.App)))
	h("GET /api/v1/app-versions", s.user(show(s.Inventory.AppVersions)))
	h("GET /api/v1/online", s.user(show(s.Versions.Online)))
	h("PUT /api/v1/online", s.user(store(s.Versions.SaveOnline)))
}

func (s *Server) hostFilter(r *http.Request) (inventory.Filter, error) {
	q := r.URL.Query()
	f := inventory.Filter{Search: q.Get("q"), Tag: q.Get("tag"), Trash: q.Get("trash") == "true", Sort: q.Get("sort"), State: q.Get("state"), Test: q.Get("test"), OS: q.Get("os"), Support: q.Get("support"), Expires: q.Get("expires"), Update: q.Get("update"), Updates: q.Get("updates"), Flaws: q.Get("flaws"), Backup: q.Get("backup"), Flaw: q.Get("flaw"), App: q.Get("app"), AppVersion: q.Get("app_version"), Site: q.Get("site"), Level: q.Get("level")}
	if err := numbers(r, map[string]*int64{"network": &f.Network, "list": &f.List, "contact": &f.Contact}); err != nil {
		return f, err
	}
	var err error
	if f.Page, f.Limit, err = paging(r); err == nil && f.Backup != "" {
		err = s.Backups.Needed(r.Context())
	}
	return f, err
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
