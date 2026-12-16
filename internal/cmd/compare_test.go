package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-cli-collective/cliviz/internal/compare"
	"github.com/open-cli-collective/cliviz/internal/repo"
	"github.com/open-cli-collective/cliviz/internal/sandbox"
)

func TestMain(m *testing.M) {
	if code, ok := sandbox.Probe(os.Args[1:], os.Stdout); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
	if _, err := repo.Git(context.Background(), dir, args...); err != nil {
		t.Fatal(err)
	}
}

// fixture is a repository whose two commits hold testdata/base and testdata/head.
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "go.mod", "module example.com/tool\n\ngo 1.26\n")
	for _, side := range []string{"base", "head"} {
		for from, to := range map[string]string{"main.go.txt": "cmd/tool/main.go", "README.md": "README.md"} {
			text, err := os.ReadFile(filepath.Join("testdata", side, from))
			if err != nil {
				t.Fatal(err)
			}
			write(t, dir, to, string(text))
		}
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", side)
	}
	return dir
}

func needSandbox(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = sandbox.New(context.Background(), t.TempDir(), self)
	if errors.Is(err, sandbox.ErrUnavailable) && os.Getenv("CLIVIZ_REQUIRE_TOOLS") == "" {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestCompare(t *testing.T) {
	needSandbox(t)
	dir, out := fixture(t), t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Execute([]string{"compare", "--tool", "tool", "--repo", dir, "--base", "HEAD~1", "--out", out, "--no-png", "--env", "TOOL_READY=1"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if want := "1 of 5 documented commands stops working\n"; !strings.HasPrefix(stdout.String(), want) {
		t.Errorf("printed %q", stdout.String())
	}
	data, err := os.ReadFile(filepath.Join(out, "diff.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r compare.Report
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	got := map[string]compare.Outcome{}
	for _, try := range r.Tries {
		got[strings.Join(try.Args, " ")] = try.Outcome
	}
	for args, want := range map[string]compare.Outcome{
		"list --all":   compare.Breaks,       // the flag was removed
		"list --quiet": compare.Works,        // the flag was only hidden
		"clock":        compare.Works,        // its output differs on every run
		"greet Sam":    compare.Output,       // it says something else now
		"whoami":       compare.Works,        // it needs the network on both
		"list --wide":  compare.New,          // added with its documentation
		"list --tall":  compare.NewlyRefused, // documented, never added
		"list --nope":  compare.NeverWorked,
		"later":        compare.Fixed,
	} {
		if got[args] != want {
			t.Errorf("%s: got %q, want %q", args, got[args], want)
		}
	}
	names := func(list []compare.Change) string {
		var s []string
		for _, c := range list {
			s = append(s, strings.TrimSpace(c.Path+" "+c.Flag))
		}
		return strings.Join(s, ",")
	}
	if a, g, h, c := names(r.Added), names(r.Removed), names(r.Hidden), names(r.Changed); a != "list --wide" || g != "list --all" || h != "list --quiet" || c != "list --limit" {
		t.Errorf("added %q, removed %q, hidden %q, changed %q", a, g, h, c)
	}
	card, err := os.ReadFile(filepath.Join(out, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"refused: unknown flag: --all", "tool list --tall", "Still works, no longer in help"} {
		if !strings.Contains(string(card), want) {
			t.Errorf("the card lacks %q", want)
		}
	}
	if trees, _ := repo.Git(context.Background(), dir, "worktree", "list", "--porcelain"); strings.Count(trees, "worktree ") != 1 {
		t.Errorf("worktrees left behind:\n%s", trees)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"compare"}, {"compare", "--tool", "a/b"}, {"compare", "--tool", "t", "x"}, {"compare", "--nope"}, {"compare", "--tool", "t", "--env", "x"}, {"compare", "--tool", "t", "--setup", `"open`}} {
		if code := Execute(args, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

func TestFailedBuildIsAFailure(t *testing.T) {
	needSandbox(t)
	dir := fixture(t)
	for build, want := range map[string]string{"exit 7": "exit status 7", "true": "nothing was written to $CLIVIZ_OUT"} {
		var stderr bytes.Buffer
		code := Execute([]string{"compare", "--tool", "tool", "--repo", dir, "--base", "HEAD~1", "--build", build, "--out", t.TempDir(), "--no-png"}, &bytes.Buffer{}, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%q: exit %d: %s", build, code, stderr.String())
		}
	}
}

func TestEveryOption(t *testing.T) {
	needSandbox(t)
	dir, out, extra := fixture(t), t.TempDir(), t.TempDir()
	write(t, extra, "more.md", "`tool greet Ada`\n")
	notes := filepath.Join(extra, "notes.json")
	write(t, extra, "notes.json", `{"headline":"Read me first","decisions":[{"title":"now?","body":"It breaks scripts."}]}`)
	args := []string{"compare", "--tool", "tool", "--repo", dir, "--base", "HEAD~1", "--out", out, "--no-png",
		"--build", `go build -o "$CLIVIZ_OUT" ./cmd/tool`, "--setup", `greet "two words"`, "--docs", "*.md", "--extra-docs", extra, "--notes", notes}
	var stderr bytes.Buffer
	if code := Execute(args, &bytes.Buffer{}, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	card, err := os.ReadFile(filepath.Join(out, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "diff.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(card), "Read me first") || !strings.Contains(string(card), "To decide: now?") || !strings.Contains(string(data), "Ada") {
		t.Errorf("the options did not reach the card: %s", card)
	}
	for spec, want := range map[string]int{"nowhere": 2, "[": 1} {
		if code := Execute([]string{"compare", "--tool", "tool", "--repo", dir, "--base", "HEAD~1", "--out", out, "--no-png", "--docs", spec}, &bytes.Buffer{}, &bytes.Buffer{}); code != want {
			t.Errorf("--docs %s: exit %d, want %d", spec, code, want)
		}
	}
}
