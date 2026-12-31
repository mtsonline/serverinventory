package server

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// connectRoutes adds credentials, connections, host keys and the results of the checks.
func (s *Server) connectRoutes(h register) {
	h("GET /api/v1/collector", s.user(show(s.Connect.Collector)))
	h("PUT /api/v1/collector", s.user(store(s.Connect.SavePace)))
	h("GET /api/v1/own-net", s.user(show(s.Connect.OwnNet)))
	h("POST /api/v1/own-net/try", s.user(ask(s.Connect.TryOwnNet)))
	h("PUT /api/v1/own-net", s.fresh(store(s.Connect.SaveOwnNet)))
	h("GET /api/v1/modules", s.user(s.modules))
	h("GET /api/v1/credentials", s.user(show(s.Connect.Credentials)))
	h("POST /api/v1/credentials", s.fresh(change(s.Connect.SaveCredential)))
	h("PUT /api/v1/credentials/{id}", s.fresh(change(s.Connect.SaveCredential)))
	h("DELETE /api/v1/credentials/{id}", s.fresh(act(s.Connect.DeleteCredential)))
	h("GET /api/v1/connection", s.user(showOf("", s.Connect.Settings)))
	h("PUT /api/v1/connection", s.fresh(storeOf("", s.Connect.SaveSettings)))
	for _, kind := range inventory.Areas {
		h("GET /api/v1/"+kind+"/{id}/connection", s.user(showOf(kind, s.Connect.Settings)))
		h("PUT /api/v1/"+kind+"/{id}/connection", s.fresh(storeOf(kind, s.Connect.SaveSettings)))
	}
	h("GET /api/v1/hosts/{id}/effective", s.user(showOne(s.Connect.Effective)))
	h("GET /api/v1/hosts/{id}/status", s.user(showOne(s.hostStatus)))
	h("GET /api/v1/hosts/{id}/changes", s.user(s.hostChanges))
	h("POST /api/v1/hosts/check", s.user(store(func(ctx context.Context, p *auth.Principal, in idList) error { return s.Connect.Check(ctx, p, in.IDs) })))
	h("GET /api/v1/host-keys", s.seen(show(s.Connect.WaitingKeys)))
	h("POST /api/v1/host-keys/decide", s.fresh(store(func(ctx context.Context, p *auth.Principal, in struct {
		idList
		Trust bool `json:"trust"`
	}) error {
		return s.Connect.DecideKeys(ctx, p, in.IDs, in.Trust)
	})))
	h("GET /api/v1/networks/{id}/scan", s.user(showOne(s.Connect.Scan)))
	h("PUT /api/v1/networks/{id}/scan", s.user(storeOne(s.Connect.SaveScan)))
	h("POST /api/v1/networks/{id}/scan/start", s.user(act(s.Connect.StartScan)))
	h("POST /api/v1/networks/{id}/scan/stop", s.user(act(s.Connect.StopScan)))
	h("GET /api/v1/found", s.seen(s.found))
	h("POST /api/v1/found/ignore", s.user(store(func(ctx context.Context, p *auth.Principal, in struct {
		idList
		Ignored bool `json:"ignored"`
	}) error {
		return s.Connect.IgnoreFound(ctx, p, in.IDs, in.Ignored)
	})))
	h("POST /api/v1/found/adopt", s.user(ask(s.adoptFound)))
}

// modules shows what runs on the hosts.
func (s *Server) modules(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !p.HasSomewhere(inventory.PermView) {
		return apperr.Forbidden("err.forbidden")
	}
	v, err := backups.Modules(r.Context(), s.Auth.Pool)
	return answer(w, v, err)
}

func (s *Server) hostStatus(ctx context.Context, p *auth.Principal, id int64) (*connect.Status, error) {
	v, err := s.Connect.Status(ctx, p, id)
	if err != nil {
		return nil, err
	}
	order := probe.Manifests() // the system first
	place := func(x connect.Result) int {
		return slices.IndexFunc(order, func(m probe.Manifest) bool { return m.ID == x.Module })
	}
	slices.SortStableFunc(v.Results, func(a, b connect.Result) int { return place(a) - place(b) })
	return v, nil
}

func (s *Server) hostChanges(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		var err error
		if before, err = strconv.ParseInt(v, 10, 64); err != nil || before < 1 {
			return apperr.BadRequest("err.filter")
		}
	}
	return showOne(func(ctx context.Context, p *auth.Principal, id int64) ([]connect.ChangeEntry, error) {
		return s.Connect.Changes(ctx, p, id, before)
	})(w, r, p)
}

type idList struct {
	IDs []int64 `json:"ids"`
}

func (s *Server) found(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var network int64
	if v := r.URL.Query().Get("network"); v != "" {
		var err error
		if network, err = strconv.ParseInt(v, 10, 64); err != nil || network < 1 {
			return apperr.BadRequest("err.filter")
		}
	}
	v, err := s.Connect.Found(r.Context(), p, network, r.URL.Query().Get("ignored") == "true")
	return answer(w, v, err)
}

// adoptFound makes hosts of what was found, the same way as the import of a list.
func (s *Server) adoptFound(ctx context.Context, p *auth.Principal, in struct {
	idList
	Tags  []string `json:"tags"`
	Lists []int64  `json:"lists"`
}) ([]inventory.Imported, error) {
	text, err := s.Connect.AdoptFound(ctx, p, in.IDs)
	if err != nil {
		return nil, err
	}
	return s.Inventory.ImportHosts(ctx, p, inventory.Import{Text: text, Tags: in.Tags, Lists: in.Lists})
}
