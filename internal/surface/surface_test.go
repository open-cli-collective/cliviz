package surface

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

const root = `A tool.

Usage:
  tool [command]

Core Commands:
  items       Work with items
  topic       A help topic

Additional Commands:
  help        Help about any command
  completion  Generate completion

Flags:
  -h, --help             help for tool
      --profile string   Account to use
  -v, --verbose          Say more
`

const items = `Work with items

Usage:
  tool items <id> [flags]

Flags:
      --limit int   Most to list (default 20)

Global Flags:
      --profile string   Account to use
`

func TestWalk(t *testing.T) {
	got, err := Walk(func(path []string) (string, error) {
		if strings.Join(path, " ") == "items" {
			return items, nil
		}
		return root, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if paths := slices.Sorted(maps.Keys(got)); !slices.Equal(paths, []string{"", "items"}) {
		t.Fatalf("commands %q", paths)
	}
	if f := got[""].Flags; len(f) != 2 || f["--verbose"] != (Flag{Name: "--verbose", Short: "-v"}) || f["--profile"].Type != "string" {
		t.Errorf("root flags %+v", f)
	}
	c := got["items"]
	if c.Usage != "tool items <id> [flags]" || c.Flags["--limit"].Type != "int" || c.Flags["--limit"].Global || !c.Flags["--profile"].Global {
		t.Errorf("items %+v", c)
	}
}

func TestNames(t *testing.T) {
	if !Names(items, "tool", "items") || Names(root, "tool", "items") || Names(items, "tool", "item") {
		t.Error("help text attributed to the wrong command")
	}
}

func TestWalkKeepsACommandWhoseHelpIsMissing(t *testing.T) {
	got, err := Walk(func(path []string) (string, error) {
		if len(path) > 0 {
			return "", ErrUnread
		}
		return root, nil
	})
	if err != nil || !got["items"].Unread {
		t.Errorf("%v, %+v", err, got)
	}
}

func TestParseReadsOtherCobraLayouts(t *testing.T) {
	c, children := parse("A tool.\n\nBasic Commands (Beginner):\n  create   Make one\n  Deploy   Ship it\n\nMore:\n  hidden-away   Not in a list we know\n\nFlags:\n      --set key=value pairs   Set it\n  -q                          Say less\n")
	if !slices.Equal(children, []string{"create"}) || c.Flags["--set"].Type != "key=value pairs" {
		t.Errorf("children %q, flags %+v", children, c.Flags)
	}
	if len(c.Odd) != 3 || !strings.HasPrefix(c.Odd[0], "Deploy") || !strings.HasPrefix(c.Odd[1], "hidden-away") || !strings.HasPrefix(c.Odd[2], "-q") {
		t.Errorf("odd lines %q", c.Odd)
	}
}

func TestWalkFindsCommandsUnderAnyTitle(t *testing.T) {
	top := "Usage:\n  tool [command]\n\nManage items:\n  items   Work with items\n\nExit codes:\n  0   Fine\n"
	got, err := Walk(func(path []string) (string, error) {
		if strings.Join(path, " ") == "items" {
			return items, nil
		}
		return top, nil
	})
	if err != nil || len(got) != 2 || got["items"].Flags["--limit"].Type != "int" || !slices.Equal(got[""].Odd, []string{"0   Fine"}) {
		t.Errorf("%v, %+v", err, got)
	}
}
