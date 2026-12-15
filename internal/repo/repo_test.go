package repo

import (
	"context"
	"os"
	"path/filepath"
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
