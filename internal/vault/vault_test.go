package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSealOpen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "key")
	k, err := Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(file); !errors.Is(err, os.ErrExist) {
		t.Fatalf("an existing key was replaced: %v", err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	again, err := Load(file)
	if err != nil || again.Public().Fingerprint() != k.Public().Fingerprint() {
		t.Fatalf("load: %v", err)
	}
	pub, err := ParsePublic(k.Public().Bytes()) // all the web part has
	if err != nil {
		t.Fatal(err)
	}
	want := Secret{Value: "gehäim", Bound: true, Username: "inventar", Networks: []string{"10.0.0.0/8"}}
	sealed, err := pub.Seal(LoginID(1), want)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("inventar")) {
		t.Fatal("not encrypted")
	}
	if got, err := again.Open(LoginID(1), sealed); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	for _, id := range []string{SudoID(1), LoginID(2)} {
		if _, err := again.Open(id, sealed); !errors.Is(err, ErrValue) {
			t.Fatalf("opens as %s: %v", id, err)
		}
	}
	other, _ := Generate()
	if _, err := other.Open(LoginID(1), sealed); !errors.Is(err, ErrValue) {
		t.Fatalf("opens with another key: %v", err)
	}
	for _, bad := range [][]byte{nil, sealed[:20], sealed[:len(sealed)-1], append(bytes.Clone(sealed[:len(sealed)-1]), sealed[len(sealed)-1]^1)} {
		if _, err := again.Open(LoginID(1), bad); !errors.Is(err, ErrValue) {
			t.Fatalf("damaged value: %v", err)
		}
	}
	if two, _ := pub.Seal(LoginID(1), want); bytes.Equal(two, sealed) {
		t.Fatal("the same secret looks the same twice")
	}
}

func TestLoadRefuses(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	if _, err := Create(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o604); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil {
		t.Fatal("a key file everybody can read was accepted")
	}
	bad := filepath.Join(dir, "bad")
	for _, s := range []string{"", "x", prefix + "x", prefix + "AAAA"} {
		if err := os.WriteFile(bad, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(bad); err == nil {
			t.Fatalf("%q accepted", s)
		}
	}
}
