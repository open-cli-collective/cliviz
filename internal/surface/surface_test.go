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
