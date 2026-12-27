package web

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestTexts: German and English have the same sorted keys with the same
// placeholders, every key the interface or the server uses exists, and no
// text is left over.
func TestTexts(t *testing.T) {
	texts := map[string]map[string]string{}
	keyRe := regexp.MustCompile(`(?m)^ "([^"]+)":`)
	for _, l := range []string{"de", "en"} {
		b, err := os.ReadFile("public/i18n/" + l + ".json")
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, k := range keyRe.FindAllStringSubmatch(string(b), -1) {
			keys = append(keys, k[1])
		}
		if len(keys) != len(m) || !slices.IsSorted(keys) {
			t.Errorf("%s.json: keys are not sorted, or one is there twice", l)
		}
		texts[l] = m
	}
	de, en := texts["de"], texts["en"]
	varRe := regexp.MustCompile(`\{\w+\}`)
	vars := func(s string) []string {
		v := varRe.FindAllString(s, -1)
		slices.Sort(v)
		return slices.Compact(v)
	}
	for _, k := range slices.Sorted(maps.Keys(de)) {
		switch e, ok := en[k]; {
		case !ok:
			t.Errorf("en.json: %s is missing", k)
		case strings.TrimSpace(e) == "" || strings.TrimSpace(de[k]) == "":
			t.Errorf("%s is empty", k)
		case !slices.Equal(vars(de[k]), vars(e)):
			t.Errorf("%s: other placeholders in German than in English", k)
		}
	}
	for k := range en {
		if _, ok := de[k]; !ok {
			t.Errorf("de.json: %s is missing", k)
		}
	}

	// keys in the source: whole ones, and beginnings of keys put together ('audit.action.' + x)
	js, server := source(t, "public/js", ".js"), source(t, "../internal", ".go")
	used, prefixes := map[string]bool{}, map[string]bool{}
	for _, m := range regexp.MustCompile("['\"`]([a-z][a-z0-9_]*(?:\\.[a-z0-9_]+)+)['\"`]").FindAllStringSubmatch(js, -1) {
		used[m[1]] = true
	}
	for _, m := range regexp.MustCompile("(?:'([a-z][a-z0-9_]*(?:\\.[a-z0-9_]+)*[._])'|`([a-z][a-z0-9_]*\\.[a-z0-9_.]*)\\$\\{)").FindAllStringSubmatch(js, -1) {
		if p := m[1] + m[2]; p != "err." { // server errors are looked up one by one
			prefixes[p] = true
		}
	}
	missing := map[string]bool{}
	// texts of mails: s.T("warn.today"), s.T("notice.head_"+kind)
	for _, m := range regexp.MustCompile(`\.[tT]\("([a-z0-9_.]+)"\s*(\+)?`).FindAllStringSubmatch(server, -1) {
		if m[2] != "" {
			prefixes[m[1]] = true
		} else if used[m[1]] = true; de[m[1]] == "" {
			missing[m[1]] = true
		}
	}
	for _, m := range regexp.MustCompile(`"(err\.[a-z0-9_]+)`).FindAllStringSubmatch(server, -1) {
		used[m[1]] = true
		if _, ok := de[m[1]]; !ok {
			missing[m[1]] = true
		}
	}
	for _, m := range regexp.MustCompile("\\bt\\('([^'$]+)'[,)]").FindAllStringSubmatch(js, -1) {
		used[m[1]] = true
		if _, ok := de[m[1]]; !ok && m[1] != "some.text" { // the example in i18n.js
			missing[m[1]] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(missing)) {
		t.Errorf("text %s is missing", k)
	}
	if len(used) < 200 {
		t.Fatalf("only %d keys found in the source", len(used))
	}
	for _, k := range slices.Sorted(maps.Keys(de)) {
		if used[k] {
			continue
		}
		found := false
		for p := range prefixes {
			found = found || strings.HasPrefix(k, p)
		}
		if !found {
			t.Errorf("%s is not used", k)
		}
	}
}

// source returns all files with an extension below dir as one text (without tests).
func source(t *testing.T, dir, ext string) string {
	t.Helper()
	var sb strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ext) || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p) // #nosec G304,G122 -- files of this repository
		sb.Write(b)
		sb.WriteByte('\n')
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sb.String()
}
