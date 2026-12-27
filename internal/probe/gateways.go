package probe

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// The web servers that mostly stand in front of others: Caddy, lighttpd,
// HAProxy and Traefik. Of their files only the lines that say something about
// websites leave the server; what may be a password stays there.

// options are the settings a running web server was started with, by its
// name. The answer has the number of the process before every part.
func options(answer string) map[string][]string {
	list, names := map[string][]string{}, map[string]string{}
	for l := range strings.Lines(answer) {
		number, text, ok := strings.Cut(strings.TrimRight(l, "\r\n"), ":")
		if !ok {
			continue
		}
		if name, known := names[number]; known {
			list[name] = append(list[name], strings.TrimSpace(text))
		} else {
			name = path.Base(strings.TrimSpace(text))
			names[number] = name
			list[name] = append(list[name], "")
		}
	}
	return list
}

// given are the values of an option, as "--config /x" or "--config=/x".
func given(options []string, names ...string) []string {
	out := []string{}
	for _, o := range options {
		i := strings.IndexAny(o, " =")
		if i < 0 || !slices.Contains(names, strings.ToLower(o[:i])) {
			continue
		}
		if v := strings.Trim(o[i+1:], ` "'`); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// below: the file itself or one in this folder.
func below(file string, places []string) bool {
	return slices.ContainsFunc(places, func(p string) bool { p = path.Clean(p); return file == p || strings.HasPrefix(file, p+"/") })
}

var (
	optionalLabel = regexp.MustCompile(`^\(\??:?www\\?\.\)\?`)
	optionalSub   = regexp.MustCompile(`^\((\?:)?\^\|(\\\.|\[\.\])\)`)
	anyLabel      = regexp.MustCompile(`^(\(?(\.|\[[^\]]*\]|\\w)[+*](\{[^}]*\})?\)?|\{[^}]*\})(\\\.|\[\.\]|\.)`)
	plainName     = regexp.MustCompile(`^[A-Za-z0-9.*_-]+$`)
)

// fromPattern turns the regular expressions people write for names of
// websites into those names. One that says more stays as it is.
func fromPattern(s string) []string {
	rest := strings.TrimSuffix(strings.TrimPrefix(s, "^"), "$")
	more := []string{}
	if m := optionalLabel.FindString(rest); m != "" {
		rest, more = rest[len(m):], []string{"", "www."}
	} else if m := optionalSub.FindString(rest); m != "" {
		rest, more = rest[len(m):], []string{"", "*."}
	} else if m := anyLabel.FindString(rest); m != "" {
		rest, more = rest[len(m):], []string{"*."}
	} else {
		more = []string{""}
	}
	rest = strings.NewReplacer(`\.`, ".", `[.]`, ".").Replace(rest)
	if !plainName.MatchString(rest) {
		return []string{s}
	}
	for i, m := range more {
		more[i] = strings.ToLower(m + rest)
	}
	return more
}

// addName adds names a website has, each once.
func (s *site) addName(names ...string) {
	for _, n := range names {
		if n = strings.ToLower(n); n != "" && !slices.Contains(s.names, n) {
			s.names = append(s.names, n)
		}
	}
}

// gateway is how the websites of one of them are found.
type gateway struct {
	name string
	read func(out map[string]string) (sites []*site, missing []string)
}

var gateways = []gateway{{"caddy", caddySites}, {"lighttpd", lighttpdSites}, {"haproxy", haproxySites}, {"traefik", traefikSites}}
