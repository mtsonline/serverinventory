package versions

import "strings"

func digit(c byte) bool  { return c >= '0' && c <= '9' }
func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// number cuts the leading digits and compares them as numbers of any length.
func number(a, b string) (order int, restA, restB string) {
	cut := func(s string) (string, string) {
		i := 0
		for i < len(s) && digit(s[i]) {
			i++
		}
		return strings.TrimLeft(s[:i], "0"), s[i:]
	}
	x, restA := cut(a)
	y, restB := cut(b)
	if len(x) != len(y) {
		if len(x) < len(y) {
			return -1, restA, restB
		}
		return 1, restA, restB
	}
	return strings.Compare(x, y), restA, restB
}

// CompareDebian orders versions like dpkg: epoch, version, revision.
func CompareDebian(a, b string) int {
	split := func(s string) (epoch, version, revision string) {
		if i := strings.IndexByte(s, ':'); i >= 0 {
			epoch, s = s[:i], s[i+1:]
		}
		if i := strings.LastIndexByte(s, '-'); i >= 0 {
			return epoch, s[:i], s[i+1:]
		}
		return epoch, s, ""
	}
	e1, v1, r1 := split(a)
	e2, v2, r2 := split(b)
	if c, _, _ := number(e1, e2); c != 0 {
		return c
	}
	if c := debianPart(v1, v2); c != 0 {
		return c
	}
	return debianPart(r1, r2)
}

func debianPart(a, b string) int {
	// "~" sorts before the end, then the end, letters, everything else
	weight := func(s string) int {
		switch {
		case s == "" || digit(s[0]):
			return 0
		case s[0] == '~':
			return -1
		case letter(s[0]):
			return int(s[0])
		}
		return int(s[0]) + 256
	}
	for a != "" || b != "" {
		for a != "" && !digit(a[0]) || b != "" && !digit(b[0]) {
			x, y := weight(a), weight(b)
			if x != y {
				if x < y {
					return -1
				}
				return 1
			}
			a, b = a[1:], b[1:]
		}
		var c int
		if c, a, b = number(a, b); c != 0 {
			return c
		}
	}
	return 0
}

// words after the version of Alpine, in their order; none is between rc and cvs
var alpineSuffixes = map[string]int{"alpha": -4, "beta": -3, "pre": -2, "rc": -1, "": 0, "cvs": 1, "svn": 2, "git": 3, "hg": 4, "p": 5}

// CompareAlpine orders versions like apk: 1.2.3b_rc4-r5.
func CompareAlpine(a, b string) int {
	split := func(s string) (version, letter string, suffixes []string, build string) {
		if i := strings.LastIndex(s, "-r"); i >= 0 {
			s, build = s[:i], s[i+2:]
		}
		s, _, _ = strings.Cut(s, "~") // a commit says nothing about the order
		s, rest, more := strings.Cut(s, "_")
		if more {
			suffixes = strings.Split(rest, "_")
		}
		if n := len(s); n > 0 && !digit(s[n-1]) {
			s, letter = s[:n-1], s[n-1:]
		}
		return s, letter, suffixes, build
	}
	v1, l1, s1, r1 := split(a)
	v2, l2, s2, r2 := split(b)
	x, y := strings.Split(v1, "."), strings.Split(v2, ".")
	for i := range max(len(x), len(y)) {
		if i >= len(x) {
			return -1
		}
		if i >= len(y) {
			return 1
		}
		if i > 0 && (strings.HasPrefix(x[i], "0") || strings.HasPrefix(y[i], "0")) { // like decimal places: 1.05 < 1.1
			if c := strings.Compare(x[i], y[i]); c != 0 {
				return c
			}
		} else if c, _, _ := number(x[i], y[i]); c != 0 {
			return c
		}
	}
	if c := strings.Compare(l1, l2); c != 0 {
		return c
	}
	for i := range max(len(s1), len(s2)) {
		at := func(l []string) (int, string) {
			if i >= len(l) {
				return 0, ""
			}
			word := strings.TrimRight(l[i], "0123456789")
			return alpineSuffixes[word], l[i][len(word):]
		}
		w1, n1 := at(s1)
		w2, n2 := at(s2)
		if w1 != w2 {
			if w1 < w2 {
				return -1
			}
			return 1
		}
		if c, _, _ := number(n1, n2); c != 0 {
			return c
		}
	}
	c, _, _ := number(r1, r2)
	return c
}
