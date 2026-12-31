package scim

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Filters (RFC 7644, 3.4.2.2) are read into a tree. Lists turn the tree into
// SQL, always with the values as parameters; paths of PATCH such as
// members[value eq "…"] ask it directly.

const (
	maxFilter = 4000
	maxDepth  = 20
)

type node struct {
	op   string // and, or, not, or an operator: eq ne co sw ew gt ge lt le pr
	l, r *node  // and, or; not only l
	attr string // lower case, without schema
	val  any    // string, bool, float64 or nil
}

// attrName brings the name of an attribute to one form: names have no case,
// and the schema may stand in front.
func attrName(v string) string {
	v = strings.ToLower(v)
	for _, s := range []string{schemaUser, schemaGroup} {
		if rest, ok := strings.CutPrefix(v, strings.ToLower(s)+":"); ok {
			return rest
		}
	}
	return v
}

type parser struct {
	s     string
	depth int
}

func parseFilter(s string) (*node, error) {
	if len(s) > maxFilter {
		return nil, badFilter("The filter is too long.")
	}
	p := &parser{s: s}
	n, err := p.or("")
	if err != nil {
		return nil, err
	}
	if p.skip(); p.s != "" {
		return nil, badFilter("Unexpected text in the filter: " + p.s)
	}
	return n, nil
}

func (p *parser) skip() { p.s = strings.TrimLeft(p.s, " ") }

// word takes the next word if it is w (without regard to case).
func (p *parser) word(w string) bool {
	p.skip()
	if len(p.s) < len(w) || !strings.EqualFold(p.s[:len(w)], w) {
		return false
	}
	if rest := p.s[len(w):]; rest == "" || rest[0] == ' ' || rest[0] == '(' || rest[0] == ')' || rest[0] == ']' {
		p.s = rest
		return true
	}
	return false
}

func (p *parser) char(c byte) bool {
	p.skip()
	if p.s == "" || p.s[0] != c {
		return false
	}
	p.s = p.s[1:]
	return true
}

func (p *parser) or(prefix string) (*node, error) {
	return p.chain("or", func() (*node, error) {
		return p.chain("and", func() (*node, error) { return p.term(prefix) })
	})
}

func (p *parser) chain(op string, next func() (*node, error)) (*node, error) {
	l, err := next()
	for err == nil && p.word(op) {
		var r *node
		if r, err = next(); err == nil {
			l = &node{op: op, l: l, r: r}
		}
	}
	return l, err
}

func (p *parser) term(prefix string) (*node, error) {
	if p.depth++; p.depth > maxDepth {
		return nil, badFilter("The filter is nested too deeply.")
	}
	defer func() { p.depth-- }()
	not := p.word("not")
	if p.char('(') {
		n, err := p.or(prefix)
		if err != nil {
			return nil, err
		}
		if !p.char(')') {
			return nil, badFilter("A closing parenthesis is missing.")
		}
		if not {
			n = &node{op: "not", l: n}
		}
		return n, nil
	}
	if not {
		return nil, badFilter("After not there must be a parenthesis.")
	}
	name := p.name()
	if name == "" {
		return nil, badFilter("The name of an attribute is missing.")
	}
	name = prefix + name
	if prefix == "" && p.char('[') { // emails[type eq "work"]
		n, err := p.or(name + ".")
		if err != nil {
			return nil, err
		}
		if !p.char(']') {
			return nil, badFilter("A closing bracket is missing.")
		}
		if sub, ok := strings.CutPrefix(p.s, "."); ok { // emails[type eq "work"].value eq "…"
			p.s = sub
			m, err := p.compare(name + "." + p.name())
			if err != nil {
				return nil, err
			}
			n = &node{op: "and", l: n, r: m}
		}
		return n, nil
	}
	return p.compare(name)
}

func (p *parser) name() string {
	p.skip()
	i := strings.IndexAny(p.s, " []()\"")
	if i < 0 {
		i = len(p.s)
	}
	n := p.s[:i]
	p.s = p.s[i:]
	return attrName(n)
}

func (p *parser) compare(attr string) (*node, error) {
	if p.word("pr") {
		return &node{op: "pr", attr: attr}, nil
	}
	for _, op := range []string{"eq", "ne", "co", "sw", "ew", "gt", "ge", "lt", "le"} {
		if !p.word(op) {
			continue
		}
		p.skip()
		dec := json.NewDecoder(strings.NewReader(p.s))
		var v any
		if err := dec.Decode(&v); err != nil {
			// Decode reads ahead: a word right before a bracket such as true] is cut out here
			i := strings.IndexAny(p.s, " )]")
			if i < 0 || json.Unmarshal([]byte(p.s[:i]), &v) != nil {
				return nil, badFilter("The value after " + op + " must be a text in quotes, true, false or a number.")
			}
			p.s = p.s[i:]
		} else {
			p.s = p.s[dec.InputOffset():]
		}
		switch v.(type) {
		case string, bool, float64, nil:
			return &node{op: op, attr: attr, val: v}, nil
		}
		return nil, badFilter("Only simple values can be compared.")
	}
	return nil, badFilter("After " + attr + " an operator is missing (eq, ne, co, sw, ew, gt, ge, lt, le, pr).")
}

// column is what an attribute stands for in SQL.
type column struct {
	sql  string
	kind byte   // s: text without regard to case, x: exact text, b: yes or no, t: time
	in   string // for lists: the condition around it, with %s for the comparison
}

// where turns the tree into a condition; args gets the values.
func (n *node) where(cols map[string]column, args *[]any) (string, error) {
	switch n.op {
	case "and", "or":
		l, err := n.l.where(cols, args)
		if err != nil {
			return "", err
		}
		r, err := n.r.where(cols, args)
		return "(" + l + " " + n.op + " " + r + ")", err
	case "not":
		l, err := n.l.where(cols, args)
		return "(NOT " + l + ")", err
	}
	c, ok := cols[n.attr]
	if !ok {
		return "", badFilter("Filtering by " + n.attr + " is not supported.")
	}
	cond, err := n.cond(c, args)
	if err == nil && c.in != "" {
		cond = strings.Replace(c.in, "%s", cond, 1)
	}
	return cond, err
}

func (n *node) cond(c column, args *[]any) (string, error) {
	present := "true"
	if c.kind == 's' || c.kind == 'x' {
		present = "(" + c.sql + " <> '')"
	}
	if n.op == "pr" || n.op == "ne" && n.val == nil {
		return present, nil
	}
	if n.op == "eq" && n.val == nil {
		return "(NOT " + present + ")", nil
	}
	signs := map[string]string{"eq": "=", "ne": "<>", "gt": ">", "ge": ">=", "lt": "<", "le": "<="}
	sign := signs[n.op]
	add := func(v any) string {
		*args = append(*args, v)
		return "$" + strconv.Itoa(len(*args))
	}
	wrong := badFilter("The value or the operator does not fit " + n.attr + ".")
	switch c.kind {
	case 'b':
		v, ok := truth(n.val)
		if !ok || n.op != "eq" && n.op != "ne" {
			return "", wrong
		}
		return "(" + c.sql + " " + sign + " " + add(v) + "::boolean)", nil
	case 't':
		text, _ := n.val.(string)
		v, err := time.Parse(time.RFC3339, text)
		if err != nil || sign == "" {
			return "", wrong
		}
		// times are given out in milliseconds
		return "(date_trunc('milliseconds', " + c.sql + ") " + sign + " " + add(v) + "::timestamptz)", nil
	}
	v, ok := n.val.(string)
	if !ok || !validText(v) {
		return "", wrong
	}
	col, val := c.sql, add(v)+"::text"
	if c.kind == 's' {
		col, val = "lower("+col+")", "lower("+val+")"
	}
	switch n.op {
	case "co":
		return "(strpos(" + col + ", " + val + ") > 0)", nil
	case "sw":
		return "starts_with(" + col + ", " + val + ")", nil
	case "ew":
		return "(right(" + col + ", length(" + val + ")) = " + val + ")", nil
	}
	return "(" + col + " " + sign + " " + val + ")", nil
}

// validText: PostgreSQL refuses NUL and broken UTF-8.
func validText(v string) bool { return utf8.ValidString(v) && !strings.ContainsRune(v, 0) }

// match asks the tree for one element; get gives its attributes ("" or
// false for unknown ones). Only for the paths of PATCH.
func (n *node) match(get func(attr string) any) (bool, error) {
	switch n.op {
	case "and", "or":
		l, err := n.l.match(get)
		if err != nil {
			return false, err
		}
		r, err := n.r.match(get)
		return n.op == "and" && l && r || n.op == "or" && (l || r), err
	case "not":
		l, err := n.l.match(get)
		return !l, err
	}
	have := get(n.attr)
	text, _ := have.(string)
	text = strings.ToLower(text)
	want, isText := n.val.(string)
	want = strings.ToLower(want)
	same := isText && text == want
	if b, ok := have.(bool); ok {
		v, ok := truth(n.val)
		same = ok && v == b
	}
	switch n.op {
	case "eq":
		return same, nil
	case "ne":
		return !same, nil
	case "pr":
		return have != "" && have != nil, nil
	case "co":
		return isText && strings.Contains(text, want), nil
	case "sw":
		return isText && strings.HasPrefix(text, want), nil
	case "ew":
		return isText && strings.HasSuffix(text, want), nil
	}
	return false, badFilter("The operator " + n.op + " is not supported here.")
}

// truth reads yes or no; Microsoft Entra ID sends "True" and "False" as text.
func truth(v any) (bool, bool) {
	switch v := v.(type) {
	case bool:
		return v, true
	case string:
		switch strings.ToLower(v) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}
