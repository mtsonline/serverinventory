package server_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/warn"
)

// checked writes down the result of a check, as the collector does.
func (e *env) checked(id int64, state string, system, updates map[string]any) {
	e.t.Helper()
	for module, data := range map[string]map[string]any{"system": system, "updates": updates} {
		if data == nil {
			continue
		}
		b, err := json.Marshal(data)
		if err != nil {
			e.t.Fatal(err)
		}
		e.exec(`INSERT INTO host_results (host_id, module, data) VALUES ($1,$2,$3) ON CONFLICT (host_id, module) DO UPDATE SET data=$3, checked_at=now()`, id, module, b)
	}
	e.exec(`UPDATE host_checks SET state=$2, finished_at=clock_timestamp(), failures=CASE WHEN $2 IN ('ok','partial') THEN 0 ELSE failures+1 END WHERE host_id=$1`, id, state)
}

func (e *env) judge() {
	e.t.Helper()
	for {
		n, err := (&warn.Service{Pool: e.pool}).JudgeDue(e.t.Context())
		if err != nil {
			e.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// warnings as "host rule subject level", most urgent first.
func (c *client) warnings(query string) string {
	c.e.t.Helper()
	var p warn.Page
	c.must("GET", "/warnings"+query, nil, &p, 200)
	out := []string{}
	for _, w := range p.Warnings {
		out = append(out, strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %d", w.HostName, w.Rule, w.Subject, w.Level)), " "))
	}
	return strings.Join(out, ", ")
}

func fine() (system, updates map[string]any) {
	return map[string]any{"clock_offset": 0, "filesystems": []any{map[string]any{"mount": "/", "type": "ext4", "used": 10, "free": 90}}},
		map[string]any{"updates": 0, "security": 0, "security_known": "yes", "reboot": "no", "packages": []any{}, "lists_at": time.Now().Unix()}
}

func TestWarnings(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]any{"name": "Büro", "cidr": "10.1.0.0/16"})
	web := a.add("/hosts", host("web", "10.1.0.1"))
	db := a.add("/hosts", host("db", "10.2.0.1"))
	level := func(id int64) string {
		h := a.host(id)
		return fmt.Sprintf("%d %v", *h.Level, h.Unknown)
	}
	e.judge()
	if level(web) != "0 [new]" || a.warnings("") != "" {
		t.Fatalf("new: %s, %s", level(web), a.warnings(""))
	}
	system, updates := fine()
	e.checked(web, "ok", system, updates)
	e.checked(db, "ok", system, updates)
	e.judge()
	if level(web) != "0 []" || a.names("?level=ok") != "db web" {
		t.Fatalf("in order: %s, %s", level(web), a.names("?level=ok"))
	}
	// an outdated host raises exactly one message for each thing that is wrong, however often it is checked
	updates["updates"], updates["security"] = 1, 1
	updates["packages"] = []any{map[string]any{"name": "openssl", "kind": "security"}}
	for range 3 {
		e.checked(web, "ok", system, updates)
		e.judge()
	}
	if got := a.warnings(""); got != "web updates 1, web security 1" && got != "web security 1, web updates 1" {
		t.Fatal(got)
	}
	if n := e.count(`SELECT count(*)::int FROM warning_events`); n != 2 {
		t.Fatalf("%d events", n)
	}
	system["filesystems"] = []any{map[string]any{"mount": "/", "type": "ext4", "used": 96, "free": 4}}
	e.checked(db, "ok", system, nil)
	e.judge()
	if a.warnings("?level=3") != "db disk / 3" || a.names("?level=critical") != "db" || a.names("?level=warning&sort=-level") != "db web" {
		t.Fatalf("%s; %s", a.warnings("?level=3"), a.names("?level=warning&sort=-level"))
	}
	var sum warn.Summary
	a.must("GET", "/warnings/summary", nil, &sum, 200)
	if sum.New != 3 || sum.Hosts.Critical != 1 || sum.Hosts.Soft != 1 || sum.Hosts.OK != 0 {
		t.Fatalf("%+v", sum)
	}

	// who may see and handle only one network
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "warnings.view")
	if strings.Contains(b.warnings(""), "db") || b.warnings("?rule=security") != "web security 1" || b.warnings(fmt.Sprintf("?host=%d", db)) != "" {
		t.Fatal(b.warnings(""))
	}
	b.must("GET", "/warnings/summary", nil, &sum, 200)
	if sum.New != 2 || sum.Hosts.Critical != 0 || sum.Hosts.Soft != 1 {
		t.Fatalf("%+v", sum)
	}
	id := func(rule string) int64 {
		return int64(e.count(`SELECT id::int FROM warnings WHERE rule=$1 AND resolved_at IS NULL`, rule))
	}
	b.must("POST", "/warnings/handle", map[string]any{"ids": []int64{id("security")}, "action": "ack"}, nil, 403)
	b.must("GET", fmt.Sprintf("/warnings/%d/events", id("disk")), nil, nil, 404)
	b.must("GET", fmt.Sprintf("/hosts/%d/health", db), nil, nil, 404)
	c := e.member(a, "cleo@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "warnings.view", "warnings.handle", "warnings.rules")
	c.must("POST", "/warnings/handle", map[string]any{"ids": []int64{id("security"), id("disk")}, "action": "ack"}, nil, 409)
	c.must("POST", "/warnings/handle", map[string]any{"ids": []int64{id("security")}, "action": "ack", "note": "am Montag"}, nil, 200)
	if a.warnings("?state=acked") != "web security 1" || a.warnings("?state=new&rule=security") != "" {
		t.Fatal(a.warnings("?state=acked"))
	}
	// somebody who sees hosts but no warnings
	d := e.member(a, "dan@example.com", fmt.Sprintf("/hosts/%d", web), "inventory.view")
	d.must("GET", "/warnings", nil, nil, 403)
	if h := d.host(web); h.Level != nil || len(h.Unknown) != 0 {
		t.Fatalf("%+v", h)
	}
	if d.names("?level=soft") != "" {
		t.Fatal("the filter tells the level")
	}

	// who sees all hosts sees the warnings only where the right for them covers the host
	e.allHosts(a, "cleo@example.com")
	if h := c.host(db); h.Level != nil || c.names("?level=critical") != "" || strings.Contains(c.warnings(""), "db") || !strings.Contains(c.warnings(""), "web") {
		t.Fatalf("%+v, %s, %s", h, c.names("?level=critical"), c.warnings(""))
	}
	a.must("PUT", fmt.Sprintf("/users/%d", e.count(`SELECT id::int FROM users WHERE email='cleo@example.com'`)), map[string]any{"name": "Cleo", "roles": []int64{}}, nil, 200)

	// a mute needs a reason, takes the color away and ends by itself
	disk := []int64{id("disk")}
	a.must("POST", "/warnings/handle", map[string]any{"ids": disk, "action": "mute"}, nil, 400)
	a.must("POST", "/warnings/handle", map[string]any{"ids": disk, "action": "mute", "note": "x", "until": "2020-01-01T00:00:00Z"}, nil, 400)
	a.must("POST", "/warnings/handle", map[string]any{"ids": disk, "action": "mute", "note": "neue Platte bestellt", "until": time.Now().Add(time.Hour)}, nil, 200)
	e.judge()
	if a.warnings("?state=muted") != "db disk / 3" || strings.Contains(a.warnings(""), "db") || level(db) != "0 []" {
		t.Fatalf("muted: %s; %s", a.warnings(""), level(db))
	}
	e.exec(`UPDATE warnings SET muted_until=now() - interval '1 second' WHERE muted_until IS NOT NULL`)
	for range 2 {
		e.exec(`UPDATE host_health SET due_at=now()`)
		e.judge()
	}
	if level(db) != "3 []" || e.count(`SELECT count(*)::int FROM warning_events WHERE kind='unmuted'`) != 1 {
		t.Fatalf("the mute is over: %s", level(db))
	}
	a.must("POST", "/warnings/handle", map[string]any{"ids": disk, "action": "mute", "note": "x"}, nil, 200) // without an end
	e.judge()
	if level(db) != "0 []" {
		t.Fatal(level(db))
	}

	// thresholds: the exact place wins
	hosts := func(id int64) string { return fmt.Sprintf("/hosts/%d/warning-rules/security", id) }
	c.must("PUT", hosts(db), map[string]any{"enabled": false}, nil, 404)
	c.must("PUT", "/warning-rules/security", map[string]any{"enabled": false}, nil, 403)
	a.must("PUT", hosts(web), map[string]any{"enabled": true, "soft": 5, "hard": 3}, nil, 400)
	a.must("PUT", hosts(web), map[string]any{"enabled": true}, nil, 400)
	a.must("PUT", "/warning-rules/nothing", map[string]any{"enabled": false}, nil, 404)
	c.must("PUT", fmt.Sprintf("/networks/%d/warning-rules/security", net), map[string]any{"enabled": true, "critical": 0}, nil, 200)
	e.judge()
	if got := a.warnings("?rule=security"); got != "web security 3" || a.warnings("?state=acked") != "" { // higher: acknowledged no longer counts
		t.Fatal(got, a.warnings("?state=acked"))
	}
	a.must("PUT", hosts(web), map[string]any{"enabled": false}, nil, 200)
	e.judge()
	if got := a.warnings("?rule=security"); got != "" || a.warnings("?state=resolved") != "web security 3" {
		t.Fatal(got)
	}
	var set []warn.Setting
	c.must("GET", fmt.Sprintf("/hosts/%d/warning-rules", web), nil, &set, 200)
	if set[0].ID != "security" || !set[0].Own || set[0].Enabled || set[1].From != "default" {
		t.Fatalf("%+v", set[:2])
	}
	a.must("DELETE", hosts(web), nil, nil, 200)
	e.judge()
	c.must("GET", fmt.Sprintf("/hosts/%d/warning-rules", web), nil, &set, 200)
	if a.warnings("?rule=security") != "web security 3" || set[0].Own || set[0].From != "area" {
		t.Fatalf("%s %+v", a.warnings("?rule=security"), set[0])
	}

	// installed: all clear, once
	_, updates = fine()
	for range 2 {
		e.checked(web, "ok", nil, updates)
		e.judge()
	}
	if got := a.warnings(fmt.Sprintf("?host=%d", web)); got != "" || level(web) != "0 []" {
		t.Fatal(got, level(web))
	}
	if n := e.count(`SELECT count(*)::int FROM warning_events v JOIN warnings w ON w.id=v.warning_id WHERE v.kind='resolved' AND w.rule='updates'`); n != 1 {
		t.Fatalf("%d times all clear", n)
	}
	// what cannot be reached is never in order
	e.checked(web, "unreachable", nil, nil)
	e.judge()
	if level(web) != "0 [check]" || a.names("?level=ok") != "db" || a.names("?level=unknown") != "web" {
		t.Fatal(level(web))
	}
	a.must("GET", "/warnings?state=x", nil, nil, 400)
	a.must("GET", "/hosts?level=x", nil, nil, 400)
}
