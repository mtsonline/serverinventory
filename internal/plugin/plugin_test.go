package plugin_test

import (
	"testing"

	"github.com/mtsonline/serverinventory/internal/auth"
	_ "github.com/mtsonline/serverinventory/internal/core"
	"github.com/mtsonline/serverinventory/internal/plugin"
)

func TestRegisteredManifests(t *testing.T) {
	if len(plugin.All()) != 1 || plugin.All()[0].Manifest.ID != "core" {
		t.Fatal("the core must be registered")
	}
	if _, ok := plugin.PermissionDef("core.admin"); !ok {
		t.Fatal("core.admin missing")
	}
}

func TestInvalidManifests(t *testing.T) {
	bad := map[string]string{
		"unknown field":       `{"id":"x","name":{"de":"x","en":"x"},"version":"1.0.0","kinds":["core"],"extra":1}`,
		"unknown kind":        `{"id":"x","name":{"de":"x","en":"x"},"version":"1.0.0","kinds":["other"]}`,
		"missing translation": `{"id":"x","name":{"de":"x"},"version":"1.0.0","kinds":["core"]}`,
		"foreign permission":  `{"id":"x","name":{"de":"x","en":"x"},"version":"1.0.0","kinds":["core"],"permissions":[{"key":"core.admin","label":{"de":"a","en":"a"}}]}`,
		"permission twice":    `{"id":"x","name":{"de":"x","en":"x"},"version":"1.0.0","kinds":["core"],"permissions":[{"key":"x.y","label":{"de":"a","en":"a"}},{"key":"x.y","label":{"de":"b","en":"b"}}]}`,
		"bad version":         `{"id":"x","name":{"de":"x","en":"x"},"version":"1","kinds":["core"]}`,
	}
	for name, raw := range bad {
		if _, err := plugin.Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPermissionsOnlyFromRoles(t *testing.T) {
	var p *auth.Principal
	if p.Has("core.audit.read") {
		t.Fatal("nil principal has a permission")
	}
	if (&auth.Principal{}).Has("made.up") {
		t.Fatal("undeclared permission granted")
	}
	if (&auth.Principal{}).Has("core.audit.read") {
		t.Fatal("permission without a role")
	}
}
