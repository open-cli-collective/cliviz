package samples

import (
	"slices"
	"strings"
	"testing"
)

func texts(list []Sample) []string {
	var out []string
	for _, s := range list {
		out = append(out, strings.Join(s.Args, "|"))
	}
	return out
}

func TestFromLine(t *testing.T) {
	for line, want := range map[string][]string{
		`$ tool send C1 "two words"`:              {"send|C1|two words"},
		`tool send 'it''s' a\ b`:                  {"send|its|a b"},
		`TOKEN=x tool list --all # note`:          {"list|--all"},
		`echo hi | tool send - && tool list a`:    {"send|-", "list|a"},
		`tool get <channel id> --out f > out.txt`: {"get|<channel id>|--out|f"},
		`tool get 2>/dev/null | tool put x`:       {"get", "put|x"},
		`tool a x > f && tool b y`:                {"a|x", "b|y"},
		`tool a 2>&1 && tool b`:                   {"a", "b"},
		`tool list [--all] [name]`:                {"list"},
		`tool send "$(cat f)"`:                    nil,
		`tool send "open`:                         nil,
		`tool list [flags]`:                       nil,
		`tool add a b...`:                         nil,
		`tool <command>`:                          nil,
		`tool`:                                    nil,
		`mytool list`:                             nil,
	} {
		if got := texts(fromLine("tool", line, "")); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", line, got, want)
		}
	}
}

func TestFromMarkdown(t *testing.T) {
	text := "Use `tool list` or run tool skip me.\n\n```sh\ntool send a \\\n  --to b\n# tool no\n```\n\n    tool indented prose\n"
	if got, want := texts(FromMarkdown("tool", text, "")), []string{"list", "send|a|--to|b"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFromHelp(t *testing.T) {
	text := "tool does things\n\nUsage:\n  tool list [flags]\n\nExamples:\n  tool list --all\n"
	if got, want := texts(FromHelp("tool", text, "")), []string{"list|--all"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWords(t *testing.T) {
	if got, err := Words(`config set name "my team"`); err != nil || !slices.Equal(got, []string{"config", "set", "name", "my team"}) {
		t.Errorf("%q, %v", got, err)
	}
	for _, bad := range []string{"", `set "open`, "a | b", "set $(whoami)"} {
		if _, err := Words(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
