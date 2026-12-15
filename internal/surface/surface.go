// Package surface reads a CLI's commands and flags from its own help text.
package surface

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Flag is one flag as a command's help describes it.
type Flag struct {
	Name   string `json:"name"`
	Short  string `json:"short,omitempty"`
	Type   string `json:"type,omitempty"`
	Global bool   `json:"global,omitempty"`
}

// Command is one command as its help describes it.
type Command struct {
	Path  string          `json:"path"`
	Usage string          `json:"usage"`
	Flags map[string]Flag `json:"flags"`
	Help  string          `json:"-"`
	// Unread is set when the command is listed but its help could not be read.
	Unread bool `json:"unread,omitempty"`
	// Odd holds the lines that look like a command or a flag but could not be
	// read as one.
	Odd []string `json:"odd,omitempty"`
}

const maxDepth = 8

// ErrUnread means a command gave no help to read.
var ErrUnread = errors.New("no help to read")

var (
	header     = regexp.MustCompile(`^(\S.*):\s*$`)
	flagLine   = regexp.MustCompile(`^\s+(?:(-\w), )?(--[\w][\w.-]*)(?:[ =](\S+(?: \S+)*))?(?:\s{2,}.*)?$`)
	entryStart = regexp.MustCompile(`^ {2,4}\S`)
	flagStart  = regexp.MustCompile(`^ {1,6}-`)
	listLine   = regexp.MustCompile(`^ {2,4}[a-z0-9][\w:-]*\*? {2,}\S`)
	commands   = regexp.MustCompile(`\bcommands\b`)
	childLine  = regexp.MustCompile(`^\s{2,4}([a-z0-9][\w:-]*)\*?(?:, \S+)*(?:\s{2,}.*)?$`)
)

// Walk visits every command the help lists, starting at the root, whose path is "".
// help returns the text that "<tool> <path> --help" prints, or ErrUnread.
func Walk(help func(path []string) (string, error)) (map[string]Command, error) {
	out := map[string]Command{}
	tool := ""
	var visit func(path []string, parent string) error
	visit = func(path []string, parent string) error {
		text, err := help(path)
		if errors.Is(err, ErrUnread) && len(path) > 0 {
			name := strings.Join(path, " ")
			out[name] = Command{Path: name, Unread: true}
			return nil
		}
		if err != nil {
			return err
		}
		// A name that is a help topic, not a command, gets its parent's help back.
		if len(path) > 0 && text == parent {
			return nil
		}
		c, children := parse(text)
		c.Path = strings.Join(path, " ")
		if len(path) == 0 {
			tool, _, _ = strings.Cut(c.Usage, " ")
		}
		// A list under a title of the author's own may hold commands. Their help says.
		odd := c.Odd
		c.Odd = nil
		for _, line := range odd {
			name := strings.TrimRight(strings.Fields(line)[0], "*")
			full := append(slices.Clone(path), name)
			if childLine.MatchString("  "+line) && len(path) < maxDepth && !slices.Contains(children, name) {
				if text, err := help(full); err == nil && Names(text, tool, strings.Join(full, " ")) {
					children = append(children, name)
					continue
				} else if err != nil && !errors.Is(err, ErrUnread) {
					return err
				}
			}
			c.Odd = append(c.Odd, line)
		}
		out[c.Path] = c
		if len(path) == maxDepth {
			return nil
		}
		for _, child := range children {
			if child == "help" || child == "completion" {
				continue
			}
			if err := visit(append(slices.Clone(path), child), text); err != nil {
				return err
			}
		}
		return nil
	}
	return out, visit(nil, "")
}

func parse(help string) (Command, []string) {
	c := Command{Flags: map[string]Flag{}, Help: help}
	var children []string
	section := ""
	for _, line := range strings.Split(help, "\n") {
		if m := header.FindStringSubmatch(line); m != nil {
			section = strings.ToLower(m[1])
			continue
		}
		if usage, ok := strings.CutPrefix(line, "Usage: "); ok && c.Usage == "" {
			c.Usage = strings.TrimSpace(usage)
			continue
		}
		switch {
		case section == "usage":
			if c.Usage == "" {
				c.Usage = strings.TrimSpace(line)
			}
		case commands.MatchString(section):
			if m := childLine.FindStringSubmatch(line); m != nil {
				children = append(children, m[1])
			} else if entryStart.MatchString(line) {
				c.Odd = append(c.Odd, strings.TrimSpace(line))
			}
		case strings.HasSuffix(section, "flags"), strings.HasSuffix(section, "options"):
			m := flagLine.FindStringSubmatch(line)
			switch {
			case m != nil && m[2] != "--help":
				c.Flags[m[2]] = Flag{Name: m[2], Short: m[1], Type: m[3], Global: strings.HasPrefix(section, "global")}
			case m == nil && flagStart.MatchString(line):
				c.Odd = append(c.Odd, strings.TrimSpace(line))
			}
		case listLine.MatchString(line):
			c.Odd = append(c.Odd, strings.TrimSpace(line))
		}
	}
	return c, children
}

// Names reports whether help text belongs to the command at path, not to a parent.
func Names(help, tool, path string) bool {
	c, _ := parse(help)
	want := tool + " " + path
	return c.Usage == want || strings.HasPrefix(c.Usage, want+" ")
}
