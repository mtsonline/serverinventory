// Package plugin is the registry: every plugin brings a manifest
// (plugin.json, checked against manifest.schema.json) and registers what it
// adds. Nothing that is not declared in a manifest is accepted.
package plugin

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed manifest.schema.json
var schemaJSON []byte

type Text struct {
	De string `json:"de"`
	En string `json:"en"`
}

type Permission struct {
	Key     string `json:"key"`
	Label   Text   `json:"label"`
	Default bool   `json:"default,omitempty"`
	Scoped  bool   `json:"scoped,omitempty"` // can also be given for one network, list or host only
}

type Manifest struct {
	ID          string       `json:"id"`
	Name        Text         `json:"name"`
	Version     string       `json:"version"`
	Kinds       []string     `json:"kinds"`
	Permissions []Permission `json:"permissions,omitempty"`
}

// Plugin is one registered plugin.
type Plugin struct {
	Manifest   Manifest
	Migrations fs.FS // optional: own tables
}

var (
	mu       sync.RWMutex
	plugins  = map[string]*Plugin{}
	perms    = map[string]Permission{}
	compiled *jsonschema.Schema
)

func schema() *jsonschema.Schema {
	if compiled == nil {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
		if err != nil {
			panic(err)
		}
		c := jsonschema.NewCompiler()
		if err := c.AddResource("manifest.schema.json", doc); err != nil {
			panic(err)
		}
		compiled = c.MustCompile("manifest.schema.json")
	}
	return compiled
}

// Parse checks a manifest against the schema and the registry rules.
func Parse(raw []byte) (Manifest, error) {
	var m Manifest
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return m, err
	}
	if err := schema().Validate(doc); err != nil {
		return m, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, err
	}
	seen := map[string]bool{}
	for _, p := range m.Permissions {
		if !strings.HasPrefix(p.Key, m.ID+".") {
			return m, fmt.Errorf("permission %s must start with %q", p.Key, m.ID+".")
		}
		if seen[p.Key] {
			return m, fmt.Errorf("permission %s declared twice", p.Key)
		}
		seen[p.Key] = true
	}
	return m, nil
}

// Register adds a plugin; it panics on an invalid manifest, so a broken
// plugin stops the program at start (and fails the tests), never later.
func Register(raw []byte, migrations fs.FS) {
	m, err := Parse(raw)
	if err != nil {
		panic(fmt.Sprintf("plugin manifest: %v", err))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := plugins[m.ID]; dup {
		panic("plugin registered twice: " + m.ID)
	}
	for _, p := range m.Permissions {
		perms[p.Key] = p
	}
	plugins[m.ID] = &Plugin{Manifest: m, Migrations: migrations}
}

// PermissionDef returns a declared permission.
func PermissionDef(key string) (Permission, bool) {
	mu.RLock()
	defer mu.RUnlock()
	p, ok := perms[key]
	return p, ok
}

// Permissions lists all declared permissions, sorted by key.
func Permissions() []Permission {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Permission, 0, len(perms))
	for _, p := range perms {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// All lists all registered plugins, sorted by id.
func All() []*Plugin {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]*Plugin, 0, len(plugins))
	for _, p := range plugins {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}
