// Package repo reads the two sides of a pull request from a local git repository.
package repo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Git runs git in dir and returns its standard output.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Sides resolves head, and the commit where it left base, so commits that
// landed on base since then are not shown as part of the change.
func Sides(ctx context.Context, dir, base, head string) (baseSHA, headSHA string, err error) {
	h, err := Git(ctx, dir, "rev-parse", "--verify", "--end-of-options", head+"^{commit}")
	if err != nil {
		return "", "", err
	}
	headSHA = strings.TrimSpace(h)
	b, err := Git(ctx, dir, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return "", "", err
	}
	m, err := Git(ctx, dir, "merge-base", strings.TrimSpace(b), headSHA)
	if err != nil {
		return "", "", fmt.Errorf("find where %s left %s (a shallow clone lacks the history): %w", head, base, err)
	}
	return strings.TrimSpace(m), headSHA, nil
}

// Checkout puts a commit in its own worktree at path. The returned function removes it.
func Checkout(ctx context.Context, dir, sha, path string) (func(), error) {
	if _, err := Git(ctx, dir, "worktree", "add", "--detach", "--quiet", path, sha); err != nil {
		return nil, err
	}
	return func() {
		_, _ = Git(context.WithoutCancel(ctx), dir, "worktree", "remove", "--force", path)
	}, nil
}

// File is one text file of a commit.
type File struct{ Path, Text string }

// Docs returns the Markdown files of a commit that matches selects. Paths are from the
// repository's root, even when dir is below it.
func Docs(ctx context.Context, dir, sha string, specs []string) ([]File, error) {
	names, err := Git(ctx, dir, "ls-tree", "-r", "-z", "--full-tree", "--name-only", sha)
	if err != nil {
		return nil, err
	}
	var out []File
	for _, name := range strings.Split(names, "\x00") {
		if !isMarkdown(name) || !matches(name, specs) {
			continue
		}
		text, err := Git(ctx, dir, "show", sha+":"+name)
		if err != nil {
			return nil, err
		}
		out = append(out, File{name, text})
	}
	return out, nil
}

// Outside returns the Markdown files at or below paths that are not in the repository.
func Outside(paths []string) ([]File, error) {
	var out []File
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !isMarkdown(path) {
				return err
			}
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out = append(out, File{path, string(text)})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func isMarkdown(path string) bool { return strings.EqualFold(filepath.Ext(path), ".md") }

// matches reports whether name is one of specs, is below one, or matches one as
// a glob. A glob without a slash is tried against the file's base name.
func matches(name string, specs []string) bool {
	for _, spec := range specs {
		spec = strings.TrimSuffix(spec, "/")
		if name == spec || strings.HasPrefix(name, spec+"/") {
			return true
		}
		target := name
		if !strings.Contains(spec, "/") {
			target = filepath.Base(name)
		}
		if ok, _ := filepath.Match(spec, target); ok {
			return true
		}
	}
	return false
}
