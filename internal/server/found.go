package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/inventory"
)

func itemFilter(r *http.Request) (inventory.ItemFilter, error) {
	q := r.URL.Query()
	f := inventory.ItemFilter{Search: q.Get("q"), Kind: q.Get("kind"), Name: q.Get("name"), Version: q.Get("version"), Support: q.Get("support"),
		Certificate: q.Get("certificate"), Core: q.Get("core"), Suspects: q.Get("suspects"), Expires: q.Get("expires"), OS: q.Get("os"), State: q.Get("state"), ImageState: q.Get("image_state"), Flaws: q.Get("flaws"), Risk: q.Get("risk"), Project: q.Get("project"), Test: q.Get("test"), Gone: q.Get("gone") == "true", Sort: q.Get("sort")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "container": &f.Container, "network": &f.Network, "list": &f.List, "contact": &f.Contact}); err != nil {
		return f, err
	}
	var err error
	f.Page, f.Limit, err = paging(r)
	return f, err
}
