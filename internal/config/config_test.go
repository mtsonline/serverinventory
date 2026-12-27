package config

import "testing"

func TestWithMailName(t *testing.T) {
	cases := []struct{ from, name, want string }{
		{"inventar@example.com", "", "inventar@example.com"},
		{"inventar@example.com", "Serverinventar", `"Serverinventar" <inventar@example.com>`},
		{"Alt <inventar@example.com>", " Rechenzentrum ", `"Rechenzentrum" <inventar@example.com>`},
		{"inventar@example.com", "Anmeldelisten Öst", "=?utf-8?q?Anmeldelisten_=C3=96st?= <inventar@example.com>"},
	}
	for _, c := range cases {
		got, err := withMailName(c.from, c.name)
		if err != nil || got != c.want {
			t.Errorf("withMailName(%q, %q) = %q, %v; want %q", c.from, c.name, got, err, c.want)
		}
	}
	for _, bad := range []string{"a\r\nBcc: x@example.com", "a\nb"} {
		if _, err := withMailName("inventar@example.com", bad); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if _, err := withMailName("kaputt", "Name"); err == nil {
		t.Error("bad address accepted")
	}
}
