// Package report draws a comparison as a card for a pull request body.
package report

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/open-cli-collective/cliviz/internal/compare"
)

//go:embed card.html
var page string

var card = template.Must(template.New("card").Parse(page))

// Notes are what a person adds to the card.
type Notes struct {
	Headline  string     `json:"headline"`
	Decisions []Decision `json:"decisions"`
}

// Decision is something a reviewer has to accept or reject.
type Decision struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// ReadNotes reads a notes file. An empty path means no notes.
func ReadNotes(path string) (Notes, error) {
	var n Notes
	if path == "" {
		return n, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return n, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&n); err != nil {
		return n, fmt.Errorf("read %s: %w", path, err)
	}
	if d.More() {
		return n, fmt.Errorf("read %s: more than one value", path)
	}
	return n, nil
}

// listed is how many lines a list on the card holds before it is cut.
const listed = 12

// row counts one command group's tries, as slices so the template can range over them.
type row struct {
	Name               string
	Same, Lost, Gained []struct{}
}

// pair is one example of a difference, and how many other tries share it.
type pair struct {
	Command, Before, After string
	Also                   int
}

type list struct {
	Title, Class string
	Lines        []string
}

type view struct {
	*compare.Report
	Headline                      string
	Decisions                     []Decision
	AcceptedBefore, AcceptedAfter int
	Rows                          []row
	Unbroken                      []struct{} // every try, when none changed
	Breaks, Outputs               []pair
	MoreBreaks, MoreOutputs       int
	Lists                         []list
}

// Headline says the most important thing the change does.
func Headline(r *compare.Report) string {
	s := headline(r)
	if r.Partial && !strings.Contains(strings.ToLower(s), partial) {
		s += "; " + partial
	}
	return s
}

const partial = "some commands could not be compared"

func headline(r *compare.Report) string {
	before := r.Count(compare.Works, compare.Output, compare.Breaks)
	if n := r.Count(compare.Breaks); n > 0 {
		return fmt.Sprintf("%d of %s %s working", n, plural(before, "documented command"), verb(n, "stops", "stop"))
	}
	var parts []string
	count := func(changes []compare.Change, what string) {
		cmds := 0
		flags := map[string]bool{}
		for _, c := range changes {
			if c.Flag == "" {
				cmds++
			} else {
				flags[c.Flag] = true
			}
		}
		if cmds > 0 {
			parts = append(parts, plural(cmds, what+" command"))
		}
		if len(flags) > 0 {
			parts = append(parts, plural(len(flags), what+" flag"))
		}
	}
	count(r.Removed, "removed")
	count(r.Added, "new")
	count(r.Changed, "changed")
	count(r.Hidden, "hidden")
	if n := r.Count(compare.Output); n > 0 {
		parts = append(parts, plural(n, "documented command")+" with different output")
	}
	if len(parts) == 0 {
		parts = []string{"no change to commands or flags"}
		if r.Partial {
			parts = []string{partial}
		}
	}
	s := strings.Join(parts, ", ")
	missing := r.Count(compare.NewlyRefused)
	if missing > 0 {
		s += fmt.Sprintf("; %s %s not exist", plural(missing, "newly documented command"), verb(missing, "does", "do"))
	}
	refused, hung := r.Count(compare.NowRefused), r.Count(compare.Unfinished)
	if refused > 0 {
		s += fmt.Sprintf("; %s %s refused", plural(refused, "long-running documented command"), verb(refused, "is", "are"))
	}
	if hung > 0 {
		s += fmt.Sprintf("; %s no longer %s", plural(hung, "documented command"), verb(hung, "finishes", "finish"))
	}
	if before > 0 && missing+refused+hung == 0 {
		which := ""
		if r.Count(compare.Unknown) > 0 {
			which = " that finished before"
		}
		s += "; every documented command" + which + " is still accepted"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func build(r *compare.Report, notes Notes) view {
	v := view{Report: r, Decisions: notes.Decisions, Headline: cmp.Or(notes.Headline, Headline(r))}
	rows := map[string]*row{}
	var order []*row
	var fixed, hung, nowRefused, unsorted []string
	for _, t := range r.Tries {
		switch t.Outcome {
		case compare.New, compare.NewlyRefused, compare.NeverWorked, compare.Unknown:
			continue
		case compare.NowRefused:
			nowRefused = append(nowRefused, Command(r.Tool, t.Args)+": "+clip(compare.Reason(t.After), 140))
			continue
		case compare.Unfinished:
			hung = append(hung, Command(r.Tool, t.Args))
			continue
		case compare.Works, compare.Output, compare.Breaks:
		case compare.Fixed:
			fixed = append(fixed, Command(r.Tool, t.Args))
		default:
			unsorted = append(unsorted, Command(r.Tool, t.Args)+": "+string(t.Outcome))
			continue
		}
		g := rows[t.Group]
		if g == nil {
			g = &row{Name: cmp.Or(t.Group, r.Tool)}
			rows[t.Group] = g
			order = append(order, g)
		}
		switch t.Outcome {
		case compare.Breaks:
			g.Lost = append(g.Lost, struct{}{})
		case compare.Fixed:
			g.Gained = append(g.Gained, struct{}{})
		default:
			g.Same = append(g.Same, struct{}{})
		}
		if t.Outcome != compare.Fixed {
			v.AcceptedBefore++
		}
		if t.Outcome != compare.Breaks {
			v.AcceptedAfter++
		}
	}
	slices.SortStableFunc(order, func(a, b *row) int {
		return cmp.Or(len(b.Lost)-len(a.Lost), len(b.Same)-len(a.Same))
	})
	for _, g := range order {
		v.Rows = append(v.Rows, *g)
	}
	v.Breaks, v.MoreBreaks = pairs(r, compare.Breaks, 2)
	if len(v.Breaks) == 0 {
		v.Outputs, v.MoreOutputs = pairs(r, compare.Output, 3)
		if len(fixed) == 0 && len(v.Rows) > 0 {
			all := row{}
			for _, g := range v.Rows {
				all.Same = append(all.Same, g.Same...)
			}
			v.Unbroken, v.Rows = all.Same, nil
		}
	}
	refusals, more := pairs(r, compare.NewlyRefused, listed)
	var refused []string
	for _, p := range refusals {
		line := p.Command + ": " + clip(p.After, 140)
		if p.Also > 0 {
			line += fmt.Sprintf(" (and %d more)", p.Also)
		}
		refused = append(refused, line)
	}
	if more > 0 {
		refused = append(refused, fmt.Sprintf("and %d more reasons", more))
	}

	none := func(compare.Change) string { return "" }
	for _, l := range []list{
		{"Documented by this change, but does not exist", "bad", refused},
		{"Did not finish before, refused with this change", "bad", nowRefused},
		{"Did not finish with this change", "bad", hung},
		{"New", "add", lines(r, r.Added, func(c compare.Change) string {
			if c.Flag != "" {
				_, kind, _ := strings.Cut(c.After, c.Flag)
				return kind
			}
			return strings.TrimSuffix(strings.TrimPrefix(c.After, r.Tool+" "+c.Path), " [flags]")
		})},
		{"Gone", "del", lines(r, r.Removed, none)},
		{"Changed", "edit", lines(r, r.Changed, func(c compare.Change) string { return ": " + c.Before + " → " + c.After })},
		{"Still works, no longer in help", "edit", lines(r, r.Hidden, none)},
		{"Documented, and starts working", "add", fixed},
		{"Not sorted", "bad", unsorted}, // an outcome this package does not know
	} {
		if n := len(l.Lines); n > listed {
			l.Lines = append(l.Lines[:listed:listed], fmt.Sprintf("and %d more", n-listed))
		}
		if len(l.Lines) > 0 {
			v.Lists = append(v.Lists, l)
		}
	}
	return v
}

// lines writes one line per command, and one per flag with every command it applies to.
func lines(r *compare.Report, changes []compare.Change, suffix func(compare.Change) string) []string {
	type entry struct {
		compare.Change
		also int
	}
	at := map[compare.Change]int{}
	var entries []entry
	for _, c := range changes {
		key := c
		if c.Flag != "" {
			key.Path = ""
		}
		if i, ok := at[key]; ok {
			entries[i].also++
			continue
		}
		at[key] = len(entries)
		entries = append(entries, entry{c, 0})
	}
	var out []string
	for _, e := range entries {
		line := strings.TrimSpace(strings.TrimSpace(r.Tool+" "+e.Path)+" "+e.Flag) + suffix(e.Change)
		if e.also > 0 {
			line += fmt.Sprintf(" (and on %s)", plural(e.also, "more command"))
		}
		out = append(out, line)
	}
	return out
}

var quoted = regexp.MustCompile(`"[^"]*"|'[^']*'`)

// pairs picks one example for each distinct reason, most common first.
func pairs(r *compare.Report, want compare.Outcome, limit int) ([]pair, int) {
	byReason := map[string]*pair{}
	var order []*pair
	for _, t := range r.Tries {
		if t.Outcome != want {
			continue
		}
		before, after := "accepted", compare.Reason(t.After)
		if want == compare.Output {
			before, after = firstDifference(r, t)
		}
		key := quoted.ReplaceAllString(before+"\x00"+after, "")
		p := &pair{Command: clip(Command(r.Tool, t.Args), 160), Before: clip(before, 220), After: clip(after, 220)}
		if seen := byReason[key]; seen != nil {
			// The shortest command that has arguments says the most.
			if words := len(strings.Fields(seen.Command)); words < 4 && len(strings.Fields(p.Command)) > words {
				p.Also = seen.Also
				*seen = *p
			}
			seen.Also++
			continue
		}
		byReason[key] = p
		order = append(order, p)
	}
	slices.SortStableFunc(order, func(a, b *pair) int { return b.Also - a.Also })
	var out []pair
	for _, p := range order[:min(limit, len(order))] {
		out = append(out, *p)
	}
	return out, len(order) - len(out)
}

// firstDifference is the first line the two runs do not share.
func firstDifference(r *compare.Report, t compare.Try) (string, string) {
	const nothing = "(nothing)"
	for _, s := range [][2]string{{t.Before.Stdout, t.After.Stdout}, {t.Before.Stderr, t.After.Stderr}} {
		a, b := strings.Split(strings.TrimSpace(s[0]), "\n"), strings.Split(strings.TrimSpace(s[1]), "\n")
		for i := range max(len(a), len(b)) {
			x, y := "", ""
			if i < len(a) {
				x = strings.TrimSpace(a[i])
			}
			if i < len(b) {
				y = strings.TrimSpace(b[i])
			}
			if r.Plain(x) != r.Plain(y) {
				return cmp.Or(x, nothing), cmp.Or(y, nothing)
			}
		}
	}
	if t.Before.Exit == t.After.Exit {
		return "the same text", "the same text, spaced differently"
	}
	return fmt.Sprintf("exit code %d", t.Before.Exit), fmt.Sprintf("exit code %d", t.After.Exit)
}

var bare = regexp.MustCompile(`^[\w@%+=:,./<>-]+$`)

// Command writes a command as a person would type it.
func Command(tool string, args []string) string {
	words := []string{tool}
	for _, a := range args {
		if !bare.MatchString(a) {
			a = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ").Replace(a) + `"`
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

func verb(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func plural(n int, noun string) string {
	return fmt.Sprintf("%d %s", n, verb(n, noun, noun+"s"))
}

// Write puts report.html, diff.json and blurb.md in dir. images says whether PNG
// will add the card's images, which blurb.md shows.
func Write(dir string, r *compare.Report, notes Notes, images bool) error {
	if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a link, so the card was not written; name another directory with --out", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Images from an earlier run would show that run's card.
	for _, name := range []string{"card-light.png", "card-dark.png"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	v := build(r, notes)
	var html bytes.Buffer
	if err := card.Execute(&html, v); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	for name, body := range map[string][]byte{"report.html": html.Bytes(), "diff.json": append(data, '\n'), "blurb.md": []byte(blurb(v, images))} {
		if err := replace(dir, name, body); err != nil {
			return err
		}
	}
	return nil
}

// replace writes a file by renaming a new one into place. The compared change
// may have committed a link with this name, and writing through it would change
// a file somewhere else.
func replace(dir, name string, body []byte) error {
	f, err := os.CreateTemp(dir, ".cliviz-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	if err = errors.Join(err, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

// blurb is the text to put in a pull request, with the card as an image.
func blurb(v view, images bool) string {
	var b strings.Builder
	format := "**%s**\n"
	if images {
		format = "![%s](./card-light.png)\n"
	}
	fmt.Fprintf(&b, format, strings.NewReplacer("[", "(", "]", ")", "\n", " ").Replace(v.Headline))
	const fence = "````"
	plain := strings.NewReplacer(fence, "", "\n", " ")
	// Notes can quote what the CLI printed, so they are kept from being Markdown too.
	if len(v.Notes) > 0 {
		b.WriteString("\n" + fence + "text\n")
		for _, n := range v.Notes {
			b.WriteString(plain.Replace(n) + "\n")
		}
		b.WriteString(fence + "\n")
	}
	for _, s := range []struct {
		title  string
		want   compare.Outcome
		reason bool
	}{
		{"Documented commands that stop working", compare.Breaks, true},
		{"Documented by this change, but does not exist", compare.NewlyRefused, true},
		{"Documented commands that did not finish before and are refused with this change", compare.NowRefused, true},
		{"Documented commands that did not finish with this change", compare.Unfinished, false},
		{"Documented commands whose output differs", compare.Output, false},
	} {
		n := v.Count(s.want)
		if n == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n<details><summary>%s (%d)</summary>\n\n%stext\n", s.title, n, fence)
		for _, t := range v.Tries {
			if t.Outcome != s.want {
				continue
			}
			b.WriteString(plain.Replace(Command(v.Tool, t.Args)) + "\n")
			if s.reason {
				b.WriteString("    " + plain.Replace(compare.Reason(t.After)) + "\n")
			}
		}
		b.WriteString(fence + "\n\n</details>\n")
	}
	return b.String()
}
