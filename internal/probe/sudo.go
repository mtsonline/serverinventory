package probe

import (
	"slices"
	"strings"
)

// sudoFolders: sudo compares the full path, and where a program is differs
// between systems.
var sudoFolders = []string{"/usr/bin/", "/bin/", "/usr/sbin/", "/sbin/"}

// values in a rule for sudo, as strict as the ones the collector puts in.
const (
	sudoContainer = `[0-9a-f]{64}`
	sudoPath      = `/[A-Za-z0-9._/@+-]+`
)

// sudoText marks the characters that have a meaning of their own in sudoers.
// sudo overlooks some of them, sudo-rs refuses the whole file.
var sudoText = strings.NewReplacer(`\`, `\\`, ",", `\,`, ":", `\:`, "=", `\=`)

// sudoRules are the rules that allow exactly this command and no other, for
// "sudoers". Commands with values need a regular expression, which sudo
// knows since version 1.9.10.
func sudoRules(c Command) []string {
	if !c.Root || c.System == "Windows" {
		return nil
	}
	words := shellWords(c.Run)
	if i := slices.Index(words, "|"); i > 0 { // the filter runs without the rights of root
		words = words[:i]
	}
	args := sudoText.Replace(strings.Join(words[1:], " "))
	if c.Each != "" {
		value := sudoPath
		if slices.Contains([]string{"docker", "podman"}, words[0]) {
			value = sudoContainer
		}
		list := []string{}
		for _, w := range words[1:] {
			before, after, found := strings.Cut(w, "{each}")
			switch {
			case w == "{name}":
				list = append(list, `( -name [A-Za-z0-9*._@+-]+)?`)
			case w == "{newer}":
				list = append(list, `( -mmin -[0-9]+)?`)
			case strings.Contains(w, "{bytes}"):
				a, b, _ := strings.Cut(w, "{bytes}")
				list = append(list, " "+sudoQuote(a)+`[0-9]+`+sudoQuote(b))
			case !found && w != "{skip}":
				list = append(list, " "+sudoQuote(w))
			case w == "{skip}":
				list = append(list, `( -(path|name) [A-Za-z0-9*._/@+-]+ -prune -o)*`) // not "+*" in the class: sudo takes it for two repetitions
			case c.Single:
				list = append(list, " "+sudoQuote(before)+value+sudoQuote(after))
			default:
				list = append(list, "( "+sudoQuote(before)+value+sudoQuote(after)+")+")
			}
		}
		// the space before the first word is not part of the arguments
		args = "^" + strings.TrimPrefix(strings.Join(list, ""), " ") + "$"
	}
	out := []string{}
	for _, dir := range sudoFolders {
		if strings.HasSuffix(dir, "/sbin/") && words[0] != "ss" {
			continue
		}
		out = append(out, dir+words[0]+" "+args)
	}
	return out
}

// sudoQuote writes text so that it stands for itself in a regular expression in sudoers.
func sudoQuote(s string) string {
	b := strings.Builder{}
	for _, r := range s {
		switch {
		case strings.ContainsRune(`.*+?()|[]{}^$\,#`, r):
			b.WriteString(`\` + string(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// shellWords splits a command of a manifest like a shell does. There are no
// backslashes or variables in them.
func shellWords(line string) []string {
	list, word, quote, open := []string{}, "", rune(0), false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote, open = r, true
		case quote == 0 && r == ' ':
			if open {
				list = append(list, word)
			}
			word, open = "", false
		default:
			word, open = word+string(r), true
		}
	}
	if open {
		list = append(list, word)
	}
	return list
}
