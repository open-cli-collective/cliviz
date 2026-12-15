package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsReadsFromTheRootOfTheRepository(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	for name, text := range map[string]string{"README.md": "root", "sub/README.md": "sub", "docs/a/b.md": "deep", "src/x.go": "code", "docs/run.sh": "script"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "x"}} {
		if _, err := Git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	docs, err := Docs(ctx, filepath.Join(dir, "sub"), "HEAD", []string{"README.md", "docs/"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range docs {
		got[d.Path] = d.Text
	}
	if len(got) != 3 || got["README.md"] != "root" || got["sub/README.md"] != "sub" || got["docs/a/b.md"] != "deep" {
		t.Errorf("got %v", got)
	}
}

func commit(t *testing.T, dir, name, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", name}} {
		if _, err := Git(context.Background(), dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	sha, err := Git(context.Background(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(sha)
}

func TestSidesStartsWhereTheBranchLeft(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	git := func(args ...string) {
		if _, err := Git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	left := commit(t, dir, "a", "a")
	git("checkout", "-q", "-b", "change")
	want := commit(t, dir, "b", "b")
	git("checkout", "-q", "main")
	commit(t, dir, "later", "c")
	base, head, err := Sides(ctx, dir, "main", "change")
	if err != nil || base != left || head != want {
		t.Errorf("got %s and %s, %v; want %s and %s", base, head, err, left, want)
	}
}

func TestCheckoutRunsNoHook(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	if _, err := Git(ctx, dir, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(t.TempDir(), "ran")
	sha := commit(t, dir, "post-checkout", "#!/bin/sh\ntouch '"+ran+"'\n")
	if _, err := Git(ctx, dir, "config", "core.hooksPath", "."); err != nil {
		t.Fatal(err)
	}
	remove, err := Checkout(ctx, dir, sha, filepath.Join(t.TempDir(), "tree"))
	if err != nil {
		t.Fatal(err)
	}
	remove()
	if _, err := os.Stat(ran); err == nil {
		t.Error("ran a hook from the compared commit")
	}
}

func TestOutsideRefusesAPathWithoutMarkdown(t *testing.T) {
	dir := t.TempDir()
	text := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(text, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, text, filepath.Join(dir, "missing")} {
		if _, err := Outside([]string{path}); err == nil {
			t.Errorf("accepted %s", path)
		}
	}
}
