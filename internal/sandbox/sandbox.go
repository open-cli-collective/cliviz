// Package sandbox runs a built CLI where it cannot reach the network, stored
// credentials or the user's files. It proves that before running anything.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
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

	bin := filepath.Join(b.work, "probe")
	if err := copyFile(self, bin, 0o700); err != nil {
		return err
	}
	defer os.Remove(bin)
	home, err := os.MkdirTemp(b.work, "home-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	r, err := b.Run(ctx, bin, home, []string{probeArg, l.Addr().String(), b.userHome, "HOME=" + os.Getenv("HOME"), strconv.Itoa(os.Getpid())}, nil, 20*time.Second)
	if err != nil {
		return err
	}
	if r.Exit != 0 || strings.TrimSpace(r.Stdout) != "isolated" {
		return fmt.Errorf("probe exited %d: %s", r.Exit, strings.TrimSpace(r.Stdout+" "+r.Stderr))
	}
	return nil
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
	if _, err := os.ReadDir(args[2]); err == nil {
		open = append(open, "the user's home directory is readable")
	}
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		_ = tty.Close()
		open = append(open, "the user's terminal is reachable")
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
	home, err := os.MkdirTemp(b.work, "home-")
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
	return home, os.CopyFS(home, root.FS())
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
	err := cmd.Run()
	killGroup(cmd)
	// What a command prints is shown to people later, so it may not drive their terminal.
	tidy := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return -1
			}
			return r
		}, strings.ReplaceAll(s, inside, "~"))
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
			"--unshare-all", "--die-with-parent", "--new-session",
			"--ro-bind", "/usr", "/usr", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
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

// profile is the macOS rule set. Later rules win.
func (b *Box) profile(home string) string {
	return strings.Join([]string{
		"(version 1)", "(allow default)",
		"(deny network*)", "(deny appleevent-send)", "(deny lsopen)",
		`(deny mach-lookup (global-name "com.apple.SecurityServer") (global-name "com.apple.securityd.xpc") (global-name "com.apple.secd") (global-name "com.apple.pasteboard.1"))`,
		`(deny process-exec (literal "/usr/bin/security") (literal "/usr/bin/open") (literal "/usr/bin/osascript") (literal "/bin/launchctl"))`,
		fmt.Sprintf(`(deny file-read* (subpath %q) (subpath "/Library/Keychains") (subpath "/Volumes"))`, b.userHome),
		fmt.Sprintf("(allow file-read* (subpath %q))", b.work),
		// Either of these alone still lets one process read another's environment.
		"(deny process-info*)", "(allow process-info* (target self))", `(deny sysctl-read (sysctl-name-prefix "kern.procargs"))`,
		// Signals reach a command's own children only.
		"(deny signal)", "(allow signal (target same-sandbox))",
		`(deny file-write*)`,
		`(deny file-read* file-write* (literal "/dev/tty"))`,
		fmt.Sprintf(`(allow file-write* (subpath %q) (literal "/dev/null") (literal "/dev/zero") (literal "/dev/stdout") (literal "/dev/stderr") (subpath "/dev/fd"))`, home),
		fmt.Sprintf("(deny file-write-unlink (literal %q))", home),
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
