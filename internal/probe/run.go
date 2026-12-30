package probe

import (
	"context"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	askTime  = 3 * time.Minute // one module at most, without the commands for many values
	eachTime = 5 * time.Minute // such a command at most
	allTime  = 9 * time.Minute // all commands for many values of a module

	// CommandTime is how long one command may take.
	CommandTime = 30 * time.Second
	// MaxOutput is how much one command may answer, in bytes.
	MaxOutput = 1 << 20
	// MaxErrors is how much of its error output is looked at.
	MaxErrors = 8 << 10
)

// Runner executes one command on a host. An error means that the way to the
// host is broken; a command that did not work is an answer with a reason.
type Runner interface {
	Run(ctx context.Context, o Order) (Answer, error)
}

// Result of one module.
type Result struct {
	Module string            `json:"module"`
	Values Values            `json:"values"`
	Unread map[string]string `json:"unread"` // fields that could not be read (completely), with the reason
}

// Unsupported: the host did not even say what system it is.
type Unsupported struct{ Reason string }

func (e *Unsupported) Error() string { return "the system is not known" }

// Check is one check of a host.
type Check struct {
	Runner Runner
	// Clock is the time that counts, to see how far that of the host is off (nil: time.Now).
	Clock func() time.Time
	// Sums returns the official checksums of a WordPress version, nil if they are not known.
	Sums func(version, locale string) map[string]string
	// Plugins returns those of the plugins of wordpress.org that are known.
	Plugins func([]Plugin) map[Plugin]PluginFiles
	// Rests: this module has a break: it read not long ago, or nobody wants to know.
	Rests func(*Module) bool
	// Keep gets every result as soon as it is there.
	Keep func(Result) error
	// Watches are the folders whose files are compared, and KeepFolder gets what is in them.
	Watches    []Watch
	KeepFolder func(Folder) error
	// Texts are the folders with texts about servers, and KeepTexts gets what is in them.
	Texts     []string
	KeepTexts func(Texts) error
	// Backups are the places where backups turn up, and KeepBackup gets what is there.
	Backups    []Backup
	KeepBackup func(Backed) error
}

// Do lets all modules read, one after the other.
func (c Check) Do(ctx context.Context) error {
	if c.Clock == nil {
		c.Clock = time.Now
	}
	found := map[string]Values{}
	for _, m := range modules {
		if m.parse == nil {
			continue
		}
		if c.Rests(m) {
			continue
		}
		answers, env, err := m.ask(ctx, c.Runner, c.Clock, Env{Found: found, Sums: c.Sums, Plugins: c.Plugins})
		if err != nil {
			return err
		}
		env.Why = map[string]string{}
		for id, a := range answers {
			env.Why[id] = a.Reason
		}
		v := m.check(m.parse(worked(answers), env))
		found[m.ID] = v
		if os, _ := v["os_name"].(string); m.ID == "system" && os == "" {
			return &Unsupported{answers["uname"].Reason}
		}
		if err := c.Keep(Result{Module: m.ID, Values: v, Unread: m.unread(v, answers)}); err != nil {
			return err
		}
	}
	if err := ReadFolders(ctx, c.Runner, c.Watches, c.KeepFolder); err != nil {
		return err
	}
	if err := ReadBackups(ctx, c.Runner, c.Clock, c.Backups, c.KeepBackup); err != nil {
		return err
	}
	return ReadTexts(ctx, c.Runner, c.Texts, c.KeepTexts)
}

// Partial: something could not be read although the login has the rights for it.
func (r Result) Partial() bool {
	for _, reason := range r.Unread {
		if reason != "needs_root" && reason != "part_root" {
			return true
		}
	}
	return false
}

func (m *Module) unread(v Values, answers map[string]Answer) map[string]string {
	unread := map[string]string{}
	for _, f := range m.Fields {
		_, have := v[f.ID]
		for _, id := range f.From {
			switch r := answers[id].Reason; {
			case r == "part_root" && have:
				unread[f.ID] = r
			case r == "incomplete" && have, r != "" && r != "missing" && r != "incomplete" && r != "part_root" && !have:
				unread[f.ID] = r
			}
		}
	}
	return unread
}

// Env is what a parser knows besides the answers.
type Env struct {
	Now time.Time
	At  map[string]time.Time // when each command had answered
	// Found: what the modules before this one found in this check.
	Found map[string]Values
	// Sums are the official checksums of a WordPress version (nil: not known).
	Sums func(version, locale string) map[string]string
	// Plugins are the same for plugins (nil: not asked).
	Plugins func([]Plugin) map[Plugin]PluginFiles
	// Why is the reason for each command that ran, "" if it worked.
	Why map[string]string
}

// Answer of one command.
type Answer struct {
	Out    string
	Reason string // why it did not work; "" if it did; "incomplete": it answered, but not everything
}

// ask runs the commands of a module.
func (m *Module) ask(ctx context.Context, r Runner, clock func() time.Time, env Env) (map[string]Answer, Env, error) {
	out := map[string]Answer{}
	env.Now, env.At = clock(), map[string]time.Time{}
	end, last := time.Now().Add(askTime), time.Now().Add(allTime)
	system, skipped := "", map[string]bool{}
	for _, cmd := range m.Commands {
		if cmd.System != "" && cmd.System != system {
			continue
		}
		if a, ran := out[cmd.After]; ran && (a.Reason == "" || a.Reason == "missing" && cmd.Each != "") {
			skipped[cmd.ID] = true
			continue // for root there is nothing either
		}
		if skipped[cmd.After] { // the first way worked, no need for a third one
			skipped[cmd.ID] = true
			continue
		}
		if a, ran := out[cmd.With]; cmd.With != "" && (!ran || a.Reason != "" && !a.some()) {
			continue
		}
		a, err := Answer{Reason: "timeout"}, error(nil)
		switch {
		case cmd.Each != "":
			have := worked(out)
			var digest func(value, text string, complete bool) string
			if d := m.digest[cmd.ID]; d != nil {
				digest = func(value, text string, complete bool) string { return d(have, env, value, text, complete) }
			}
			a, err = m.runEach(ctx, r, cmd, m.lists[cmd.Each](have, env), digest, last)
		case time.Now().Before(end):
			a, err = m.run(ctx, r, cmd.ID)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, env, ctx.Err()
			}
			return nil, env, err
		}
		if cmd.ID == "uname" {
			system, _, _ = strings.Cut(strings.TrimSpace(a.Out), " ")
		}
		if before, ok := out[cmd.After]; ok && before.Reason == "incomplete" {
			switch a.Reason {
			case "": // the second way read it all
				out[cmd.After] = Answer{Reason: "missing", Out: before.Out}
			case "needs_root": // that is what is missing for the rest
				before.Reason = "part_root"
				out[cmd.After] = before
			}
		}
		out[cmd.ID], env.At[cmd.ID] = a, clock()
	}
	return out, env, nil
}

// firstWay is added to the id of a command whose incomplete answer was replaced
// by the one with the rights of root. That one may show less of a file,
// because rules for sudo keep its command as it is.
const firstWay = "/first"

func worked(answers map[string]Answer) map[string]string {
	out := map[string]string{}
	for id, a := range answers {
		if a.Reason == "" || a.some() {
			out[id] = a.Out
		} else if a.Reason == "missing" && a.Out != "" {
			out[id+firstWay] = a.Out
		}
	}
	return out
}

// some: a part of the answer is there.
func (a Answer) some() bool { return a.Reason == "incomplete" || a.Reason == "part_root" }

// mark starts the answer for one value when a command runs for each on its own.
const mark = "==> "

// run executes a command by its id in the manifest: the only way to do so.
func (m *Module) run(ctx context.Context, r Runner, id string, values ...string) (Answer, error) {
	o, err := m.order(id, values...)
	if err != nil {
		return Answer{}, err
	}
	return r.Run(ctx, o)
}

// runEach runs a command for a list of values. What worked for some of them
// is kept; the rest makes the answer incomplete.
func (m *Module) runEach(ctx context.Context, r Runner, cmd Command, values []string, digest func(value, text string, complete bool) string, last time.Time) (Answer, error) {
	size, total := perRun, 0
	if cmd.Single {
		size = 1
	}
	seen := map[string]bool{}
	values = slices.DeleteFunc(slices.Clone(values), func(v string) bool {
		skip := seen[v] || !goodValue(v)
		seen[v] = true
		return skip
	})
	sum, bad, good := strings.Builder{}, "", len(values) == 0
	if len(values) > maxValues {
		values, bad = values[:maxValues], "too_large"
	}
	end := time.Now().Add(eachTime)
	if last.Before(end) {
		end = last
	}
	for group := range slices.Chunk(values, size) {
		if time.Now().After(end) {
			bad = "timeout"
			break
		}
		a, err := m.run(ctx, r, cmd.ID, group...)
		if err != nil {
			return Answer{}, err
		}
		if a.Reason != "" && a.Reason != "missing" {
			bad = a.Reason
		}
		if a.Reason == "needs_root" {
			break
		}
		if a.Reason != "" && !a.some() {
			continue
		}
		good = true
		if digest != nil {
			a.Out = digest(group[0], a.Out, a.Reason == "")
		}
		if total += len(a.Out); total > MaxOutput*32 {
			bad = "too_large"
			break
		}
		if cmd.Single {
			sum.WriteString(mark + group[0] + "\n")
		}
		sum.WriteString(a.Out)
		if a.Out != "" && !strings.HasSuffix(a.Out, "\n") {
			sum.WriteString("\n")
		}
	}
	switch {
	case bad == "" && !good:
		return Answer{Reason: "missing"}, nil
	case bad != "" && good:
		bad = "incomplete"
	}
	return Answer{Out: sum.String(), Reason: bad}, nil
}

// blocks splits the answer of a command that ran for each value on its own.
func blocks(s string) map[string]string {
	out := map[string]string{}
	at := ""
	for l := range strings.Lines(s) {
		if v, ok := strings.CutPrefix(l, mark); ok {
			at = strings.TrimSpace(v)
			out[at] = ""
			continue
		}
		out[at] += l
	}
	return out
}

// Limit is how much the command may answer, in bytes.
func (c Command) Limit() int64 {
	if c.Large {
		return 16 * MaxOutput
	}
	return MaxOutput
}

// Time is how long the command may take.
func (c Command) Time() time.Duration {
	if c.Minutes > 0 {
		return time.Duration(c.Minutes) * time.Minute
	}
	return CommandTime
}

// Judge decides what the end of a command means: what it wrote and its exit code.
func Judge(cmd Command, out, errs string, code int) Answer {
	if int64(len(out)) > cmd.Limit() {
		return Answer{Reason: "too_large"}
	}
	if code == 0 {
		if cmd.Errors {
			out += errs
		}
		return Answer{Out: out}
	}
	errs = strings.ToLower(errs)
	if cmd.Optional { // what is not there is no problem, what cannot be read is
		left := ""
		for l := range strings.Lines(errs) {
			// "nice: 'find': no such file or directory" is a program that is missing, not a file
			if !strings.Contains(l, "no such file or directory") || cmd.Strict && !strings.Contains(l, "/") {
				left += l
			}
		}
		if errs != "" && left == "" && strings.TrimSpace(out) == "" {
			return Answer{Reason: "missing"}
		}
		errs = left
	}
	denied := strings.Contains(errs, "permission denied") || strings.Contains(errs, "not permitted")
	switch {
	case cmd.Nothing != 0 && code == cmd.Nothing && strings.TrimSpace(out+errs) == "":
		return Answer{}
	case strings.TrimSpace(out) != "" && strings.TrimSpace(errs) == "":
		return Answer{Out: out} // e.g. grep and systemd-detect-virt answer with an exit code, too
	case strings.TrimSpace(out) != "":
		return Answer{Out: out, Reason: "incomplete"}
	case cmd.Strict && code == 127 && strings.Contains(errs, "nice:"): // it runs already, so the rights are not the problem
		return Answer{Reason: "no_tool"}
	case denied, cmd.Root && (code == 127 || strings.Contains(errs, "sudo:") || strings.Contains(errs, "doas:") || strings.Contains(errs, "sorry, ")):
		return Answer{Reason: "denied"}
	case cmd.Optional && !cmd.Strict:
		return Answer{Reason: "missing"}
	}
	return Answer{Reason: "failed"}
}

// Same: no change worth the history.
func (f Field) Same(a, b any) bool {
	x, ok1 := a.(float64)
	y, ok2 := b.(float64)
	if ok1 && ok2 {
		return math.Abs(x-y) <= f.Tolerance
	}
	return reflect.DeepEqual(f.steady(a), f.steady(b))
}

// steady leaves out the columns that change all the time.
func (f Field) steady(v any) any {
	rows, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			return v
		}
		row = maps.Clone(row)
		for _, c := range f.Columns {
			if c.Volatile {
				delete(row, c.ID)
			}
		}
		out = append(out, row)
	}
	return out
}
