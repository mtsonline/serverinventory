// Package collect is the collector: a process of its own that logs in to
// the hosts over SSH and reads what the check modules have registered. Only
// this process has the key that opens the credentials.
//
// What a host answers is not trusted: every answer has a limit in size and
// time, is parsed strictly and is never executed or taken as HTML.
package probe

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed manifest.schema.json
var schemaJSON []byte

// Command is one command a module may run. Nothing else is ever executed.
type Command struct {
	ID       string `json:"id"`
	Run      string `json:"run"`
	Root     bool   `json:"root"`
	System   string `json:"system"`
	After    string `json:"after"`
	With     string `json:"with"`
	Optional bool   `json:"optional"`
	Each     string `json:"each,omitempty"` // the list whose values stand for {each}
	Errors   bool   `json:"errors,omitempty"`
	Single   bool   `json:"single,omitempty"` // one run for every value
	Large    bool   `json:"large,omitempty"`
	Nothing  int    `json:"nothing"`           // exit code for "nothing found"
	Strict   bool   `json:"strict,omitempty"`  // only a missing file counts as missing
	Minutes  int    `json:"minutes,omitempty"` // how long it may take (0: CommandTime)
	// Extra: nice to have. Without the rights for it nothing is reported as missing, and its rule for sudo is shown apart.
	Extra bool `json:"extra,omitempty"`
	// Sudo are the rules for sudoers that allow exactly this command. Not in a manifest.
	Sudo []string `json:"sudo,omitempty"`
}

// Option is one value of a choice.
type Option struct {
	ID    string      `json:"id"`
	Label plugin.Text `json:"label"`
}

// Column of a table.
type Column struct {
	ID       string      `json:"id"`
	Label    plugin.Text `json:"label"`
	Type     string      `json:"type"`
	Volatile bool        `json:"volatile"`
	Options  []Option    `json:"options,omitempty"`
}

// Field is one value a module finds out.
type Field struct {
	ID        string      `json:"id"`
	Label     plugin.Text `json:"label"`
	Type      string      `json:"type"`
	From      []string    `json:"from"`
	Volatile  bool        `json:"volatile"`
	Tolerance float64     `json:"tolerance"`
	Quiet     bool        `json:"quiet,omitempty"` // only for package found, not in the results
	Columns   []Column    `json:"columns"`
	Options   []Option    `json:"options,omitempty"`
}

// Manifest declares everything a module does.
type Manifest struct {
	ID       string      `json:"id"`
	Name     plugin.Text `json:"name"`
	Version  string      `json:"version"`
	Hours    int         `json:"hours,omitempty"`
	Commands []Command   `json:"commands"`
	Fields   []Field     `json:"fields"`
}

// Values are the fields a module found, by their id.
type Values map[string]any

// Row of a table field.
type Row map[string]any

// Parse turns the answers (by command, only those that worked) into values.
type Parse func(out map[string]string, env Env) Values

// Lists give the values for commands with "each", from the answers so far.
type Lists map[string]func(out map[string]string, env Env) []string

// Module is a manifest with its parser.
type Module struct {
	Manifest
	parse Parse
	lists Lists
	// digest shortens the answer of a command for one value before it is kept.
	digest map[string]func(out map[string]string, env Env, value, text string, complete bool) string
}

// A value may be put into a command only in this form: an absolute path an
// address of the host itself with the name to ask for, or the full number of a container. No character in it
// means anything to a shell.
var (
	pathValue   = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]*[A-Za-z0-9._@+-]$`)
	serverValue = regexp.MustCompile(`^([0-9]{1,3}(\.[0-9]{1,3}){3}|\[[0-9a-f:]+\]):[0-9]{1,5}( -servername [a-z0-9]([a-z0-9.-]{0,250}[a-z0-9])?)?$`)
)

var containerValue = regexp.MustCompile(`^[0-9a-f]{64}$`)

func goodValue(s string) bool {
	return len(s) <= 300 && (containerValue.MatchString(s) || serverValue.MatchString(s) || pathValue.MatchString(s) && !slices.Contains(strings.Split(s, "/"), ".."))
}

const (
	maxValues = 500 // of one list
	perRun    = 50  // values in one command line
)

// fill puts values into a command: every word with {each} is repeated for each of them.
func fill(run string, values []string) string {
	words := []string{}
	for _, w := range strings.Split(run, " ") {
		if !strings.Contains(w, "{each}") {
			words = append(words, w)
			continue
		}
		for _, v := range values {
			words = append(words, strings.ReplaceAll(w, "{each}", v))
		}
	}
	return strings.Join(words, " ")
}

var (
	modules  []*Module
	schemaMu sync.Mutex
	compiled *jsonschema.Schema
)

func schema() *jsonschema.Schema {
	schemaMu.Lock()
	defer schemaMu.Unlock()
	if compiled == nil {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
		if err != nil {
			panic(err)
		}
		c := jsonschema.NewCompiler()
		if err := c.AddResource("module.schema.json", doc); err != nil {
			panic(err)
		}
		compiled = c.MustCompile("module.schema.json")
	}
	return compiled
}

// parseManifest checks a manifest against the schema and what a schema cannot say.
func parseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return m, err
	}
	if err := schema().Validate(doc); err != nil {
		return m, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, err
	}
	seen := map[string]bool{}
	for _, c := range m.Commands {
		if seen[c.ID] {
			return m, fmt.Errorf("command %s declared twice", c.ID)
		}
		for _, before := range []string{c.After, c.With} {
			if before != "" && !seen[before] {
				return m, fmt.Errorf("command %s: %s must come before it", c.ID, before)
			}
		}
		if (c.Each != "") != strings.Contains(c.Run, "{each}") || c.Single && c.Each == "" {
			return m, fmt.Errorf("command %s: {each} needs a list, and a list {each}", c.ID)
		}
		if c.Each != "" && c.System == "Windows" && !c.Single {
			return m, fmt.Errorf("command %s: on Windows one value at a time", c.ID)
		}
		// with changing paths there is no exact rule for sudo anyway
		if c.Root && c.Each == "" && c.System != "Windows" && strings.ContainsAny(c.Run, "'\"|") {
			return m, fmt.Errorf("command %s: commands for root must be simple enough for a sudo rule", c.ID)
		}
		seen[c.ID] = true
	}
	fields := map[string]bool{}
	for _, f := range m.Fields {
		if fields[f.ID] {
			return m, fmt.Errorf("field %s declared twice", f.ID)
		}
		fields[f.ID] = true
		for _, id := range f.From {
			if !seen[id] {
				return m, fmt.Errorf("field %s: unknown command %s", f.ID, id)
			}
		}
		if (f.Type == "table") != (len(f.Columns) > 0) {
			return m, fmt.Errorf("field %s: exactly tables have columns", f.ID)
		}
		if (f.Type == "choice") != (len(f.Options) > 0) {
			return m, fmt.Errorf("field %s: exactly choices have options", f.ID)
		}
		for _, c := range f.Columns {
			if c.Type == "table" {
				return m, fmt.Errorf("field %s: no table inside a table", f.ID)
			}
			if (c.Type == "choice") != (len(c.Options) > 0) {
				return m, fmt.Errorf("column %s: exactly choices have options", c.ID)
			}
		}
	}
	return m, nil
}

// The modules in the order they run and are shown. The first finds out what
// the host is.
func init() {
	register(systemManifest, parseSystem, nil)
	register(updatesManifest, parseUpdates, nil)
	register(packagesManifest, parsePackages, nil)
	register(accessManifest, parseAccess, accessLists)
	register(servicesManifest, parseServices, nil)
	register(webManifest, parseWeb, webLists)
	register(wordpressManifest, parseWordPress, wordpressLists)
	modules[len(modules)-1].digest = wordpressDigest
	register(containersManifest, parseContainers, containerLists)
	modules[len(modules)-1].digest = containerDigests()
	register(containerWebManifest, parseContainerWeb, containerWebLists)
	modules[len(modules)-1].digest = containerWebDigests()
	register(filesManifest, nil, Lists{"sums": nothing, "plain": nothing}) // reads the watched folders, see Check.folders
	register(backupsManifest, parseBackups, nil)
	register(backupFilesManifest, nil, Lists{"files": nothing, "folders": nothing}) // looks into the places with backups, see ReadBackups
	register(textsManifest, nil, Lists{"texts": nothing})                           // reads folders that are a source, see ReadTexts
}

func nothing(map[string]string, Env) []string { return nil }

// register adds a module; an invalid manifest stops the program at start.
func register(raw []byte, parse Parse, lists Lists) {
	m, err := parseManifest(raw)
	if err != nil {
		panic(fmt.Sprintf("check module: %v", err))
	}
	if slices.ContainsFunc(modules, func(o *Module) bool { return o.ID == m.ID }) {
		panic("check module registered twice: " + m.ID)
	}
	for i, c := range m.Commands {
		m.Commands[i].Sudo = sudoRules(c)
		if c.Each != "" && lists[c.Each] == nil {
			panic("check module " + m.ID + ": no list " + c.Each)
		}
	}
	modules = append(modules, &Module{Manifest: m, parse: parse, lists: lists})
}

// Find returns the module with this id, nil if there is none.
func Find(id string) *Module {
	if i := slices.IndexFunc(modules, func(m *Module) bool { return m.ID == id }); i >= 0 {
		return modules[i]
	}
	return nil
}

// Manifests lists what all modules do, for the page that shows it.
func Manifests() []Manifest {
	out := []Manifest{}
	for _, m := range modules {
		out = append(out, m.Manifest)
	}
	return out
}

// Order is a command that may be executed: only this package can make one,
// from a manifest and values of the strict form.
type Order struct {
	cmd    Command
	module string
	values []string
	watch  *Watch
	backup *backupLook
}

// Command is what to execute, with the values in place.
func (o Order) Command() Command { return o.cmd }

func (m *Module) order(id string, values ...string) (Order, error) {
	i := slices.IndexFunc(m.Commands, func(c Command) bool { return c.ID == id })
	if i < 0 {
		return Order{}, errors.New("probe: command " + m.ID + "/" + id + " is not registered")
	}
	cmd := m.Commands[i]
	if cmd.Each != "" {
		if len(values) == 0 || slices.ContainsFunc(values, func(v string) bool { return !goodValue(v) }) {
			return Order{}, errors.New("probe: command " + m.ID + "/" + id + ": bad value")
		}
		cmd.Run = fill(cmd.Run, values)
	}
	return Order{cmd: cmd, module: m.ID, values: values}, nil
}

// Recipe says which command of which module an order is. Another program with
// the same manifests can make the order from it, but nothing else.
type Recipe struct {
	Module  string      `json:"module"`
	Command string      `json:"command"`
	Values  []string    `json:"values,omitempty"`
	Watch   *Watch      `json:"watch,omitempty"`
	Backup  *backupLook `json:"backup,omitempty"`
	Sum     string      `json:"sum"` // of the command as it is to be executed
}

// OldProgram is the reason when an outpost has other manifests than the
// collector and so does not know a command, or knows it differently.
const OldProgram = "old_program"

func (c Command) sum() string {
	b, _ := json.Marshal(c) // texts, numbers and lists of texts: cannot fail
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Recipe of the order.
func (o Order) Recipe() Recipe {
	return Recipe{Module: o.module, Command: o.cmd.ID, Values: o.values, Watch: o.watch, Backup: o.backup, Sum: o.cmd.sum()}
}

// Order makes the order again, from the manifests of this program and with all
// their checks. false: this program does not have exactly this command.
func (r Recipe) Order() (Order, bool) {
	m := Find(r.Module)
	if m == nil {
		return Order{}, false
	}
	i := slices.IndexFunc(m.Commands, func(c Command) bool { return c.ID == r.Command })
	if i < 0 {
		return Order{}, false
	}
	var o Order
	var err error
	switch {
	case r.Backup != nil && m.ID == "backup_files":
		o, err = m.orderBackup(m.Commands[i], *r.Backup)
	case r.Watch != nil && m.parse == nil && m.ID != "backup_files":
		o, err = m.orderFolder(m.Commands[i], *r.Watch)
	default:
		o, err = m.order(r.Command, r.Values...)
	}
	return o, err == nil && o.cmd.sum() == r.Sum
}

// Clean makes text of a host safe to keep: valid UTF-8, no control
// characters, at most n characters.
func Clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

// Report is a result as a helper sends it.
type Report struct {
	Module string                     `json:"module"`
	Values map[string]json.RawMessage `json:"values"`
	Unread map[string]string          `json:"unread"`
}

var reasons = []string{"needs_root", "part_root", "denied", "failed", "timeout", "too_large", "incomplete"}

// Result checks a report like the answers of a host: only fields of the
// manifest, in their type, and reasons that exist.
func (r Report) Result() (Result, bool) {
	m := Find(r.Module)
	if m == nil {
		return Result{}, false
	}
	v := Values{}
	for _, f := range m.Fields {
		raw, there := r.Values[f.ID]
		if !there {
			continue
		}
		if f.Type != "table" {
			x, ok := plain(raw)
			if !ok {
				return Result{}, false
			}
			v[f.ID] = x
			continue
		}
		var in []map[string]json.RawMessage
		if json.Unmarshal(raw, &in) != nil || in == nil {
			return Result{}, false
		}
		rows := make([]Row, 0, len(in))
		for _, r := range in {
			row := Row{}
			for _, c := range f.Columns {
				if raw, there := r[c.ID]; there {
					x, ok := plain(raw)
					if !ok {
						return Result{}, false
					}
					row[c.ID] = x
				}
			}
			rows = append(rows, row)
		}
		v[f.ID] = rows
	}
	unread := map[string]string{}
	for _, f := range m.Fields {
		if reason, there := r.Unread[f.ID]; there {
			if !slices.Contains(reasons, reason) {
				return Result{}, false
			}
			unread[f.ID] = reason
		}
	}
	return Result{Module: m.ID, Values: m.check(v), Unread: unread}, true
}

// plain is a text or a whole number.
func plain(raw json.RawMessage) (any, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil && len(raw) > 0 && raw[0] == '"' {
		return s, true
	}
	var n int64
	err := json.Unmarshal(raw, &n)
	return n, err == nil && string(raw) != "null"
}

const (
	maxText = 500  // characters of one value
	maxRows = 2000 // rows of one table
	// packages of all containers of a server
	maxQuiet = 200_000
)

// check keeps only what the manifest declares, in the declared type.
func (m *Module) check(v Values) Values {
	out := Values{}
	for _, f := range m.Fields {
		val, ok := v[f.ID]
		if !ok {
			continue
		}
		if f.Type != "table" {
			if val, ok = typed(f.Type, f.Options, val); ok {
				out[f.ID] = val
			}
			continue
		}
		in, ok := val.([]Row)
		if !ok {
			continue
		}
		rows, limit := []Row{}, maxRows
		if f.Quiet {
			limit = maxQuiet
		}
		for _, r := range in[:min(len(in), limit)] {
			row := Row{}
			for _, c := range f.Columns {
				if x, ok := typed(c.Type, c.Options, r[c.ID]); ok {
					row[c.ID] = x
				}
			}
			rows = append(rows, row)
		}
		out[f.ID] = rows
	}
	return out
}

func typed(kind string, options []Option, v any) (any, bool) {
	switch x := v.(type) {
	case string:
		if kind == "choice" {
			return x, slices.ContainsFunc(options, func(o Option) bool { return o.ID == x })
		}
		x = Clean(x, maxText)
		return x, kind == "text" && x != ""
	case int64:
		return x, kind != "text" && kind != "choice"
	}
	return nil, false
}
