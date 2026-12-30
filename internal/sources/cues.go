package sources

import (
	"regexp"
	"regexp/syntax"
	"unicode"
	"unicode/utf8"
)

// Hundreds of words for every line of a source would be slow: a source may
// have 64 MB. So the long patterns are only tried where a word begins like one
// of them. The beginnings are worked out from the patterns themselves.

const cueLen = 3

// starts finds a pattern at the beginning of words.
type starts struct {
	form *regexp.Regexp
	cues map[string]bool // first letters, in lower case; shorter ones end with "*": anything may follow
}

// starting makes a finder of a pattern of words and what has to follow them.
func starting(words, then string) *starts {
	re, err := syntax.Parse(words, syntax.Perl|syntax.FoldCase)
	if err != nil {
		panic(err)
	}
	s := &starts{form: regexp.MustCompile(`^(?i:` + words + `)` + then), cues: map[string]bool{}}
	for b := range beginnings(re.Simplify()) {
		if utf8.RuneCountInString(b) < cueLen && b[max(0, len(b)-1):] != "*" {
			b += "*"
		}
		s.cues[b] = true
	}
	return s
}

// beginnings of everything an expression matches.
func beginnings(re *syntax.Regexp) map[string]bool {
	out := map[string]bool{}
	switch re.Op {
	case syntax.OpLiteral:
		var s []rune
		for _, r := range re.Rune[:min(len(re.Rune), cueLen)] {
			s = append(s, unicode.ToLower(r))
		}
		out[string(s)] = true
	case syntax.OpCharClass:
		n := 0
		for i := 0; i < len(re.Rune); i += 2 {
			n += int(re.Rune[i+1]-re.Rune[i]) + 1
		}
		if n > 60 {
			out["*"] = true
			break
		}
		for i := 0; i < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				out[string(unicode.ToLower(r))] = true
			}
		}
	case syntax.OpCapture, syntax.OpPlus:
		return beginnings(re.Sub[0])
	case syntax.OpQuest, syntax.OpStar:
		out = beginnings(re.Sub[0])
		out[""] = true
	case syntax.OpAlternate:
		for _, s := range re.Sub {
			for b := range beginnings(s) {
				out[b] = true
			}
		}
	case syntax.OpConcat:
		out[""] = true
		for _, s := range re.Sub {
			next, more := beginnings(s), false
			joined := map[string]bool{}
			for a := range out {
				if utf8.RuneCountInString(a) >= cueLen || a != "" && a[len(a)-1] == '*' {
					joined[a] = true
					continue
				}
				more = true
				for b := range next {
					r := []rune(a + b)
					joined[string(r[:min(len(r), cueLen)])] = true
				}
			}
			if out = joined; !more {
				break
			}
		}
	case syntax.OpEmptyMatch:
		out[""] = true
	default:
		out["*"] = true
	}
	return out
}

// may tells whether the pattern can begin here.
func (s *starts) may(l string) bool {
	var b [cueLen * utf8.UTFMax]byte
	n := 0
	for i, r := 0, rune(0); i < cueLen; i++ {
		b[n] = '*'
		if s.cues[string(b[:n+1])] {
			return true
		}
		if l == "" {
			return false
		}
		var size int
		r, size = utf8.DecodeRuneInString(l)
		l = l[size:]
		n += utf8.EncodeRune(b[n:], unicode.ToLower(r))
	}
	return s.cues[string(b[:n])]
}

// here matches at the beginning of l.
func (s *starts) here(l string) []int {
	if !s.may(l) {
		return nil
	}
	return s.form.FindStringSubmatchIndex(l)
}

// all matches at the beginnings of words, one after the other.
func (s *starts) all(l string) [][]int {
	var out [][]int
	from, inWord := 0, false
	for i, r := range l {
		was := inWord
		inWord = unicode.IsLetter(r) || unicode.IsDigit(r)
		if i < from || was {
			continue
		}
		if m := s.here(l[i:]); m != nil && m[1] > 0 {
			for n := range m {
				if m[n] >= 0 {
					m[n] += i
				}
			}
			out = append(out, m)
			from = m[1]
		}
	}
	return out
}
