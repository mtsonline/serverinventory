package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/directory"
	"github.com/mtsonline/serverinventory/internal/scim"
)

// provider is an identity provider that talks SCIM.
type provider struct {
	e     *env
	token string
}

type obj = map[string]any

func (p provider) do(method, path string, body any, want int) obj {
	p.e.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		r = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, p.e.srv.URL+scim.Path+path, r)
	req.Header.Set("Content-Type", "application/scim+json")
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.e.t.Fatalf("%s %s: status %d, want %d: %s", method, path, res.StatusCode, want, data)
	}
	if res.StatusCode == 204 {
		if len(data) > 0 {
			p.e.t.Fatalf("%s %s: 204 with a body", method, path)
		}
		return nil
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/scim+json") {
		p.e.t.Fatalf("%s %s: content type %s", method, path, ct)
	}
	out := obj{}
	if err := json.Unmarshal(data, &out); err != nil {
		p.e.t.Fatalf("%s %s: %v: %s", method, path, err, data)
	}
	if want == 201 && res.Header.Get("Location") != out["meta"].(obj)["location"] {
		p.e.t.Fatalf("Location %q", res.Header.Get("Location"))
	}
	return out
}

func (p provider) find(kind, filter string) []any {
	p.e.t.Helper()
	return p.do("GET", "/"+kind+"?filter="+url.QueryEscape(filter), nil, 200)["Resources"].([]any)
}

func (p provider) patch(path string, want int, ops ...obj) obj {
	p.e.t.Helper()
	return p.do("PATCH", path, obj{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"}, "Operations": ops}, want)
}

// newProvider switches SCIM on and gives a token.
func newProvider(e *env, a *client) provider {
	e.t.Helper()
	a.must("PUT", "/scim", obj{"enabled": true, "link_existing": true}, nil, 200)
	var t scim.NewToken
	a.must("POST", "/scim/tokens", obj{"name": "Entra", "days": 365}, &t, 200)
	return provider{e, t.Token}
}

func person(name, mail string) obj {
	return obj{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}, "userName": name, "displayName": strings.SplitN(name, "@", 2)[0],
		"emails": []obj{{"value": mail, "type": "work", "primary": true}}, "active": true}
}

func TestSCIMAccess(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	u := e.client()
	u.login("anna@example.com")
	for _, r := range [][2]string{{"GET", "/scim"}, {"PUT", "/scim"}, {"POST", "/scim/tokens"}, {"DELETE", "/scim/tokens/1"}} {
		u.must(r[0], r[1], obj{}, nil, 403)
	}
	var key struct{ Token string }
	a.must("POST", "/me/apikeys", obj{"name": "x"}, &key, 201)
	var tok scim.NewToken
	a.must("POST", "/scim/tokens", obj{"name": "", "days": 0}, nil, 400)
	a.must("POST", "/scim/tokens", obj{"name": "x", "days": -1}, nil, 400)
	a.must("POST", "/scim/tokens", obj{"name": "Entra", "days": 10}, &tok, 200)
	p := provider{e, tok.Token}
	// off until an admin switches it on; then only a token of the provider counts
	p.do("GET", "/Users", nil, 403)
	a.must("PUT", "/scim", obj{"enabled": true, "link_existing": true}, nil, 200)
	p.do("GET", "/Users", nil, 200)
	provider{e, ""}.do("GET", "/Users", nil, 401)
	provider{e, ""}.do("GET", "/ServiceProviderConfig", nil, 401)
	provider{e, key.Token}.do("GET", "/Users", nil, 401)
	provider{e, tok.Token + "x"}.do("GET", "/Users", nil, 401)
	res, err := a.hc.Get(e.srv.URL + scim.Path + "/Users") // the session of an admin
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("session accepted: %d", res.StatusCode)
	}
	// and a token of the provider is no login for the app
	c := e.client()
	c.bearer = tok.Token
	c.must("GET", "/users", nil, nil, 401)

	var s scim.Settings
	a.must("GET", "/scim", nil, &s, 200)
	if !s.Enabled || !strings.HasSuffix(s.URL, "/scim/v2") || len(s.Tokens) != 1 || !s.Tokens[0].Soon || s.Tokens[0].LastUsed == nil || s.LastRequest == nil {
		t.Fatalf("settings: %+v", s)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE after::text LIKE '%' || $1 || '%'`, tok.Token); n != 0 {
		t.Fatal("token in the audit log")
	}
	e.exec(`UPDATE scim_tokens SET expires_at=now() - interval '1 second'`)
	p.do("GET", "/Users", nil, 401)
	a.must("POST", "/scim/tokens", obj{"name": "neu", "days": 0}, &tok, 200)
	p.token = tok.Token
	p.do("GET", "/Users", nil, 200)
	a.must("DELETE", fmt.Sprintf("/scim/tokens/%d", tok.ID), nil, nil, 200)
	p.do("GET", "/Users", nil, 401)
	// guessing is slowed down, also when it goes on
	for range 300 {
		req, _ := http.NewRequest("GET", e.srv.URL+scim.Path+"/Users", nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
	}
	provider{e, "si_scim_falsch"}.do("GET", "/Users", nil, 429)
}

func TestSCIMUsers(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	p := newProvider(e, a)
	var local struct{ ID int64 }
	a.must("POST", "/users", obj{"email": "lokal@example.com", "name": "Lokal"}, &local, 200)

	// the test of the connection at Microsoft Entra ID: somebody who does not exist
	if l := p.find("Users", `userName eq "nobody@example.com"`); len(l) != 0 {
		t.Fatalf("found: %v", l)
	}
	body := person("anna@example.com", "Anna.Berger@Example.com")
	body["externalId"] = "ext-1"
	body["name"] = obj{"givenName": "Anna", "familyName": "Berger"}
	body["title"] = "not kept"
	body["urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"] = obj{"department": "IT"}
	anna := p.do("POST", "/Users", body, 201)
	id := anna["id"].(string)
	if anna["active"] != true || anna["externalId"] != "ext-1" || anna["name"].(obj)["familyName"] != "Berger" || anna["title"] != nil ||
		anna["emails"].([]any)[0].(obj)["value"] != "anna.berger@example.com" {
		t.Fatalf("created: %v", anna)
	}
	if e := p.do("POST", "/Users", body, 409); e["scimType"] != "uniqueness" || e["status"] != "409" {
		t.Fatalf("twice: %v", e)
	}
	other := person("ANNA@example.com", "x@example.com") // user names have no case
	p.do("POST", "/Users", other, 409)
	p.do("POST", "/Users", person("andere", "anna.berger@example.com"), 409)
	// accounts of the administration are not shown and cannot be reached
	if n := p.do("GET", "/Users", nil, 200)["totalResults"]; n != 1.0 {
		t.Fatalf("shown: %v", n)
	}

	// bodies that cannot be used
	for _, b := range []any{"{", "[]", `{} {}`, obj{}, obj{"userName": "ohne-adresse"}, obj{"userName": 5}, obj{"userName": "a@example.com", "active": "vielleicht"},
		obj{"userName": "a\nb@example.com"}, obj{"userName": "a", "emails": []obj{{"value": "keine"}}}, `{"userName":"a@example.com","displayName":"\u0000"}`} {
		p.do("POST", "/Users", b, 400)
	}

	for _, f := range []string{`userName eq "Anna@Example.com"`, `USERNAME EQ "anna@example.com"`, `externalId eq "ext-1"`, `emails[type eq "work"].value eq "anna.berger@example.com"`,
		`emails[type eq "work" and value co "berger"]`, `emails.value sw "anna"`, `urn:ietf:params:scim:schemas:core:2.0:User:userName ew ".com"`, `active eq true and not (userName co "bert")`,
		`(name.familyName eq "x" or name.givenName pr) and displayName ne "x"`, `id eq "` + id + `"`, `meta.lastModified gt "2020-01-01T00:00:00Z"`, `emails[primary eq true]`,
		`meta.created eq "` + anna["meta"].(obj)["created"].(string) + `"`} {
		if l := p.find("Users", f); len(l) != 1 {
			t.Errorf("filter %s: %v", f, l)
		}
	}
	for _, f := range []string{`externalId eq "EXT-1"`, `active eq false`, `userName eq "x" or userName eq "' OR 1=1 --"`, `displayName eq null`, `groups pr`} {
		if l := p.find("Users", f); len(l) != 0 {
			t.Errorf("filter %s: %v", f, l)
		}
	}
	for _, f := range []string{`userName`, `userName eq`, `userName eq "a`, `userName eq "a" x`, `(userName eq "a"`, `password eq "x"`, `active gt true`, `userName eq 5`, `emails[type eq "work"`,
		`meta.created gt "gestern"`, strings.Repeat("(", 50) + `userName pr` + strings.Repeat(")", 50), `userName eq "\u0000"`} {
		if e := p.do("GET", "/Users?filter="+url.QueryEscape(f), nil, 400); e["scimType"] != "invalidFilter" {
			t.Errorf("filter %s: %v", f, e)
		}
	}

	// changes as Microsoft Entra ID, Okta and the standard write them
	u := e.client()
	u.login("anna.berger@example.com")
	u.must("GET", "/me/passkeys", nil, nil, 200)
	x := p.patch("/Users/"+id, 200, obj{"op": "Replace", "path": `emails[type eq "work"].value`, "value": "anna@example.com"}, obj{"op": "Add", "path": "name.familyName", "value": "Huber"},
		obj{"op": "Add", "path": `phoneNumbers[type eq "work"].value`, "value": "1"}, obj{"op": "add", "path": "emails", "value": []obj{{"type": "home", "value": "privat@example.com"}}},
		obj{"op": "Replace", "path": "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department", "value": "HR"})
	if x["emails"].([]any)[0].(obj)["value"] != "anna@example.com" || x["name"].(obj)["familyName"] != "Huber" || x["name"].(obj)["givenName"] != "Anna" {
		t.Fatalf("patched: %v", x)
	}
	x = p.patch("/Users/"+id, 200, obj{"op": "replace", "value": obj{"id": id, "displayName": "Anna Huber", `emails[type eq "work"].value`: "huber@example.com", "name.givenName": "Anna"}})
	if x["displayName"] != "Anna Huber" || e.count(`SELECT count(*) FROM users WHERE email='huber@example.com' AND name='Anna Huber' AND username='anna@example.com'`) != 1 {
		t.Fatalf("patched without path: %v", x)
	}
	p.patch("/Users/"+id, 200, obj{"op": "remove", "path": "displayName"})
	p.patch("/Users/"+id, 409, obj{"op": "replace", "path": "emails", "value": []obj{{"value": "lokal@example.com"}}})
	for _, o := range []obj{{"op": "drop", "path": "active"}, {"op": "remove"}, {"op": "remove", "path": "userName"}, {"op": "replace", "path": "id", "value": "1"}, {"op": "replace", "path": "active", "value": "x"},
		{"op": "replace", "path": "emails[", "value": "x"}, {"op": "replace", "value": "x"}} {
		p.patch("/Users/"+id, 400, o)
	}
	p.do("PATCH", "/Users/"+id, obj{}, 400)

	// disabled: logged out at once; enabled again
	p.patch("/Users/"+id, 200, obj{"op": "Replace", "path": "active", "value": "False"})
	u.must("GET", "/me/passkeys", nil, nil, 401)
	if x := p.do("GET", "/Users/"+id, nil, 200); x["active"] != false {
		t.Fatalf("disabled: %v", x)
	}
	if x := p.patch("/Users/"+id, 200, obj{"op": "replace", "value": obj{"active": true}}); x["active"] != true {
		t.Fatalf("enabled: %v", x)
	}
	u.must("GET", "/me/passkeys", nil, nil, 401) // the old login does not come back
	// what an admin has disabled stays disabled, also after the provider disabled it before
	uid := e.count(`SELECT user_id::int FROM scim_users`)
	path := fmt.Sprintf("/users/%d", uid)
	p.patch("/Users/"+id, 200, obj{"op": "replace", "path": "active", "value": false})
	a.must("PUT", path, obj{"name": "Anna", "disabled": false}, nil, 200)
	a.must("PUT", path, obj{"name": "Anna", "disabled": true}, nil, 200)
	if x := p.patch("/Users/"+id, 200, obj{"op": "replace", "path": "active", "value": true}); x["active"] != false {
		t.Fatalf("the provider took back the lock of an admin: %v", x)
	}
	p.patch("/Users/"+id, 200, obj{"op": "replace", "path": "active", "value": false}, obj{"op": "replace", "path": "active", "value": true})
	a.must("PUT", path, obj{"name": "Anna", "disabled": false}, nil, 200)

	// PUT replaces everything; a missing active changes nothing
	x = p.do("PUT", "/Users/"+id, obj{"userName": "anna.h", "emails": []obj{{"value": "h2@example.com", "type": "home"}, {"value": "h1@example.com", "type": "work"}}, "name": obj{"formatted": "A. Huber"}}, 200)
	if x["externalId"] != nil || x["active"] != true || x["emails"].([]any)[0].(obj)["value"] != "h1@example.com" ||
		e.count(`SELECT count(*) FROM users WHERE id=$1 AND name='A. Huber' AND username='anna.h'`, uid) != 1 {
		t.Fatalf("put: %v", x)
	}

	// an account of the administration with the same address is linked, if admins want that
	a.must("PUT", "/scim", obj{"enabled": true, "link_existing": false}, nil, 200)
	p.do("POST", "/Users", person("lokal", "lokal@example.com"), 409)
	a.must("PUT", "/scim", obj{"enabled": true, "link_existing": true}, nil, 200)
	p.do("POST", "/Users", person("lokal", "lokal@example.com"), 201)
	if e.count(`SELECT count(*) FROM scim_users WHERE user_id=$1`, local.ID) != 1 {
		t.Fatal("not linked")
	}

	// removed: gone for the provider, the account is locked and stays; back again: the same account
	p.do("DELETE", "/Users/"+id, nil, 204)
	p.do("DELETE", "/Users/"+id, nil, 404)
	p.do("GET", "/Users/"+id, nil, 404)
	p.patch("/Users/"+id, 404, obj{"op": "replace", "path": "active", "value": true})
	if e.count(`SELECT count(*) FROM users WHERE id=$1 AND disabled_at IS NOT NULL AND email='h1@example.com'`, uid) != 1 {
		t.Fatal("account not locked")
	}
	back := p.do("POST", "/Users", person("anna.h", "h1@example.com"), 201)
	if back["id"] == id || back["active"] != true || e.count(`SELECT count(*) FROM scim_users WHERE user_id=$1 AND deleted_at IS NULL`, uid) != 1 {
		t.Fatalf("back: %v", back)
	}

	// pages and chosen attributes
	for i := range 5 {
		p.do("POST", "/Users", obj{"userName": fmt.Sprintf("p%d@example.com", i)}, 201)
	}
	seen := map[any]bool{}
	for start := 1; start <= 7; start += 3 {
		l := p.do("GET", fmt.Sprintf("/Users?startIndex=%d&count=3", start), nil, 200)
		if l["totalResults"] != 7.0 || l["startIndex"] != float64(start) || int(l["itemsPerPage"].(float64)) != len(l["Resources"].([]any)) {
			t.Fatalf("page: %v", l)
		}
		for _, r := range l["Resources"].([]any) {
			seen[r.(obj)["id"]] = true
		}
	}
	if len(seen) != 7 || len(p.do("GET", "/Users?count=0", nil, 200)["Resources"].([]any)) != 0 {
		t.Fatalf("pages: %d", len(seen))
	}
	p.do("GET", "/Users?count=x", nil, 400)
	x = p.do("GET", "/Users/"+back["id"].(string)+"?attributes=userName,emails.value", nil, 200)
	if len(x) != 4 || len(x["emails"].([]any)[0].(obj)) != 1 {
		t.Fatalf("attributes: %v", x)
	}
	// without emails the user name is the address and stays it
	p.do("PUT", "/Users/"+p.find("Users", `userName eq "p0@example.com"`)[0].(obj)["id"].(string), obj{"userName": "q0@example.com"}, 200)
	if e.count(`SELECT count(*) FROM users WHERE email='q0@example.com'`) != 1 {
		t.Fatal("address does not follow the user name")
	}

	// the last administrator cannot be locked out
	admin := p.do("POST", "/Users", person("admin", "admin@example.com"), 201)["id"].(string)
	p.patch("/Users/"+admin, 403, obj{"op": "replace", "path": "active", "value": false})
	p.do("DELETE", "/Users/"+admin, nil, 403)
	a.must("GET", "/users", nil, nil, 200)

	// own data and deleting the own account
	var mine struct{ SCIM []obj }
	u2 := e.client()
	u2.login("h1@example.com")
	u2.must("GET", "/me/export", nil, &mine, 200)
	if len(mine.SCIM) != 1 || mine.SCIM[0]["user_name"] != "anna.h" {
		t.Fatalf("own data: %+v", mine)
	}
	u2.must("DELETE", "/me", obj{"confirm": "h1@example.com"}, nil, 200)
	p.do("GET", "/Users/"+back["id"].(string), nil, 404)
}

func TestSCIMGroups(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	p := newProvider(e, a)
	id := func(o obj) string { return o["id"].(string) }
	anna, bert := id(p.do("POST", "/Users", person("anna", "anna@example.com"), 201)), id(p.do("POST", "/Users", person("bert", "bert@example.com"), 201))
	a.must("POST", "/groups", obj{"name": "Admins"}, nil, 200)
	// a group of the administration is never taken over: it may have rights
	p.do("POST", "/Groups", obj{"displayName": "admins", "members": []obj{{"value": anna}}}, 409)
	p.do("POST", "/Groups", obj{"displayName": ""}, 400)
	p.do("POST", "/Groups", obj{"displayName": "X", "members": []obj{{"value": "unbekannt"}}}, 400)
	p.do("POST", "/Groups", obj{"displayName": "X", "members": []obj{{"value": anna, "type": "Group"}}}, 400)
	g := p.do("POST", "/Groups", obj{"displayName": "Technik", "externalId": "g-1", "members": []obj{{"value": anna}, {"value": anna}}}, 201)
	path := "/Groups/" + id(g)
	members := func() []string {
		t.Helper()
		out := []string{}
		for _, m := range p.do("GET", path, nil, 200)["members"].([]any) {
			out = append(out, m.(obj)["value"].(string))
		}
		return out
	}
	is := func(want ...string) {
		t.Helper()
		if got := members(); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("members %v, want %v", got, want)
		}
	}
	is(anna)
	p.patch(path, 204, obj{"op": "Add", "path": "members", "value": []obj{{"value": bert}}}, obj{"op": "Remove", "path": "members", "value": []obj{{"value": anna}}})
	is(bert)
	p.patch(path, 204, obj{"op": "add", "value": obj{"members": []obj{{"value": anna}}}})
	is(anna, bert)
	p.patch(path, 204, obj{"op": "remove", "path": `members[value eq "` + bert + `"]`}, obj{"op": "remove", "path": `members[value eq "unbekannt"]`})
	is(anna)
	p.patch(path, 204, obj{"op": "replace", "path": "members", "value": []obj{{"value": bert}}}, obj{"op": "replace", "value": obj{"id": id(g), "displayName": "Technik 2"}})
	is(bert)
	p.patch(path, 400, obj{"op": "add", "path": "members", "value": []obj{{"value": anna}}}, obj{"op": "add", "path": "members", "value": []obj{{"value": "unbekannt"}}})
	is(bert) // all or nothing
	p.patch(path, 409, obj{"op": "replace", "path": "displayName", "value": "Admins"})
	p.patch(path, 400, obj{"op": "remove", "path": "displayName"})
	p.patch(path, 400, obj{"op": "replace", "path": `members[value eq "` + bert + `"].display`, "value": "x"})
	for f, n := range map[string]int{`displayName eq "technik 2"`: 1, `externalId eq "g-1"`: 1, `members.value eq "` + bert + `"`: 1, `members[value eq "` + anna + `"]`: 0, `displayName eq "Admins"`: 0} {
		if l := p.find("Groups", f); len(l) != n {
			t.Errorf("filter %s: %v", f, l)
		}
	}
	if x := p.do("GET", path+"?excludedAttributes=members", nil, 200); x["members"] != nil || x["displayName"] != "Technik 2" {
		t.Fatalf("without members: %v", x)
	}
	if x := p.do("GET", "/Users/"+bert, nil, 200); len(x["groups"].([]any)) != 1 || len(p.find("Users", `groups.value eq "`+id(g)+`"`)) != 1 {
		t.Fatalf("groups of a person: %v", x)
	}

	// in the administration: name and members are read only, roles are given there
	var groups []auth.Group
	var gid int64
	a.must("GET", "/groups", nil, &groups, 200)
	for _, x := range groups {
		if x.Name == "Technik 2" && x.Synced && x.Source == "scim" && x.Members == 1 {
			gid = x.ID
		}
	}
	if gid == 0 {
		t.Fatalf("groups: %+v", groups)
	}
	at := fmt.Sprintf("/groups/%d", gid)
	a.must("PUT", at, obj{"name": "Anders"}, nil, 409)
	a.must("DELETE", at, nil, nil, 409)
	role := e.count(`SELECT id::int FROM roles WHERE builtin='admin'`)
	a.must("PUT", at, obj{"name": "Technik 2", "roles": []int{role}}, nil, 200)

	// the last administration through a group of the provider
	e.exec(`DELETE FROM role_members WHERE user_id IS NOT NULL`)
	p.patch(path, 403, obj{"op": "remove", "path": "members"})
	p.do("DELETE", path, nil, 403)
	p.do("DELETE", "/Users/"+bert, nil, 403)
	is(bert)
	if _, err := e.auth.Bootstrap(context.Background(), "admin@example.com", ""); err != nil {
		t.Fatal(err)
	}

	// removed: without members and an ordinary group; back again: with its roles
	p.do("DELETE", path, nil, 204)
	p.do("GET", path, nil, 404)
	if e.count(`SELECT count(*) FROM user_groups WHERE group_id=$1`, gid) != 0 || e.count(`SELECT count(*) FROM role_members WHERE group_id=$1`, gid) != 1 {
		t.Fatal("removed group")
	}
	g = p.do("POST", "/Groups", obj{"displayName": "Technik 2", "members": []obj{{"value": anna}}}, 201)
	if "/Groups/"+id(g) == path || e.count(`SELECT count(*) FROM user_groups WHERE group_id=$1`, gid) != 1 {
		t.Fatalf("back: %v", g)
	}
	path = "/Groups/" + id(g)
	p.do("PUT", path, obj{"displayName": "Technik 3"}, 200)
	is()
	p.do("PUT", path, obj{"displayName": "Technik 3", "members": []obj{{"value": anna}, {"value": bert}}}, 200)
	// somebody the provider removes leaves its groups
	p.do("DELETE", "/Users/"+anna, nil, 204)
	is(bert)
	// switched off: ordinary groups
	a.must("PUT", "/scim", obj{"enabled": false, "link_existing": true}, nil, 200)
	a.must("PUT", at, obj{"name": "Eigene"}, nil, 200)
	a.must("DELETE", at, nil, nil, 200)
}

func TestSCIMDiscovery(t *testing.T) {
	e := newEnv(t)
	p := newProvider(e, e.admin())
	c := p.do("GET", "/ServiceProviderConfig", nil, 200)
	if c["patch"].(obj)["supported"] != true || c["bulk"].(obj)["supported"] != false {
		t.Fatalf("config: %v", c)
	}
	if l := p.do("GET", "/ResourceTypes", nil, 200); l["totalResults"] != 2.0 {
		t.Fatalf("types: %v", l)
	}
	p.do("GET", "/ResourceTypes/User", nil, 200)
	p.do("GET", "/Schemas/urn:ietf:params:scim:schemas:core:2.0:Group", nil, 200)
	// the schema names exactly what a person has
	var names []string
	for _, a := range p.do("GET", "/Schemas/urn:ietf:params:scim:schemas:core:2.0:User", nil, 200)["attributes"].([]any) {
		names = append(names, a.(obj)["name"].(string))
	}
	body := person("anna", "anna@example.com")
	body["externalId"], body["name"] = "1", obj{"givenName": "Anna"}
	u := p.do("POST", "/Users", body, 201)
	for _, n := range names {
		if _, ok := u[n]; !ok {
			t.Errorf("the schema names %s, a person does not have it", n)
		}
	}
	if len(u) != len(names)+3 { // schemas, id, meta
		t.Errorf("person %v, schema %v", u, names)
	}
	p.do("GET", "/Nix", nil, 404)
	p.do("GET", "/Me", nil, 501)
	p.do("POST", "/Bulk", obj{}, 501)
	p.do("DELETE", "/Users", nil, 405)
	p.do("POST", "/Schemas", obj{}, 405)
}

// TestSCIMAndDirectory: a person whom both syncs know is only active when neither has locked them.
func TestSCIMAndDirectory(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	p := newProvider(e, a)
	a.must("GET", "/directory", nil, nil, 200)
	e.exec(`UPDATE directory_settings SET enabled=true, url='ldaps://ldap.example.com', base_dn='dc=example,dc=com', disable_missing=true, max_disable_percent=100`)
	entry := []directory.Entry{{Subject: "1", Email: "anna@example.com", Name: "Anna"}}
	run := func(off ...string) {
		t.Helper()
		e.dir.set(entry, off...)
		var r directory.Report
		a.must("POST", "/directory/run", obj{}, &r, 200)
		if r.Status != "ok" {
			t.Fatalf("run: %+v", r)
		}
	}
	run()
	id := p.do("POST", "/Users", person("anna", "anna@example.com"), 201)["id"].(string)
	active := func(want bool) {
		t.Helper()
		if got := p.do("GET", "/Users/"+id, nil, 200)["active"]; got != want {
			t.Fatalf("active %v, want %v", got, want)
		}
	}
	set := func(on bool) { p.patch("/Users/"+id, 200, obj{"op": "replace", "path": "active", "value": on}) }
	run("1")
	active(false)
	set(true) // only the directory may take back its lock
	active(false)
	set(false) // both
	run()
	active(false)
	set(true)
	active(true)
	run("1")
	set(false)
	set(true)
	active(false)
	run()
	active(true)
}

// TestSCIMAndDirectoryAtOnce: the provider and the directory change the same
// account at the same moment. The second one waits and then sees what the first decided.
func TestSCIMAndDirectoryAtOnce(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	p := newProvider(e, a)
	a.must("GET", "/directory", nil, nil, 200)
	e.exec(`UPDATE directory_settings SET enabled=true, url='ldaps://ldap.example.com', base_dn='dc=example,dc=com', disable_missing=true, max_disable_percent=100`)
	entry := []directory.Entry{{Subject: "1", Email: "anna@example.com", Name: "Anna"}, {Subject: "2", Email: "bert@example.com", Name: "Bert"}}
	run := func(want string, off ...string) {
		t.Helper()
		e.dir.set(entry, off...)
		var r directory.Report
		a.must("POST", "/directory/run", obj{}, &r, 200)
		if r.Status != want {
			t.Fatalf("want %s: %+v", want, r)
		}
	}
	run("ok")
	id := p.do("POST", "/Users", person("anna", "anna@example.com"), 201)["id"].(string)
	const who = `(SELECT id FROM users WHERE email='anna@example.com')`
	// state sets who has locked the account
	state := func(ldap, scim bool) {
		e.exec(`UPDATE user_identities SET sync_disabled=$1 WHERE user_id=`+who, ldap)
		e.exec(`UPDATE scim_users SET sync_disabled=$1 WHERE user_id=`+who, scim)
		e.exec(`UPDATE users SET disabled_at=CASE WHEN $1 THEN now() END WHERE id=`+who, ldap || scim)
	}
	// during runs do while other changes to the account are not committed yet
	during := func(do func(), other ...string) {
		t.Helper()
		tx, err := e.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(t.Context())
		for _, q := range append([]string{`SELECT 1 FROM users WHERE id=` + who + ` FOR NO KEY UPDATE`}, other...) {
			if _, err := tx.Exec(t.Context(), q); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan struct{})
		go func() { defer close(done); do() }()
		for waiting := false; !waiting; {
			select {
			case <-done:
				t.Fatal("it did not wait for the other change")
			case <-time.After(10 * time.Millisecond):
				waiting = e.count(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'`) > 0
			}
		}
		// whoever waits for the account must not hold what comes after it already (deadlock)
		for _, table := range []string{"scim_users", "user_identities"} {
			if _, err := tx.Exec(t.Context(), `SELECT 1 FROM `+table+` WHERE user_id=`+who+` FOR UPDATE`); err != nil {
				t.Fatal(table, err)
			}
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		<-done
	}
	locked := func(want bool) {
		t.Helper()
		if got := e.count(`SELECT count(*) FROM users WHERE disabled_at IS NOT NULL AND id=`+who) == 1; got != want {
			t.Fatalf("locked %v, want %v", got, want)
		}
	}
	scimFree := `UPDATE scim_users SET sync_disabled=false WHERE user_id=` + who
	ldapFree := `UPDATE user_identities SET sync_disabled=false WHERE user_id=` + who
	enable := `UPDATE users SET disabled_at=NULL WHERE id=` + who

	state(false, true) // the provider enables, the directory disables
	during(func() { run("ok", "1") }, scimFree, enable)
	locked(true)
	run("ok")
	locked(false)

	state(true, true) // both take back their lock
	during(func() { run("ok") }, scimFree)
	locked(false)

	state(true, false) // the directory enables, the provider removes the person
	during(func() { p.do("DELETE", "/Users/"+id, nil, 204) }, ldapFree, enable)
	locked(true)

	// the provider brings the person back, then changes the name
	during(func() { id = p.do("POST", "/Users", person("anna", "anna@example.com"), 201)["id"].(string) })
	locked(false)
	during(func() { p.patch("/Users/"+id, 200, obj{"op": "replace", "path": "displayName", "value": "Anna B."}) })

	entry[0].Name = "Anna B." // otherwise the new name makes it wait already
	// the directory links a further entry while the provider changes the address
	entry = append(entry, directory.Entry{Subject: "3", Email: "anna@example.com", Name: "Anna B."})
	during(func() { run("ok") }, `UPDATE users SET email='anna@example.com' WHERE id=`+who)
	entry = entry[:2]

	e.exec(`UPDATE directory_settings SET max_disable_percent=10`)
	state(false, true) // the account counts for the limit once it is active again
	during(func() { run("refused", "1") }, scimFree, enable)
	locked(false)
}
