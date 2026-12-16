// Package compare works out what differs between two builds of a CLI.
package compare

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/open-cli-collective/cliviz/internal/samples"
	"github.com/open-cli-collective/cliviz/internal/sandbox"
	"github.com/open-cli-collective/cliviz/internal/surface"
)

// Side is one build of the CLI, and what its commit documents.
type Side struct {
	Run      func(ctx context.Context, args []string) (sandbox.Result, error)
	Commands map[string]surface.Command
	Samples  []samples.Sample
}

// Report is everything the card is drawn from.
type Report struct {
	Tool    string   `json:"tool"`
	Title   string   `json:"title,omitempty"`
	Base    string   `json:"base"`
	Head    string   `json:"head"`
	Added   []Change `json:"added"`
	Removed []Change `json:"removed"`
	Changed []Change `json:"changed"`
	// Hidden still works but is no longer listed in help.
	Hidden []Change `json:"hidden"`
	Tries  []Try    `json:"tries"`
	Notes  []string `json:"notes,omitempty"`
	// Partial is set when some help could not be read, so a difference may be missing.
	Partial bool `json:"partial,omitempty"`
}

// Change is one command or flag. Flag is empty when the whole command changed.
type Change struct {
	Path   string `json:"path"`
	Flag   string `json:"flag,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// Outcome says how a documented command fares with the change.
type Outcome string

// The outcomes. Only commands that both sides accept can have different output.
const (
	Works        Outcome = "works"
	Output       Outcome = "output differs"
	Breaks       Outcome = "stops working"
	Fixed        Outcome = "starts working"
	NewlyRefused Outcome = "newly documented, does not exist"
	New          Outcome = "newly documented, accepted"
	Unfinished   Outcome = "did not finish with the change"
	NowRefused   Outcome = "did not finish before, refused with the change"
	Unknown      Outcome = "did not finish, not because of the change"
	NeverWorked  Outcome = "refused, not because of the change"
)

// Outcomes lists every outcome.
var Outcomes = []Outcome{Works, Output, Breaks, Fixed, NewlyRefused, New, Unfinished, NowRefused, Unknown, NeverWorked}

// Try is one documented command run on both builds.
type Try struct {
	samples.Sample
	Group   string         `json:"group"`
	Outcome Outcome        `json:"outcome"`
	Before  sandbox.Result `json:"before"`
	After   sandbox.Result `json:"after"`
}

// refusal matches the other messages argument parsers print for a command line
// they reject. What does not exist is in absent.
var refusal = regexp.MustCompile(`(?i)required flag|missing required|accepts (at most |between )?\d+ .*arg|requires (at least|exactly|at most) \d+|flag needs an argument|invalid argument|has been removed`)

// absent matches the refusals that mean a command or flag does not exist.
var absent = regexp.MustCompile(`(?i)(unknown|unrecognized|no such) (sub)?(command|shorthand flag|flag|option|argument)s?\b|unexpected argument|flag provided but not defined`)

// Refused reports whether the CLI rejected the command line itself, as opposed
// to accepting it and then failing for want of a network or an account.
func Refused(r sandbox.Result) bool {
	if r.TimedOut || r.Exit == 0 {
		return false
	}
	return r.Exit == 2 || absent.MatchString(r.Stderr) || absent.MatchString(r.Stdout) || refusal.MatchString(r.Stderr) || refusal.MatchString(r.Stdout)
}

// Failure is why a setup step did not work, or "".
func Failure(r sandbox.Result) string {
	if r.Exit == 0 && !r.TimedOut {
		return ""
	}
	return Reason(r)
}

// Help is the text a command printed for --help. The second result is false when
// there is nothing to read. Some CLIs exit with a failure after printing help,
// which is accepted below the root.
func Help(r sandbox.Result, root bool) (string, bool) {
	if r.TimedOut || strings.TrimSpace(r.Stdout) == "" || root && r.Exit != 0 {
		return "", false
	}
	return r.Stdout, true
}

// Reason is the line that says why a run failed.
func Reason(r sandbox.Result) string {
	if r.TimedOut {
		return "did not finish"
	}
	text := r.Stderr
	if strings.TrimSpace(text) == "" {
		text = r.Stdout
	}
	first := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if first == "" {
			first = line
		}
		if refusal.MatchString(line) || absent.MatchString(line) {
			first = line
			break
		}
	}
	for _, prefix := range []string{"Error: ", "error: "} {
		first = strings.TrimPrefix(first, prefix)
	}
	if first == "" {
		return fmt.Sprintf("exit code %d, no message", r.Exit)
	}
	return first
}

// unsure notes something that could not be compared, so that the headline does not
// claim there is no difference.
func (r *Report) unsure(format string, args ...any) {
	r.Partial = true
	r.Notes = append(r.Notes, fmt.Sprintf(format, args...))
}

// Surface fills in the commands and flags that differ.
func Surface(ctx context.Context, r *Report, base, head Side) error {
	for _, path := range slices.Sorted(maps.Keys(base.Commands)) {
		b := base.Commands[path]
		h, ok := head.Commands[path]
		if unread(head.Commands, path) {
			continue
		}
		if b.Unread || h.Unread {
			r.unsure("Could not read the help of %q, so it was not compared.", r.Tool+" "+path)
			continue
		}
		if !ok {
			res, err := head.Run(ctx, append(strings.Fields(path), "--help"))
			if err != nil {
				return err
			}
			c := Change{Path: path, Before: b.Usage}
			if parent(base.Commands, path) {
				continue
			}
			if res.TimedOut {
				r.unsure("Could not tell whether %q still works: its help did not finish.", r.Tool+" "+path)
				continue
			}
			if res.Exit == 0 && surface.Names(res.Stdout, r.Tool, path) {
				r.Hidden = append(r.Hidden, c)
			} else {
				r.Removed = append(r.Removed, c)
			}
			continue
		}
		if !slices.Equal(b.Odd, h.Odd) {
			r.unsure("Part of the help of %q changed in a layout that cliviz does not read.", strings.TrimSpace(r.Tool+" "+path))
		}
		if before, after := args(b.Usage), args(h.Usage); before != after {
			r.Changed = append(r.Changed, Change{Path: path, Before: before, After: after})
		}
		for _, name := range slices.Sorted(maps.Keys(b.Flags)) {
			bf := b.Flags[name]
			if bf.Global {
				continue
			}
			c := Change{Path: path, Flag: name, Before: describe(bf)}
			hf, ok := h.Flags[name]
			if ok {
				if c.After = describe(hf); differs(bf, hf) {
					r.Changed = append(r.Changed, c)
				}
				continue
			}
			known, finished, err := knows(ctx, head, path, name)
			if err != nil {
				return err
			}
			if !finished {
				r.unsure("Could not tell whether %q still works: its help did not finish.", strings.TrimSpace(r.Tool+" "+path)+" "+name)
				continue
			}
			if known {
				r.Hidden = append(r.Hidden, c)
			} else {
				r.Removed = append(r.Removed, c)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(h.Flags)) {
			if _, ok := b.Flags[name]; !ok && !h.Flags[name].Global {
				r.Added = append(r.Added, Change{Path: path, Flag: name, After: describe(h.Flags[name])})
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(head.Commands)) {
		if _, ok := base.Commands[path]; ok || unread(base.Commands, path) || parent(head.Commands, path) {
			continue
		}
		if head.Commands[path].Unread {
			r.unsure("%q is listed with this change, but its help could not be read.", r.Tool+" "+path)
			continue
		}
		r.Added = append(r.Added, Change{Path: path, After: head.Commands[path].Usage})
	}
	return nil
}

// unread reports whether a command is below one whose help could not be read, so
// that its absence says nothing.
func unread(commands map[string]surface.Command, path string) bool {
	for i, c := range path {
		if c == ' ' && commands[path[:i]].Unread {
			return true
		}
	}
	return false
}

// parent reports whether a command only groups others, which speak for it.
func parent(commands map[string]surface.Command, path string) bool {
	for other := range commands {
		if strings.HasPrefix(other, path+" ") {
			return true
		}
	}
	return false
}

// knows reports whether a build still parses a flag its help does not list.
// "--help" comes last so the command stops there instead of running.
func knows(ctx context.Context, s Side, path, flag string) (known, finished bool, err error) {
	res, err := s.Run(ctx, append(strings.Fields(path), flag+"=1", "--help"))
	if err != nil || res.TimedOut {
		return false, false, err
	}
	for _, line := range strings.Split(res.Stderr+"\n"+res.Stdout, "\n") {
		if absent.MatchString(line) && strings.Contains(line, strings.TrimLeft(flag, "-")) {
			return false, true, nil
		}
	}
	return true, true, nil
}

// valueTypes are the value names pflag prints by itself. Any other name is a
// placeholder the author chose, and renaming one changes nothing for a caller.
var valueTypes = strings.Fields("string strings stringArray int ints int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 float float32 float64 bools duration durations count ip ipNet bytesHex bytesBase64 stringToString stringToInt")

func differs(a, b surface.Flag) bool {
	if a.Short != b.Short || (a.Type == "") != (b.Type == "") {
		return true
	}
	return a.Type != b.Type && slices.Contains(valueTypes, a.Type) && slices.Contains(valueTypes, b.Type)
}

func args(usage string) string {
	return strings.TrimSpace(strings.NewReplacer("[flags]", "", "[command]", "").Replace(usage))
}

func describe(f surface.Flag) string {
	s := f.Name
	if f.Short != "" {
		s = f.Short + ", " + s
	}
	if f.Type != "" {
		s += " " + f.Type
	}
	return s
}

// Setup records the steps that were run before the commands. before and after
// hold why each step failed on that build, or "".
func (r *Report) Setup(steps, before, after []string) error {
	var onlyHead []string
	for i, step := range steps {
		command := r.Tool + " " + step
		switch {
		case before[i] != "" && after[i] != "":
			return fmt.Errorf("setup step %q failed on both builds: %s", step, after[i])
		case before[i] != "":
			onlyHead = append(onlyHead, command)
		case after[i] != "":
			r.Notes = append(r.Notes, fmt.Sprintf("The setup command %q does not work with this change: %s", command, after[i]))
		}
	}
	if len(onlyHead) > 0 {
		r.Notes = append(r.Notes, "Run first, and only possible with this change: "+strings.Join(onlyHead, "; ")+".")
	}
	return nil
}

// Try runs every documented command on both builds.
func (r *Report) Try(ctx context.Context, base, head Side, workers int) error {
	old, seen := map[string]bool{}, map[string]bool{}
	for _, s := range base.Samples {
		old[s.Key()] = true
	}
	var all []samples.Sample
	for _, s := range slices.Concat(base.Samples, head.Samples) {
		if !seen[s.Key()] {
			seen[s.Key()] = true
			all = append(all, s)
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r.Tries = make([]Try, len(all))
	next := make(chan int)
	var wg sync.WaitGroup
	for range max(workers, 1) {
		wg.Go(func() {
			for i := range next {
				t, err := r.try(ctx, all[i], old[all[i].Key()], base, head)
				if err != nil {
					cancel(err)
					continue
				}
				r.Tries[i] = t
			}
		})
	}
	for i := range all {
		next <- i
	}
	close(next)
	wg.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	slices.SortStableFunc(r.Tries, func(a, b Try) int {
		return cmp.Or(strings.Compare(a.Group, b.Group), slices.Compare(a.Args, b.Args))
	})
	return nil
}

func (r *Report) try(ctx context.Context, s samples.Sample, old bool, base, head Side) (Try, error) {
	t := Try{Sample: s, Group: group(s.Args, base.Commands, head.Commands)}
	var err error
	if t.Before, err = base.Run(ctx, s.Args); err != nil {
		return t, err
	}
	if t.After, err = head.Run(ctx, s.Args); err != nil {
		return t, err
	}
	before, after := !Refused(t.Before), !Refused(t.After)
	switch {
	case t.After.TimedOut && old && !t.Before.TimedOut && before:
		t.Outcome = Unfinished
	case t.Before.TimedOut && old && !after:
		t.Outcome = NowRefused
	case old && (t.Before.TimedOut || t.After.TimedOut):
		// What it did before is not known, or it was refused then and may be meant to keep running.
		t.Outcome = Unknown
	case !old && after:
		t.Outcome = New
	case !old && absent.MatchString(t.After.Stderr+t.After.Stdout):
		t.Outcome = NewlyRefused
	case !old:
		// A placeholder, or a command named without its arguments, is refused too,
		// and says nothing about whether the documentation is right.
		t.Outcome = NeverWorked
	case before && !after:
		t.Outcome = Breaks
	case !before && after:
		t.Outcome = Fixed
	case !before:
		t.Outcome = NeverWorked
	default:
		t.Outcome = Works
		bothHelp := help(t.Before) && help(t.After)
		if !bothHelp && r.differ(t.Before, t.After) {
			// A command whose output varies by itself says nothing about the change.
			again, err := base.Run(ctx, s.Args)
			if err != nil {
				return t, err
			}
			if !r.differ(t.Before, again) {
				t.Outcome = Output
			}
		}
	}
	return t, nil
}

// help reports whether a run only printed help, whose changes Surface covers.
func help(r sandbox.Result) bool {
	return r.Exit == 0 && regexp.MustCompile(`(?m)^Usage:`).MatchString(r.Stdout)
}

func (r *Report) differ(a, b sandbox.Result) bool {
	return a.Exit != b.Exit || r.Plain(a.Stdout) != r.Plain(b.Stdout) || r.Plain(a.Stderr) != r.Plain(b.Stderr)
}

// goVersion is the version Go gives a build of an untagged commit, after its commit is hidden.
var goVersion = regexp.MustCompile(`v\d+\.\d+\.\d+-(?:[\w.]+\.)?\d{14}-<commit>`)

var clock = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d)?(\.\d+)?(Z|[+-]\d\d:?\d\d)?`)

// Plain hides what differs between any two builds: their commits and the time.
func (r *Report) Plain(s string) string {
	for _, sha := range []string{r.Base, r.Head} {
		for n := len(sha); n >= 7; n-- {
			s = strings.ReplaceAll(s, sha[:n], "<commit>")
		}
	}
	s = goVersion.ReplaceAllString(s, "<commit>")
	return clock.ReplaceAllString(s, "<time>")
}

// group is the top-level command a sample uses, or "" when it uses none.
func group(args []string, sides ...map[string]surface.Command) string {
	for _, a := range args {
		for _, commands := range sides {
			if _, ok := commands[a]; ok && a != "" {
				return a
			}
		}
	}
	return ""
}

// Count is how many tries had any of the outcomes.
func (r *Report) Count(outcomes ...Outcome) int {
	n := 0
	for _, t := range r.Tries {
		if slices.Contains(outcomes, t.Outcome) {
			n++
		}
	}
	return n
}
