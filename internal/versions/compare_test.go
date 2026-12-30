package versions

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

var debianVersions = []string{"1.0~rc1-1", "1.0-1", "1.0-1+b1", "1.0-1+deb13u1", "1.0-1+deb13u2", "1.0-1.1", "1.0-2~bpo12+1", "1.0-2", "1.0+dfsg-1", "1.0.1-1", "1.0a-1", "1.9-1", "1.10-1", "1.010-2", "2.0", "2.0-0", "9999999999999999999999-1", "1:0.5-1", "1:0.5-1ubuntu2", "2:1.0-1",
	"5.10.216-1", "3.5.1-1+deb13u1", "3.5.4-1~deb13u1", "3.5.4-1", "1.2.3-4-5", "0", "1.0~~-1", "1.0~-1"}

var alpineVersions = []string{"1.0-r0", "1.0-r1", "1.0-r10", "1.0.0-r0", "1.0_rc1-r0", "1.0_rc2-r0", "1.0_alpha-r0", "1.0_beta3-r2", "1.0_pre1-r0", "1.0_p1-r0", "1.0_git20240101-r0", "1.0a-r0", "1.0b-r0", "1.9-r0", "1.10-r0", "1.05-r0", "1.1-r0", "3.5.4-r0", "10.2-r3", "0", "1.0_p1_rc1-r0", "2.0_alpha2_p3-r1"}

var rpmVersions = []string{"1.0-1.el9", "1.0-1.el9_4", "1.0-1.el9_10", "1.0-10.el9", "1.0-2.el9", "1.0~rc1-1", "1.0^git1-1", "1.0^git1.2-1", "1.0.1-1", "1.0a-1", "1.0-1", "1.0-1.module+el8.10.0+1616+0d20cc68", "1.0-1.module+el8.9.0+1616+0d20cc68", "1.0-1.1", "10-1", "9-1", "1.05-1", "1.5-1",
	"5.14.0-427.13.1.el9_4", "5.14.0-427.el9", "5.26.1-150300.17.17.1", "5.26.1-150000.7.18.1", "1.a-1", "a.1-1", "1.0~~-1", "1.0~^-1", "1.0^~-1", "1.0^-1", "1..0-1", "1.0.-1"}

// without a dot too many, like "1.0.": PHP says that it is not even equal to itself
var phpVersions = []string{"1.0", "1.0.0", "1", "1.10", "1.9", "1.05", "1.0-beta.4", "1.0-alpha", "1.0a", "1.0b", "1.0.4b", "1.0-RC2", "1.0rc1", "1.0-dev", "1.0pl1", "1.0p", "p1.2.5", "v.1.1", "5.0.31.decaf", "5.0.31", "3.1 Lite", "3.1", "6.2-revision-5", "6.2", "1.6.5-6497609", "12.8-a.3", "1.0-patch", "2"}

// Every pair is ordered, and in both directions the same.
func TestCompare(t *testing.T) {
	for name, want := range map[string]string{
		"d 1.0~rc1-1 1.0-1": "<", "d 1.0-1 1.0-1+deb13u1": "<", "d 1.9-1 1.10-1": "<", "d 1:0.5-1 9.0-1": ">", "d 1.0-0 1.0": "=", "d 1.010-1 1.10-1": "=", "d 3.5.4-1~deb13u1 3.5.4-1": "<", "d 1.0a-1 1.0+b-1": "<",
		"a 1.0_rc1-r0 1.0-r0": "<", "a 1.0-r9 1.0-r10": "<", "a 1.0_p1-r0 1.0-r5": ">", "a 1.0a-r0 1.0-r0": ">", "a 1.0-r0 1.0.0-r0": "<", "a 1.9-r0 1.10-r0": "<", "a 1.05-r0 1.1-r0": "<", "a 0 1.0-r0": "<", "a 1.0_alpha-r0 1.0_beta-r0": "<",
		"r 0:1.0-1 1.0-1": "=", "r 1:1.0-1 2.0-1": ">", "r 1.0-1.el9 1.0-1.el9_4": "<", "r 1.0~rc1-1 1.0-1": "<", "r 1.0^git1-1 1.0-1": ">", "r 1.0^git1-1 1.0.1-1": "<", "r 5.14.0-427.el9 5.14.0-427.13.1.el9_4": "<", "r 1.a-1 1.1-1": "<",
		"s 2:9.11-1 32:9.11-2": "<", "s 32:9.11-1 9.11-1": "=",
		"p 1.0 1.0.0": "<", "p 1.9 1.10": "<", "p 1.0-beta.4 1.0": "<", "p 1.0pl1 1.0": ">", "p 1.05 1.5": "=", "p 1.0. 1.0": "=", "p 5.0.31.decaf 5.0.31": "<",
	} {
		f := strings.Fields(name)
		compare := map[string]func(a, b string) int{"d": CompareDebian, "a": CompareAlpine, "r": CompareRPM, "s": CompareRelease, "p": ComparePHP}[f[0]]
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
	original(t, "apk", exec.Command("docker", "run", "--rm", "-i", "alpine:3", "sh"), script, want)
	// both others print -1, 0 and 1
	say := func(list []string, compare func(a, b string) int, line string) (string, []string) {
		script, want := strings.Builder{}, []string{}
		for _, a := range list {
			for _, b := range list {
				_, _ = fmt.Fprintf(&script, line, a, b)
				want = append(want, map[int]string{-1: "<", 0: "=", 1: ">"}[compare(a, b)]+" "+a+" "+b)
			}
		}
		return script.String(), want
	}
	script, want = say(rpmVersions, CompareRPM, "print(rpm.vercmp('%s', '%s'), '\\n')\n")
	original(t, "rpm", exec.Command("docker", "run", "--rm", "-i", "rockylinux/rockylinux:10", "sh", "-c", `cat > /tmp/x.lua && rpm --eval '%{lua: dofile("/tmp/x.lua")}'`), script, want)
	script, want = say(phpVersions, ComparePHP, "echo version_compare('%s', '%s'), \"\\n\";\n")
	original(t, "php", exec.Command("php"), "<?php\n"+script, want)
}

// original asks the program itself.
func original(t *testing.T, name string, cmd *exec.Cmd, script string, want []string) {
	t.Helper()
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(name, err)
	}
	got := strings.Fields(strings.NewReplacer("-1", "<", "0", "=", "1", ">").Replace(string(out)))
	if len(got) != len(want) {
		t.Fatalf("%d answers for %d questions to %s", len(got), len(want), name)
	}
	for i, w := range want {
		if w[:1] != got[i] {
			t.Errorf("we say %s, %s %s", w, name, got[i])
		}
	}
}
