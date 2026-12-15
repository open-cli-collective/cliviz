// Package samples finds the commands a CLI's help and documentation tell people to run.
package samples

import (
	"errors"
	"regexp"
	"strings"
)

// Sample is one documented command, without the tool's name.
type Sample struct {
	Args   []string `json:"args"`
	Source string   `json:"source"`
}

// Key identifies the command, whatever file it came from.
func (s Sample) Key() string { return strings.Join(s.Args, "\x00") }

var (
	inline     = regexp.MustCompile("`([^`\n]+)`")
	operator   = regexp.MustCompile(`\||;|&&`)
	fence      = regexp.MustCompile("^\\s*(```+|~~~+)")
	assignment = regexp.MustCompile(`^[A-Za-z_]\w*=`)
	optional   = regexp.MustCompile(`^\[.*\]$`)
	hole       = regexp.MustCompile(`^<[\w][\w .,:/|-]*>`)
)

// FromHelp finds commands on the indented lines of help text.
func FromHelp(tool, text, source string) []Sample {
	var out []Sample
	for _, line := range joined(text) {
		if strings.TrimLeft(line, " \t") == line {
			continue
		}
		out = append(out, fromLine(tool, line, source)...)
	}
	return out
}

// FromMarkdown finds commands in fenced blocks and inline code.
func FromMarkdown(tool, text, source string) []Sample {
	var out []Sample
	open := ""
	for _, line := range joined(text) {
		if m := fence.FindStringSubmatch(line); m != nil {
			switch {
			case open == "":
				open = m[1]
			case strings.HasPrefix(m[1], open):
				open = ""
			}
			continue
		}
		if open != "" {
			out = append(out, fromLine(tool, line, source)...)
			continue
		}
		for _, m := range inline.FindAllStringSubmatch(line, -1) {
			out = append(out, fromLine(tool, m[1], source)...)
		}
	}
	return out
}

// joined splits text into lines, with backslash continuations put back together.
func joined(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Split(regexp.MustCompile(`\\\n\s*`).ReplaceAllString(text, " "), "\n")
}

func fromLine(tool, line, source string) []Sample {
	line = strings.TrimPrefix(strings.TrimSpace(line), "$ ")
	var out []Sample
	for _, words := range split(line) {
		for len(words) > 0 && assignment.MatchString(words[0]) {
			words = words[1:]
		}
		if len(words) < 2 || words[0] != tool {
			continue
		}
		args, ok := usable(words[1:])
		if ok {
			out = append(out, Sample{Args: args, Source: source})
		}
	}
	return out
}

// usable drops optional parts, and rejects synopses that are not commands to type.
func usable(words []string) ([]string, bool) {
	var args []string
	for _, w := range words {
		switch {
		case w == "[flags]" || w == "[command]" || w == "[options]" || strings.Contains(w, "...") || strings.Contains(w, "…"):
			return nil, false
		case optional.MatchString(w) && !strings.ContainsAny(w, `"{`):
			continue
		}
		args = append(args, w)
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "<") {
		return nil, false
	}
	return args, true
}

// Words splits one command line into words, as a shell would.
func Words(line string) ([]string, error) {
	cmds := split(line)
	if len(cmds) != 1 {
		return nil, errors.New("not one plain command: check the quotes, and leave out pipes and substitutions")
	}
	return cmds[0], nil
}

// split breaks a shell line into the words of each command on it. A line that
// needs a shell to expand it, or whose quotes do not close, yields nothing.
func split(line string) [][]string {
	var cmds [][]string
	var words []string
	var word strings.Builder
	started := false
	endWord := func() {
		if started {
			words = append(words, word.String())
		}
		word.Reset()
		started = false
	}
	endCmd := func() {
		endWord()
		if len(words) > 0 {
			cmds = append(cmds, words)
		}
		words = nil
	}
	for i := 0; i < len(line); i++ {
		switch ch := line[i]; {
		case ch == ' ' || ch == '\t':
			endWord()
		case ch == '\'' || ch == '"':
			started = true
			end := i + 1
			for ; end < len(line) && line[end] != ch; end++ {
				if ch == '"' && line[end] == '\\' && end+1 < len(line) && strings.IndexByte(`"\$`, line[end+1]) >= 0 {
					end++
				} else if ch == '"' && strings.HasPrefix(line[end:], "$(") {
					return nil
				}
				word.WriteByte(line[end])
			}
			if end >= len(line) {
				return nil
			}
			i = end
		case ch == '\\' && i+1 < len(line):
			i++
			word.WriteByte(line[i])
			started = true
		case ch == '`' || strings.HasPrefix(line[i:], "$("):
			return nil
		case ch == '#' && !started:
			endCmd()
			return cmds
		case ch == '|' || ch == ';' || ch == '&':
			endCmd()
		case ch == '<' && hole.MatchString(line[i:]):
			m := hole.FindString(line[i:])
			word.WriteString(m)
			started = true
			i += len(m) - 1
		case ch == '<' || ch == '>':
			// The rest is a redirect's file name, up to the next command.
			if w := word.String(); w == "1" || w == "2" {
				word.Reset()
				started = false
			}
			endCmd()
			next := operator.FindStringIndex(line[i:])
			if next == nil {
				return cmds
			}
			i += next[0]
		default:
			word.WriteByte(ch)
			started = true
		}
	}
	endCmd()
	return cmds
}
