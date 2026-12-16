package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/open-cli-collective/cliviz/internal/compare"
	"github.com/open-cli-collective/cliviz/internal/repo"
	"github.com/open-cli-collective/cliviz/internal/report"
	"github.com/open-cli-collective/cliviz/internal/samples"
	"github.com/open-cli-collective/cliviz/internal/sandbox"
	"github.com/open-cli-collective/cliviz/internal/surface"
)

type options struct {
	repo, base, head, tool, build, out, notes, title string
	setup, vars, docs, extra                         []string
	noPNG, docsGiven                                 bool
	timeout                                          time.Duration
}

func compareCommand() *cobra.Command {
	o := options{}
	c := &cobra.Command{
		Use:   "compare",
		Short: "Build a CLI from two commits, run its documented commands on both, and draw the differences",
		Long: `Build a CLI from two commits, run its documented commands on both, and draw the differences.

The base is the commit where --head left --base, as a pull request shows it.
Commands come from the CLI's own help and from the docs of each commit.

The build runs on this machine without isolation, so it can do anything the
commit's build can. Run cliviz on code you would build anyway, or where there
are no secrets. The built CLI itself runs with no network, no stored credentials
and an empty home directory; cliviz checks that first and stops when it cannot.`,
		Example: `  cliviz compare --tool mytool
  cliviz compare --tool mytool --base origin/main --head HEAD --out card
  cliviz compare --tool mytool --build 'make build && cp bin/mytool "$CLIVIZ_OUT"'`,
		Args: func(c *cobra.Command, args []string) error {
			if err := cobra.NoArgs(c, args); err != nil {
				return usageError{err}
			}
			return nil
		},
		RunE: func(c *cobra.Command, _ []string) error {
			if o.tool == "" || strings.ContainsAny(o.tool, `/\ `) {
				return usageError{errors.New("--tool is required: the CLI's binary name")}
			}
			o.docsGiven = c.Flags().Changed("docs")
			return run(c.Context(), o, c.OutOrStdout(), c.ErrOrStderr())
		},
	}
	f := c.Flags()
	f.StringVar(&o.tool, "tool", "", "the CLI's binary name")
	f.StringVar(&o.repo, "repo", ".", "the CLI's git repository")
	f.StringVar(&o.base, "base", "origin/main", "branch or commit the change is going into")
	f.StringVar(&o.head, "head", "HEAD", "branch or commit with the change")
	f.StringVar(&o.build, "build", "", "shell command that writes the binary to $CLIVIZ_OUT (default: go build ./cmd/<tool>)")
	f.StringArrayVar(&o.setup, "setup", nil, "arguments to run the CLI with once before the commands, such as 'profiles add default' (repeatable)")
	f.StringArrayVar(&o.vars, "env", nil, "NAME=VALUE to set when the CLI runs (repeatable)")
	f.StringArrayVar(&o.docs, "docs", []string{"README.md", "docs", "skills"}, "Markdown file, directory or glob in the repository to read commands from, instead of the default (repeatable)")
	f.StringArrayVar(&o.extra, "extra-docs", nil, "Markdown file or directory outside the repository to read commands from (repeatable)")
	f.StringVar(&o.out, "out", "cliviz-out", "directory for the card and its data")
	f.StringVar(&o.title, "title", "", "line above the headline, such as the pull request's name")
	f.StringVar(&o.notes, "notes", "", `JSON file with a "headline" and "decisions" to put on the card`)
	f.BoolVar(&o.noPNG, "no-png", false, "skip the images, which need Chrome")
	f.DurationVar(&o.timeout, "timeout", 10*time.Second, "longest one command may run")
	return c
}

func run(ctx context.Context, o options, stdout, stderr io.Writer) error {
	notes, err := report.ReadNotes(o.notes)
	if err != nil {
		return err
	}
	for _, v := range o.vars {
		if name, _, ok := strings.Cut(v, "="); !ok || name == "" {
			return usageError{fmt.Errorf("--env %q is not NAME=VALUE", v)}
		}
	}
	var steps [][]string
	for _, setup := range o.setup {
		words, err := samples.Words(setup)
		if err != nil {
			return usageError{fmt.Errorf("--setup %q: %w", setup, err)}
		}
		steps = append(steps, words)
	}
	outside, err := repo.Outside(o.extra)
	if err != nil {
		return usageError{fmt.Errorf("read --extra-docs: %w", err)}
	}
	baseSHA, headSHA, err := repo.Sides(ctx, o.repo, o.base, o.head)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "cliviz-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if work, err = filepath.EvalSymlinks(work); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	box, err := sandbox.New(ctx, work, self)
	if err != nil {
		return err
	}

	defer box.Close()

	r := &compare.Report{Tool: o.tool, Title: o.title, Base: baseSHA, Head: headSHA,
		Added: []compare.Change{}, Removed: []compare.Change{}, Changed: []compare.Change{}, Hidden: []compare.Change{}}
	p := preparer{options: o, steps: steps, found: map[string]bool{}, box: box, work: work, log: stderr}
	base, baseSetup, err := p.side(ctx, "base", baseSHA)
	if err != nil {
		return fmt.Errorf("base %.10s: %w", baseSHA, err)
	}
	head, headSetup, err := p.side(ctx, "head", headSHA)
	if err != nil {
		return fmt.Errorf("head %.10s: %w", headSHA, err)
	}
	for _, d := range outside {
		base.Samples = append(base.Samples, samples.FromMarkdown(o.tool, d.Text, d.Path)...)
	}
	if o.docsGiven {
		for _, spec := range o.docs {
			if !p.found[spec] {
				return usageError{fmt.Errorf("--docs %q matches no Markdown file on either side", spec)}
			}
		}
	}
	if err := r.Setup(o.setup, baseSetup, headSetup); err != nil {
		return err
	}
	if err := compare.Surface(ctx, r, base, head); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(stderr, "running the documented commands on both builds")
	if err := r.Try(ctx, base, head, runtime.NumCPU()); err != nil {
		return err
	}
	if err := report.Write(o.out, r, notes, !o.noPNG); err != nil {
		return err
	}
	if !o.noPNG {
		if err := report.PNG(ctx, o.out); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintf(stdout, "%s\n%s\n", report.Headline(r), o.out)
	return nil
}

type preparer struct {
	options
	steps [][]string // the words of each setup step
	box   *sandbox.Box
	found map[string]bool // the --docs values that matched a file
	work  string
	log   io.Writer
}

// side builds one commit, runs the setup steps and reads its commands.
// failed holds the reason each setup step did not work, or "".
func (p preparer) side(ctx context.Context, name, sha string) (s compare.Side, failed []string, err error) {
	_, _ = fmt.Fprintf(p.log, "building %s (%.10s)\n", name, sha)
	bin, err := p.compile(ctx, name, sha)
	if err != nil {
		return s, nil, fmt.Errorf("build: %w", err)
	}
	ready, err := p.box.Home("")
	if err != nil {
		return s, nil, err
	}
	for i := range p.setup {
		res, err := p.box.Run(ctx, bin, ready, p.steps[i], p.vars, p.timeout)
		if err != nil {
			return s, nil, err
		}
		failed = append(failed, compare.Failure(res))
	}
	s.Run = func(ctx context.Context, args []string) (sandbox.Result, error) {
		home, err := p.box.Home(ready)
		if err != nil {
			return sandbox.Result{}, err
		}
		defer os.RemoveAll(home)
		return p.box.Run(ctx, bin, home, args, p.vars, p.timeout)
	}
	s.Commands, err = surface.Walk(func(path []string) (string, error) {
		res, err := s.Run(ctx, append(slices.Clone(path), "--help"))
		if err != nil {
			return "", err
		}
		text, ok := compare.Help(res, len(path) == 0)
		if !ok {
			return "", fmt.Errorf("%w: %s --help exited %d: %s", surface.ErrUnread, strings.TrimSpace(p.tool+" "+strings.Join(path, " ")), res.Exit, compare.Reason(res))
		}
		return text, nil
	})
	if err != nil {
		return s, nil, err
	}
	for _, path := range slices.Sorted(maps.Keys(s.Commands)) {
		s.Samples = append(s.Samples, samples.FromHelp(p.tool, s.Commands[path].Help, strings.TrimSpace(p.tool+" "+path)+" --help")...)
	}
	docs, err := repo.Docs(ctx, p.repo, sha, p.docs)
	if err != nil {
		return s, nil, err
	}
	for _, d := range docs {
		p.found[d.Spec] = true
		s.Samples = append(s.Samples, samples.FromMarkdown(p.tool, d.Text, d.Path)...)
	}
	return s, failed, nil
}

// compile builds a commit in its own worktree and returns the binary's path.
func (p preparer) compile(ctx context.Context, name, sha string) (string, error) {
	tree := filepath.Join(p.work, "src-"+name)
	remove, err := repo.Checkout(ctx, p.repo, sha, tree)
	if err != nil {
		return "", err
	}
	defer remove()
	dir := filepath.Join(p.work, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", err
	}
	bin := filepath.Join(dir, p.tool)
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/"+p.tool) //nolint:forbidigo // the build is documented as not isolated
	if p.build != "" {
		build = exec.CommandContext(ctx, "sh", "-c", p.build) //nolint:forbidigo // as above
	}
	build.Dir, build.Stdout, build.Stderr = tree, p.log, p.log
	build.Env = append(os.Environ(), "CLIVIZ_OUT="+bin)
	if err := build.Run(); err != nil {
		return "", err
	}
	if _, err := os.Stat(bin); err != nil {
		return "", fmt.Errorf("nothing was written to $CLIVIZ_OUT: %w", err)
	}
	return bin, nil
}
