package server

import (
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
func (s *Server) connectRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/collector", s.user(s.collector))
	h("PUT /api/v1/collector", s.user(s.savePace))
	h("GET /api/v1/own-net", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		v, err := s.Connect.OwnNet(r.Context(), p)
		return answer(w, v, err)
	}))
	h("POST /api/v1/own-net/try", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in connect.OwnNet
		if err := readJSON(r, &in); err != nil {
			return err
		}
		v, err := s.Connect.TryOwnNet(r.Context(), p, in)
		return answer(w, v, err)
	}))
	h("PUT /api/v1/own-net", s.fresh(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in connect.OwnNet
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Connect.SaveOwnNet(r.Context(), p, in))
	}))
	h("GET /api/v1/modules", s.user(s.modules))
	h("GET /api/v1/credentials", s.user(s.credentials))
	h("POST /api/v1/credentials", s.fresh(s.saveCredential))
	h("PUT /api/v1/credentials/{id}", s.fresh(s.saveCredential))
	h("DELETE /api/v1/credentials/{id}", s.fresh(s.deleteCredential))
	h("GET /api/v1/connection", s.user(s.connection("")))
	h("PUT /api/v1/connection", s.fresh(s.saveConnection("")))
	for _, kind := range inventory.Areas {
		h("GET /api/v1/"+kind+"/{id}/connection", s.user(s.connection(kind)))
		h("PUT /api/v1/"+kind+"/{id}/connection", s.fresh(s.saveConnection(kind)))
	}
	h("GET /api/v1/hosts/{id}/effective", s.user(s.effective))
	h("GET /api/v1/hosts/{id}/status", s.user(s.hostStatus))
	h("GET /api/v1/hosts/{id}/changes", s.user(s.hostChanges))
	h("POST /api/v1/hosts/check", s.user(s.checkHosts))
	h("GET /api/v1/host-keys", s.seen(s.waitingKeys))
	h("POST /api/v1/host-keys/decide", s.fresh(s.decideKeys))
	h("GET /api/v1/networks/{id}/scan", s.user(s.scan))
	h("PUT /api/v1/networks/{id}/scan", s.user(s.saveScan))
	h("POST /api/v1/networks/{id}/scan/start", s.user(s.startScan))
	h("POST /api/v1/networks/{id}/scan/stop", s.user(s.stopScan))
	h("GET /api/v1/found", s.seen(s.found))
	h("POST /api/v1/found/ignore", s.user(s.ignoreFound))
	h("POST /api/v1/found/adopt", s.user(s.adoptFound))
}

func (s *Server) collector(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Connect.Collector(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) savePace(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in connect.Pace
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Connect.SavePace(r.Context(), p, in))
}

// modules shows what runs on the hosts.
func (s *Server) modules(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !p.HasSomewhere(inventory.PermView) {
		return apperr.Forbidden("err.forbidden")
	}
	v, err := backups.Modules(r.Context(), s.Auth.Pool)
	return answer(w, v, err)
}

func (s *Server) credentials(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Connect.Credentials(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) saveCredential(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var id int64
	if r.PathValue("id") != "" {
		var err error
		if id, err = pathID(r, "id"); err != nil {
			return err
		}
	}
	var in connect.CredentialInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := s.Connect.SaveCredential(r.Context(), p, id, in)
	return answer(w, v, err)
}

func (s *Server) deleteCredential(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Connect.DeleteCredential(r.Context(), p, id))
}

// placeID reads the id of a host, list or network; everywhere has none.
func placeID(r *http.Request, kind string) (int64, error) {
	if kind == "" {
		return 0, nil
	}
	return pathID(r, "id")
}

func (s *Server) connection(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := placeID(r, kind)
		if err != nil {
			return err
		}
		v, err := s.Connect.Settings(r.Context(), p, kind, id)
		return answer(w, v, err)
	}
}

func (s *Server) saveConnection(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := placeID(r, kind)
		if err != nil {
			return err
		}
		var in connect.Settings
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Connect.SaveSettings(r.Context(), p, kind, id, in))
	}
}

// forHost answers with what fn says about the host in the path.
func forHost[T any](w http.ResponseWriter, r *http.Request, fn func(id int64) (T, error)) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := fn(id)
	return answer(w, v, err)
}

func (s *Server) effective(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*connect.HostEffective, error) { return s.Connect.Effective(r.Context(), p, id) })
}

func (s *Server) hostStatus(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*connect.Status, error) {
		v, err := s.Connect.Status(r.Context(), p, id)
		if err != nil {
			return nil, err
		}
		order := probe.Manifests() // the system first
		place := func(x connect.Result) int {
			return slices.IndexFunc(order, func(m probe.Manifest) bool { return m.ID == x.Module })
		}
		slices.SortStableFunc(v.Results, func(a, b connect.Result) int { return place(a) - place(b) })
		return v, nil
	})
}

func (s *Server) hostChanges(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		var err error
		if before, err = strconv.ParseInt(v, 10, 64); err != nil || before < 1 {
			return apperr.BadRequest("err.filter")
		}
	}
	return forHost(w, r, func(id int64) ([]connect.ChangeEntry, error) { return s.Connect.Changes(r.Context(), p, id, before) })
}

type idList struct {
	IDs []int64 `json:"ids"`
}

func (s *Server) checkHosts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in idList
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Connect.Check(r.Context(), p, in.IDs))
}

func (s *Server) waitingKeys(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Connect.WaitingKeys(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) decideKeys(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		idList
		Trust bool `json:"trust"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Connect.DecideKeys(r.Context(), p, in.IDs, in.Trust))
}

func (s *Server) scan(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*connect.Scan, error) { return s.Connect.Scan(r.Context(), p, id) })
}

func (s *Server) saveScan(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in connect.ScanSettings
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Connect.SaveScan(r.Context(), p, id, in))
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Connect.StartScan(r.Context(), p, id))
}

func (s *Server) stopScan(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Connect.StopScan(r.Context(), p, id))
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

func (s *Server) ignoreFound(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		idList
		Ignored bool `json:"ignored"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Connect.IgnoreFound(r.Context(), p, in.IDs, in.Ignored))
}

// adoptFound makes hosts of what was found, the same way as the import of a list.
func (s *Server) adoptFound(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		idList
		Tags  []string `json:"tags"`
		Lists []int64  `json:"lists"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	text, err := s.Connect.AdoptFound(r.Context(), p, in.IDs)
	if err != nil {
		return err
	}
	v, err := s.Inventory.ImportHosts(r.Context(), p, inventory.Import{Text: text, Tags: in.Tags, Lists: in.Lists})
	return answer(w, v, err)
}
