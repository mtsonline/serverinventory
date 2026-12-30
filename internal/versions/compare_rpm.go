package versions

import (
	"cmp"
	"strings"
)

// evr splits "epoch:version-release".
func evr(s string) (epoch, version, release string) {
	if e, rest, ok := strings.Cut(s, ":"); ok {
		epoch, s = e, rest
	}
	if i := strings.LastIndexByte(s, '-'); i >= 0 {
		return epoch, s[:i], s[i+1:]
	}
	return epoch, s, ""
}

// CompareRPM orders versions like rpm: epoch, version, release.
func CompareRPM(a, b string) int {
	x, _, _ := evr(a)
	y, _, _ := evr(b)
	if c, _, _ := number(x, y); c != 0 {
		return c
	}
	return CompareRelease(a, b)
}

// CompareRelease is the same without the epoch. Some lists name a wrong one
// or none at all, and within one release of a distribution it hardly ever
// changes.
func CompareRelease(a, b string) int {
	_, v1, r1 := evr(a)
	_, v2, r2 := evr(b)
	if c := rpmPart(v1, v2); c != 0 || r1 == "" || r2 == "" {
		return c
	}
	return rpmPart(r1, r2)
}

func rpmPart(a, b string) int {
	other := func(c byte) bool { return !digit(c) && !letter(c) && c != '~' && c != '^' }
	for {
		for a != "" && other(a[0]) {
			a = a[1:]
		}
		for b != "" && other(b[0]) {
			b = b[1:]
		}
		// "~" sorts before everything, even the end; "^" after the end and before the rest
		for _, c := range []byte("~^") {
			x, y := a != "" && a[0] == c, b != "" && b[0] == c
			switch {
			case x && y:
				a, b = a[1:], b[1:]
				goto next
			case x && (c == '~' || b != ""), y && c == '^' && a == "":
				return -1
			case x || y:
				return 1
			}
		}
		if a == "" || b == "" {
			return cmp.Compare(len(a), len(b)) // whatever has more is newer
		}
		if digit(a[0]) != digit(b[0]) { // numbers are newer than letters
			if digit(a[0]) {
				return 1
			}
			return -1
		}
		if digit(a[0]) {
			var c int
			if c, a, b = number(a, b); c != 0 {
				return c
			}
		} else {
			i, j := 0, 0
			for i < len(a) && letter(a[i]) {
				i++
			}
			for j < len(b) && letter(b[j]) {
				j++
			}
			if c := strings.Compare(a[:i], b[:j]); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
		}
	next:
	}
}

// ComparePHP orders versions like version_compare of PHP, which WordPress
// uses for its plugins and themes.
func ComparePHP(a, b string) int {
	parts := func(s string) []string {
		out := []string{}
		for i := 0; i < len(s); {
			j := i
			for j < len(s) && (digit(s[i]) && digit(s[j]) || letter(s[i]) && letter(s[j])) {
				j++
			}
			if j > i {
				out = append(out, s[i:j])
			}
			i = max(j, i+1)
		}
		return out
	}
	// any other word < dev < alpha < beta < RC < a number < pl; the beginning counts
	order := func(s string) int {
		if digit(s[0]) {
			return 5
		}
		for _, w := range []struct {
			word string
			at   int
		}{{"dev", 1}, {"a", 2}, {"b", 3}, {"RC", 4}, {"rc", 4}, {"p", 6}} {
			if strings.HasPrefix(s, w.word) {
				return w.at
			}
		}
		return 0
	}
	x, y := parts(a), parts(b)
	for i := range min(len(x), len(y)) {
		if digit(x[i][0]) && digit(y[i][0]) {
			if c, _, _ := number(x[i], y[i]); c != 0 {
				return c
			}
		} else if c := cmp.Compare(order(x[i]), order(y[i])); c != 0 {
			return c
		}
	}
	switch n := min(len(x), len(y)); {
	case len(x) > n:
		return more(x[n], order)
	case len(y) > n:
		return -more(y[n], order)
	}
	return 0
}

// more: what a longer version is compared to the shorter one.
func more(next string, order func(string) int) int {
	if digit(next[0]) || order(next) > 5 {
		return 1
	}
	return -1
}

// major is the number a version begins with.
func major(s string) string {
	_, v, _ := evr(s)
	i := 0
	for i < len(v) && digit(v[i]) {
		i++
	}
	return v[:i]
}
