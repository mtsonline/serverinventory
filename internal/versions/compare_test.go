package versions

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

var debianVersions = []string{"1.0~rc1-1", "1.0-1", "1.0-1+b1", "1.0-1+deb13u1", "1.0-1+deb13u2", "1.0-1.1", "1.0-2~bpo12+1", "1.0-2", "1.0+dfsg-1", "1.0.1-1", "1.0a-1", "1.9-1", "1.10-1", "1.010-2", "2.0", "2.0-0", "9999999999999999999999-1", "1:0.5-1", "1:0.5-1ubuntu2", "2:1.0-1",
	"5.10.216-1", "3.5.1-1+deb13u1", "3.5.4-1~deb13u1", "3.5.4-1", "1.2.3-4-5", "0", "1.0~~-1", "1.0~-1"}

var alpineVersions = []string{"1.0-r0", "1.0-r1", "1.0-r10", "1.0.0-r0", "1.0_rc1-r0", "1.0_rc2-r0", "1.0_alpha-r0", "1.0_beta3-r2", "1.0_pre1-r0", "1.0_p1-r0", "1.0_git20240101-r0", "1.0a-r0", "1.0b-r0", "1.9-r0", "1.10-r0", "1.05-r0", "1.1-r0", "3.5.4-r0", "10.2-r3", "0", "1.0_p1_rc1-r0", "2.0_alpha2_p3-r1"}

// Every pair is ordered, and in both directions the same.
func TestCompare(t *testing.T) {
	for name, want := range map[string]string{
		"d 1.0~rc1-1 1.0-1": "<", "d 1.0-1 1.0-1+deb13u1": "<", "d 1.9-1 1.10-1": "<", "d 1:0.5-1 9.0-1": ">", "d 1.0-0 1.0": "=", "d 1.010-1 1.10-1": "=", "d 3.5.4-1~deb13u1 3.5.4-1": "<", "d 1.0a-1 1.0+b-1": "<",
		"a 1.0_rc1-r0 1.0-r0": "<", "a 1.0-r9 1.0-r10": "<", "a 1.0_p1-r0 1.0-r5": ">", "a 1.0a-r0 1.0-r0": ">", "a 1.0-r0 1.0.0-r0": "<", "a 1.9-r0 1.10-r0": "<", "a 1.05-r0 1.1-r0": "<", "a 0 1.0-r0": "<", "a 1.0_alpha-r0 1.0_beta-r0": "<",
	} {
		f := strings.Fields(name)
		compare := CompareDebian
		if f[0] == "a" {
			compare = CompareAlpine
		}
		sign := func(n int) string { return string("<=>"[n+1]) }
		if got := sign(compare(f[1], f[2])); got != want {
			t.Errorf("%s: %s, not %s", name, got, want)
		}
		if got := sign(-compare(f[2], f[1])); got != want {
			t.Errorf("%s the other way round: %s, not %s", name, got, want)
		}
	}
}

// The programs of the distributions decide, if somebody asks them:
// SI_REAL_VERSIONS=1 needs dpkg and Docker.
func TestCompareWithOriginals(t *testing.T) {
	if os.Getenv("SI_REAL_VERSIONS") == "" {
		t.Skip("SI_REAL_VERSIONS is not set")
	}
	for _, a := range debianVersions {
		for _, b := range debianVersions {
			op := map[int]string{-1: "lt", 0: "eq", 1: "gt"}[CompareDebian(a, b)]
			if err := exec.Command("dpkg", "--compare-versions", a, op, b).Run(); err != nil { // #nosec G204 -- constants above
				t.Errorf("dpkg does not say %s %s %s", a, op, b)
			}
		}
	}
	script, want := "", []string{}
	for _, a := range alpineVersions {
		for _, b := range alpineVersions {
			script += "apk version -t " + a + " " + b + "\n"
			want = append(want, map[int]string{-1: "<", 0: "=", 1: ">"}[CompareAlpine(a, b)]+" "+a+" "+b)
		}
	}
	cmd := exec.Command("docker", "run", "--rm", "-i", "alpine:3", "sh")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(out))
	if len(got) != len(want) {
		t.Fatalf("%d answers for %d questions", len(got), len(want))
	}
	for i, w := range want {
		if w[:1] != got[i] {
			t.Errorf("we say %s, apk %s", w, got[i])
		}
	}
}
