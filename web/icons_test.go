package web

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// The manifest names only icons that exist and have the size it says.
func TestManifestIcons(t *testing.T) {
	raw, err := os.ReadFile("public/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Icons []struct{ Src, Sizes, Type, Purpose string }
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	maskable := false
	for _, i := range m.Icons {
		f, err := os.Open(filepath.Join("public", filepath.FromSlash(i.Src)))
		if err != nil {
			t.Error(err)
			continue
		}
		if i.Type == "image/png" {
			c, err := png.DecodeConfig(f)
			if err != nil {
				t.Errorf("%s: %v", i.Src, err)
			} else if got := fmt.Sprintf("%dx%d", c.Width, c.Height); got != i.Sizes {
				t.Errorf("%s is %s, the manifest says %s", i.Src, got, i.Sizes)
			}
		}
		_ = f.Close()
		maskable = maskable || i.Purpose == "maskable"
	}
	if !maskable {
		t.Error("no maskable icon for Android")
	}
}
