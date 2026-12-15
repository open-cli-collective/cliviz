// Package sandbox runs a built CLI where it cannot reach the network, stored
// credentials or the user's files. It proves that before running anything.
package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	probeArg   = "__sandbox-probe"
	outputCap  = 1 << 20
	linuxHome  = "/home/cliviz"
	linuxTools = "/cliviz"
)

// ErrUnavailable means this system has nothing to isolate commands with.
var ErrUnavailable = errors.New("no isolation is available, so no commands were run")

// Box runs commands in isolation. work holds their homes, and a run can write
// only to its own.
type Box struct {
	work, userHome, wrapper string
}

// Result is what one run printed and how it ended.
type Result struct {
	Exit     int    `json:"exit"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timed_out,omitempty"`
}

// New prepares isolation below work and runs self, the cliviz binary, inside it
// to prove that the network and the user's home directory are out of reach.
func New(ctx context.Context, work, self string) (*Box, error) {
	work, err := filepath.EvalSymlinks(work)
	if err != nil {
		return nil, err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if userHome, err = filepath.EvalSymlinks(userHome); err != nil {
		return nil, err
	}
	b := &Box{work: work, userHome: userHome}
	tool := map[string]string{"darwin": "sandbox-exec", "linux": "bwrap"}[runtime.GOOS]
	if tool == "" {
		return nil, fmt.Errorf("%w on %s; use macOS or Linux", ErrUnavailable, runtime.GOOS)
	}
	if b.wrapper, err = exec.LookPath(tool); err != nil {
		hint := ""
		if tool == "bwrap" {
			hint = "; install the bubblewrap package"
		}
		return nil, fmt.Errorf("%w: %s was not found%s", ErrUnavailable, tool, hint)
	}
	if err := b.prove(ctx, self); err != nil {
		return nil, fmt.Errorf("could not confirm isolation, so no commands were run: %w", err)
	}
	return b, nil
}

// prove runs the probe against a listener that is known to answer outside the box.
func (b *Box) prove(ctx context.Context, self string) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	c, err := net.DialTimeout("tcp", l.Addr().String(), 2*time.Second)
	if err != nil {
		return fmt.Errorf("the probe's own listener does not answer: %w", err)
	}
	_ = c.Close()

	// HOME can point somewhere other than the account's own home directory.
	homes := []string{b.userHome}
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		homes = append(homes, u.HomeDir)
	}
	bin := filepath.Join(b.work, "probe")
	if err := copyFile(self, bin, 0o700); err != nil {
		return err
	}
	defer os.Remove(bin)
	home, err := b.newHome()
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	r, err := b.Run(ctx, bin, home, []string{probeArg, l.Addr().String(), strings.Join(homes, string(os.PathListSeparator)), "HOME=" + os.Getenv("HOME"), strconv.Itoa(os.Getpid())}, nil, 20*time.Second)
	if err != nil {
		return err
	}
	if r.Exit != 0 || strings.TrimSpace(r.Stdout) != "isolated" {
		return fmt.Errorf("probe exited %d: %s", r.Exit, strings.TrimSpace(r.Stdout+" "+r.Stderr))
	}
	return nil
}

// reachesTerminal reports whether any terminal on the system can be opened.
func reachesTerminal() bool {
	names := []string{"/dev/tty"}
	for _, pattern := range []string{"/dev/ttys*", "/dev/pts/[0-9]*"} {
		more, _ := filepath.Glob(pattern)
		names = append(names, more...)
	}
	for _, name := range names {
		if opensTerminal(name) {
			return true
		}
	}
	return false
}

// Probe runs inside the box when args ask for it. It reports handled=false otherwise.
func Probe(args []string, out io.Writer) (code int, handled bool) {
	if len(args) != 5 || args[0] != probeArg {
		return 0, false
	}
	var open []string
	if c, err := net.DialTimeout("tcp", args[1], 2*time.Second); err == nil {
		_ = c.Close()
		open = append(open, "the network is reachable")
	}
	for _, home := range filepath.SplitList(args[2]) {
		if _, err := os.ReadDir(home); err == nil {
			open = append(open, "the user's home directory is readable")
			break
		}
	}
	if reachesTerminal() {
		open = append(open, "the user's terminal is reachable")
	}
	if reachesKeyrings() {
		open = append(open, "the kernel's keyrings are reachable")
	}
	if callerEnvironment(args[3]) {
		open = append(open, "the caller's environment is readable")
	}
	if pid, err := strconv.Atoi(args[4]); err == nil && canSignal(pid) {
		open = append(open, "the user's processes can be signaled")
	}
	mark := filepath.Join(os.Getenv("HOME"), "probe")
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		open = append(open, "its own home directory is not writable: "+err.Error())
	}
	if len(open) > 0 {
		_, _ = fmt.Fprintln(out, strings.Join(open, "; "))
		return 1, true
	}
	_, _ = fmt.Fprintln(out, "isolated")
	return 0, true
}

// Close stops commands that detached themselves from their run. On Linux they
// ended with it. On macOS this finds them by the path they were started from.
func (b *Box) Close() {
	if runtime.GOOS == "darwin" {
		_ = exec.Command("/usr/bin/pkill", "-KILL", "-f", regexp.QuoteMeta(b.work)).Run()
	}
}

// Home makes an empty home directory, or a copy of from when it is set.
func (b *Box) Home(from string) (string, error) {
	home, err := b.newHome()
	if err != nil || from == "" {
		return home, err
	}
	// A command has had this directory to itself, so it may not be one any more.
	// Copying through a link would hand the next command the user's files.
	if info, err := os.Lstat(from); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("a setup command replaced its home directory with something else")
	}
	root, err := os.OpenRoot(from)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := os.CopyFS(home, root.FS()); err != nil {
		return "", err
	}
	if runtime.GOOS == "linux" {
		return home, nil // every run sees the same path there
	}
	return home, repoint(home, from, home)
}

// repoint replaces one home's path with another's in the files below dir. The
// paths are the same length, so a file's layout does not change.
func repoint(dir, from, to string) error {
	if len(from) != len(to) {
		return fmt.Errorf("%s and %s differ in length", from, to)
	}
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil || info.Size() > outputCap {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(text, []byte(from)) {
			return err
		}
		return os.WriteFile(path, bytes.ReplaceAll(text, []byte(from), []byte(to)), info.Mode().Perm())
	})
}

// newHome makes an empty home. Its name has a fixed length, for repoint.
func (b *Box) newHome() (string, error) {
	home := filepath.Join(b.work, fmt.Sprintf("home-%016x", rand.Uint64()))
	return home, os.Mkdir(home, 0o700)
}

// Run runs bin with home as its home and working directory. Only env and a
// minimal PATH are set. A run that outlives timeout is stopped with its children.
func (b *Box) Run(ctx context.Context, bin, home string, args, env []string, timeout time.Duration) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.wrapper, b.wrap(bin, home, args)...)
	inside := home
	if runtime.GOOS == "linux" {
		inside = linuxHome
	}
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + inside, "TMPDIR=" + inside, "NO_COLOR=1", "LC_ALL=C"}, env...)
	cmd.Dir = home
	stdout, stderr := &capped{}, &capped{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)
	done, err := filterCalls(cmd)
	if err != nil {
		return Result{}, err
	}
	err = cmd.Run()
	done()
	killGroup(cmd)
	// What a command prints is shown to people later, so it may not drive their terminal.
	tidy := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return -1
			}
			return r
		}, strings.NewReplacer(inside, "~", filepath.Dir(bin), linuxTools).Replace(s))
	}
	if cmd.ProcessState == nil {
		return Result{}, err
	}
	r := Result{Exit: cmd.ProcessState.ExitCode(), Stdout: tidy(stdout.String()), Stderr: tidy(stderr.String())}
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.TimedOut = true
		return r, nil
	case ctx.Err() != nil:
		return r, ctx.Err()
	case err == nil, errors.As(err, &exit), errors.Is(err, exec.ErrWaitDelay):
		return r, nil
	}
	return r, err
}

func (b *Box) wrap(bin, home string, args []string) []string {
	if runtime.GOOS == "linux" {
		name := filepath.Base(bin)
		w := []string{
			"--unshare-all", "--seccomp", filterFD, "--die-with-parent", "--new-session",
			"--ro-bind", "/usr", "/usr", "--proc", "/proc", "--ro-bind", "/dev/null", "/proc/keys", "--dev", "/dev", "--tmpfs", "/tmp",
			"--bind", home, linuxHome, "--ro-bind", bin, linuxTools + "/" + name, "--chdir", linuxHome,
		}
		for _, dir := range []string{"/bin", "/sbin", "/lib", "/lib64"} {
			if target, err := os.Readlink(dir); err == nil {
				w = append(w, "--symlink", target, dir)
			} else if _, err := os.Stat(dir); err == nil {
				w = append(w, "--ro-bind", dir, dir)
			}
		}
		for _, file := range []string{"/etc/ld.so.cache", "/etc/ssl", "/etc/localtime"} {
			w = append(w, "--ro-bind-try", file, file)
		}
		return append(append(w, "--", linuxTools+"/"+name), args...)
	}
	return append([]string{"-p", b.profile(home), bin}, args...)
}

// profile is the macOS rule set. Later rules win. Everything is denied unless a
// rule here allows it, because a system service can do for a command what the
// command may not do itself, and no list of those services is complete.
func (b *Box) profile(home string) string {
	q := func(kind string, paths ...string) string {
		var out []string
		for _, p := range paths {
			out = append(out, fmt.Sprintf("(%s %q)", kind, p))
		}
		return strings.Join(out, " ")
	}
	return strings.Join([]string{
		"(version 1)", "(deny default)",
		"(allow process-fork)",
		"(allow signal (target same-sandbox))",
		"(allow process-exec " + q("subpath", "/bin", "/usr/bin", b.work) + ")",
		// Both denials are needed to keep one process from reading another's
		// environment, and the default does not cover the first.
		"(deny process-info*)", "(allow process-info* (target self))",
		"(allow sysctl-read)", `(deny sysctl-read (sysctl-name-prefix "kern.procargs"))`,
		// This one turns user ids into names.
		`(allow mach-lookup (global-name "com.apple.system.opendirectoryd.libinfo"))`,
		"(allow file-read-metadata)",
		"(allow file-read* " + q("literal", "/") + " " + q("subpath", "/bin", "/sbin", "/usr/bin", "/usr/lib", "/usr/libexec", "/usr/sbin", "/usr/share",
			"/System", "/Library/Apple", "/private/etc", "/private/var/db/dyld", "/private/var/db/timezone",
			// Homebrew's libraries, without its settings and data.
			"/opt/homebrew/Cellar", "/opt/homebrew/lib", "/opt/homebrew/opt", "/usr/local/Cellar", "/usr/local/lib", "/usr/local/opt", b.work) + ")",
		// Only these devices: the user's terminals are in /dev too.
		"(allow file-read* " + q("subpath", "/dev/fd") + " " + q("literal", "/dev/null", "/dev/zero", "/dev/random", "/dev/urandom", "/dev/stdin", "/dev/stdout", "/dev/stderr") + ")",
		"(allow file-write* " + q("subpath", home, "/dev/fd") + " " + q("literal", "/dev/null", "/dev/zero") + ")",
		"(deny file-write-unlink " + q("literal", home) + ")",
	}, "\n")
}

type capped struct{ b strings.Builder }

func (c *capped) String() string { return c.b.String() }
func (c *capped) Write(p []byte) (int, error) {
	if room := outputCap - c.b.Len(); room > 0 {
		c.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
