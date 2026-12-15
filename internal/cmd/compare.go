package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	noPNG                                            bool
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
	f.StringArrayVar(&o.docs, "docs", []string{"README.md", "docs", "skills"}, "Markdown file, directory or glob in the repository to read commands from (repeatable)")
	f.StringArrayVar(&o.extra, "extra-docs", nil, "Markdown file or directory outside the repository to read commands from (repeatable)")
	f.StringVar(&o.out, "out", "cliviz-out", "directory for the card and its data")
	f.StringVar(&o.title, "title", "", "line above the headline, such as the pull request's name")
	f.StringVar(&o.notes, "notes", "", `JSON file with a "headline" and "decisions" to put on the card`)
	f.BoolVar(&o.noPNG, "no-png", false, "skip the images, which need Chrome")
	f.DurationVar(&o.timeout, "timeout", 10*time.Second, "longest one command may run")
	return c
}

func run(ctx context.Context, o options, stdout, stderr io.Writer) error {
	var notes report.Notes
	if o.notes != "" {
		data, err := os.ReadFile(o.notes)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &notes); err != nil {
			return fmt.Errorf("read %s: %w", o.notes, err)
		}
	}
	for _, v := range o.vars {
		if name, _, ok := strings.Cut(v, "="); !ok || name == "" {
			return usageError{fmt.Errorf("--env %q is not NAME=VALUE", v)}
		}
	}
	extra, err := outside(o.tool, o.extra)
	if err != nil {
		return err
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

	r := &compare.Report{Tool: o.tool, Title: o.title, Base: baseSHA, Head: headSHA,
		Added: []compare.Change{}, Removed: []compare.Change{}, Changed: []compare.Change{}, Hidden: []compare.Change{}}
	p := preparer{options: o, box: box, work: work, log: stderr}
	base, baseSetup, err := p.side(ctx, "base", baseSHA)
	if err != nil {
		return fmt.Errorf("base %.10s: %w", baseSHA, err)
	}
	head, headSetup, err := p.side(ctx, "head", headSHA)
	if err != nil {
		return fmt.Errorf("head %.10s: %w", headSHA, err)
	}
	base.Samples = append(base.Samples, extra...)
	var onlyHead []string
	for i, setup := range o.setup {
		step := o.tool + " " + setup
		switch before, after := baseSetup[i], headSetup[i]; {
		case before != "" && after != "":
			return fmt.Errorf("--setup %q failed on both builds: %s", setup, after)
		case before != "":
			onlyHead = append(onlyHead, step)
		case after != "":
			r.Notes = append(r.Notes, fmt.Sprintf("The setup command %q does not work with this change: %s", step, after))
		}
	}
	if len(onlyHead) > 0 {
		r.Notes = append(r.Notes, "Run first, and only possible with this change: "+strings.Join(onlyHead, "; ")+".")
	}
	if err := compare.Surface(ctx, r, base, head); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(stderr, "running the documented commands on both builds")
	if err := r.Try(ctx, base, head, runtime.NumCPU()); err != nil {
		return err
	}
	if err := report.Write(o.out, r, notes); err != nil {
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
	box  *sandbox.Box
	work string
	log  io.Writer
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
	for _, setup := range p.setup {
		res, err := p.box.Run(ctx, bin, ready, strings.Fields(setup), p.vars, p.timeout)
		if err != nil {
			return s, nil, err
		}
		reason := ""
		if res.Exit != 0 || res.TimedOut {
			reason = compare.Reason(res)
		}
		failed = append(failed, reason)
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
		if len(path) == 0 && (res.Exit != 0 || strings.TrimSpace(res.Stdout) == "") {
			return "", fmt.Errorf("%s --help exited %d: %s", p.tool, res.Exit, compare.Reason(res))
		}
		return res.Stdout, nil
	})
	if err != nil {
		return s, nil, err
	}
	for path, c := range s.Commands {
		s.Samples = append(s.Samples, samples.FromHelp(p.tool, c.Help, strings.TrimSpace(p.tool+" "+path)+" --help")...)
	}
	docs, err := repo.Docs(ctx, p.repo, sha, p.docs)
	if err != nil {
		return s, nil, err
	}
	for _, d := range docs {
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
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/"+p.tool)
	if p.build != "" {
		build = exec.CommandContext(ctx, "sh", "-c", p.build)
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

// outside reads commands from Markdown that is not in the repository.
func outside(tool string, paths []string) ([]samples.Sample, error) {
	var out []samples.Sample
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
				return err
			}
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out = append(out, samples.FromMarkdown(tool, string(text), path)...)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read --extra-docs: %w", err)
		}
	}
	return out, nil
}
