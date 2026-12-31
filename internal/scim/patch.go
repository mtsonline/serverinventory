package scim

import "strings"

// operation is one step of PATCH (RFC 7644, 3.5.2).
type operation struct {
	op    string // add, replace, remove
	path  *path  // nil: value is an object with the attributes
	value any
}

// path: attribute, attribute.sub, attribute[filter] or attribute[filter].sub
type path struct {
	attr   string
	filter *node
	sub    string
}

func parsePath(s string) (*path, error) {
	p := &parser{s: s}
	out := &path{attr: p.name()}
	if p.char('[') {
		var err error
		if out.filter, err = p.or(out.attr + "."); err != nil {
			return nil, bad("invalidPath", err.Error())
		}
		if !p.char(']') {
			return nil, bad("invalidPath", "A closing bracket is missing in the path.")
		}
		if rest, ok := strings.CutPrefix(p.s, "."); ok {
			p.s = rest
			out.sub = p.name()
		}
	} else {
		out.attr, out.sub, _ = strings.Cut(out.attr, ".")
	}
	if p.skip(); out.attr == "" || p.s != "" {
		return nil, bad("invalidPath", "The path cannot be read: "+s)
	}
	return out, nil
}

// readOps reads the body of PATCH. Names have no case, and Microsoft Entra ID
// writes Add, Replace and Remove.
func readOps(body map[string]any) ([]operation, error) {
	var list []any
	for k, v := range body {
		if strings.EqualFold(k, "Operations") {
			list, _ = v.([]any)
		}
	}
	if len(list) == 0 {
		return nil, bad("invalidSyntax", "Operations must be a list with at least one operation.")
	}
	out := make([]operation, 0, len(list))
	for _, x := range list {
		m, ok := x.(map[string]any)
		if !ok {
			return nil, bad("invalidSyntax", "Every operation must be an object.")
		}
		var o operation
		for k, v := range m {
			switch strings.ToLower(k) {
			case "op":
				t, _ := v.(string)
				o.op = strings.ToLower(t)
			case "path":
				if v == nil {
					continue
				}
				t, ok := v.(string)
				if !ok || len(t) > maxFilter {
					return nil, bad("invalidPath", "The path must be a short text.")
				}
				if t == "" {
					continue
				}
				var err error
				if o.path, err = parsePath(t); err != nil {
					return nil, err
				}
			case "value":
				o.value = v
			}
		}
		switch o.op {
		case "add", "replace":
		case "remove":
			if o.path == nil {
				return nil, bad("noTarget", "remove needs a path.")
			}
		default:
			return nil, bad("invalidSyntax", "op must be add, replace or remove.")
		}
		out = append(out, o)
	}
	return out, nil
}
