package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if code, ok := Probe(os.Args[1:], os.Stdout); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// newBox skips where isolation is not installed, unless CI says it must be.
func newBox(t *testing.T) (*Box, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	b, err := New(context.Background(), work, self)
	if err == nil {
		t.Cleanup(b.Close)
	}
	if errors.Is(err, ErrUnavailable) && os.Getenv("CLIVIZ_REQUIRE_TOOLS") == "" {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b, work
}

func shell(t *testing.T, b *Box, script string, timeout time.Duration) (Result, string) {
	t.Helper()
	home, err := b.Home("")
	if err != nil {
		t.Fatal(err)
	}
	r, err := b.Run(context.Background(), "/bin/sh", home, []string{"-c", script}, []string{"GIVEN=yes"}, timeout)
	if err != nil {
		t.Fatal(err)
	}
	return r, home
}

func TestRunReportsOutputAndExit(t *testing.T) {
	b, _ := newBox(t)
	r, _ := shell(t, b, `echo "$GIVEN $HOME"; echo bad >&2; exit 3`, time.Minute)
	if r.Exit != 3 || r.Stdout != "yes ~\n" || r.Stderr != "bad\n" {
		t.Errorf("got %+v", r)
	}
}

func TestRunHidesTheCallersEnvironment(t *testing.T) {
	t.Setenv("CLIVIZ_TEST_TOKEN", "hunter2")
	b, _ := newBox(t)
	if r, _ := shell(t, b, "env", time.Minute); strings.Contains(r.Stdout, "hunter2") || !strings.Contains(r.Stdout, "GIVEN=yes") {
		t.Errorf("environment: %s", r.Stdout)
	}
}

func TestRunWritesOnlyToItsHome(t *testing.T) {
	b, work := newBox(t)
	outside := filepath.Join(work, "outside")
	r, home := shell(t, b, `echo in > "$HOME/in"; echo out > `+outside, time.Minute)
	if _, err := os.Stat(filepath.Join(home, "in")); err != nil {
		t.Errorf("could not write to its home: %v, %+v", err, r)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("wrote outside its home")
	}
}

func TestRunStopsAtTheTimeout(t *testing.T) {
	b, _ := newBox(t)
	start := time.Now()
	r, _ := shell(t, b, "sleep 60 & sleep 60", time.Second)
	if !r.TimedOut || time.Since(start) > 20*time.Second {
		t.Errorf("timed out %v after %v", r.TimedOut, time.Since(start))
	}
}

func TestRunLeavesNoChildRunning(t *testing.T) {
	b, _ := newBox(t)
	_, home := shell(t, b, `(sleep 2; echo late > "$HOME/late") >/dev/null 2>&1 & exit 0`, time.Minute)
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(filepath.Join(home, "late")); err == nil {
		t.Error("a child outlived its command")
	}
}

// A probe that can reach everything must not be taken for isolation.
func TestProbeReportsWhatItCanReach(t *testing.T) {
	b := &Box{work: t.TempDir()}
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	var err error
	if b.userHome, err = os.UserHomeDir(); err != nil {
		t.Fatal(err)
	}
	// This wrapper runs the command with no isolation at all.
	b.wrapper = filepath.Join(b.work, "open")
	script := "#!/bin/sh\nwhile [ \"$1\" != \"--\" ] && [ \"$1\" != \"-p\" ]; do shift; done\n[ \"$1\" = -p ] && shift\nshift\ncase \"$1\" in /cliviz/*) shift; set -- '" + b.work + "/probe' \"$@\";; esac\nHOME='" + b.work + "' exec \"$@\"\n"
	if err := os.WriteFile(b.wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	err = b.prove(context.Background(), self)
	if err == nil {
		t.Fatal("took no isolation for isolation")
	}
	for _, want := range []string{"the network is reachable", "home directory is readable", "the caller's environment is readable", "processes can be signaled"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("did not notice that %s: %v", want, err)
		}
	}
}

// A test run often has no terminal to reach, so this one starts again inside one.
func TestRunHasNoTerminal(t *testing.T) {
	if os.Getenv("CLIVIZ_IN_TERMINAL") == "" {
		newBox(t)
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"-q", "/dev/null", self, "-test.run=^TestRunHasNoTerminal$", "-test.v"}
		if runtime.GOOS == "linux" {
			args = []string{"-qec", "'" + self + "' -test.run='^TestRunHasNoTerminal$' -test.v", "/dev/null"}
		}
		cmd := exec.Command("script", args...)
		cmd.Env = append(os.Environ(), "CLIVIZ_IN_TERMINAL=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestRunHasNoTerminal") {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("the test has no terminal to keep a command from: %v", err)
	}
	_ = tty.Close()
	var said strings.Builder
	if Probe([]string{probeArg, "127.0.0.1:1", "/nonexistent", "HOME=/nonexistent", "0x"}, &said); !strings.Contains(said.String(), "terminal is reachable") {
		t.Errorf("the probe did not notice the terminal: %s", said.String())
	}
	b, _ := newBox(t)
	name, err := exec.Command("/bin/ps", "-o", "tty=", "-p", strconv.Itoa(os.Getpid())).Output()
	device := "/dev/" + strings.TrimSpace(string(name))
	if err != nil || !opensTerminal(device) {
		t.Fatalf("%s does not open outside the box, so this test shows nothing: %v", device, err)
	}
	for _, script := range []string{"echo typed > /dev/tty", "echo typed > " + device, ": < " + device} {
		if r, _ := shell(t, b, script, time.Minute); r.Exit == 0 {
			t.Errorf("%s opened the terminal: %+v", script, r)
		}
	}
}

// The next command gets a copy of the home that a setup command used.
func TestHomeIsNotCopiedThroughALink(t *testing.T) {
	b, work := newBox(t)
	secret := filepath.Join(work, "secret")
	if err := os.Mkdir(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "key"), []byte("hunter2"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, home := shell(t, b, `cd / && rmdir "$HOME" && ln -s `+secret+` "$HOME"`, time.Minute)
	if info, err := os.Lstat(home); err != nil || !info.IsDir() {
		t.Errorf("a command replaced its home: %v, %v", info, err)
	}
	linked := filepath.Join(work, "linked")
	if err := os.Symlink(secret, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Home(linked); err == nil {
		t.Error("copied a home through a link")
	}
}

// A CLI reaches the keychain through system services, not by running security,
// so this compares a lookup with and without access to those services.
func TestMacCannotReachTheKeychain(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	b, _ := newBox(t)
	home, err := b.Home("")
	if err != nil {
		t.Fatal(err)
	}
	look := func(extra string) string {
		cmd := exec.Command(b.wrapper, "-p", b.profile(home)+"\n"+extra, "/usr/bin/security", "find-generic-password", "-s", "cliviz-no-such-item")
		cmd.Env = []string{"HOME=" + home}
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	// Without the services, the search cannot even be set up.
	const refused = "SecKeychainSearchCreateFromAttributes"
	if out := look(""); !strings.Contains(out, refused) {
		t.Errorf("the keychain service answered: %s", out)
	}
	if out := look("(allow mach-lookup)"); strings.Contains(out, refused) || !strings.Contains(out, "could not be found") {
		t.Errorf("the lookup fails with the services too, so this test shows nothing: %s", out)
	}
}

// The probe must cover the account's own home when HOME points elsewhere.
func TestMacDeniesTheRealHomeWhateverHOMESays(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	b, _ := newBox(t)
	if r, _ := shell(t, b, "/bin/ls "+u.HomeDir, time.Minute); r.Exit == 0 {
		t.Errorf("read %s", u.HomeDir)
	}
}

func TestRunDropsControlCharacters(t *testing.T) {
	b, _ := newBox(t)
	if r, _ := shell(t, b, `printf 'a\033]52;c;x\007b\tc\n'`, time.Minute); r.Stdout != "a]52;c;xb\tc\n" {
		t.Errorf("got %q", r.Stdout)
	}
}

func TestRunCannotSignalOtherProcesses(t *testing.T) {
	b, _ := newBox(t)
	other := exec.Command("sleep", "60")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	r, _ := shell(t, b, fmt.Sprintf("kill -TERM %d", other.Process.Pid), time.Minute)
	if r.Exit == 0 || other.Process.Signal(syscall.Signal(0)) != nil {
		t.Errorf("signaled a process outside the box: %+v", r)
	}
	if r, _ := shell(t, b, "sleep 60 & kill $! && echo stopped", time.Minute); r.Stdout != "stopped\n" {
		t.Errorf("could not stop its own child: %+v", r)
	}
}

// The probe must notice when bubblewrap is started with less than it needs.
func TestProbeRefusesAWeakerBubblewrap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	for want, change := range map[string]string{
		"can be signaled":        `shift; set -- --unshare-user --unshare-net --unshare-ipc --unshare-uts "$@"`, // no --unshare-all
		"keyrings are reachable": `shift 3; set -- --unshare-all "$@"`,                                          // no --seccomp 3
	} {
		b, _ := newBox(t)
		real := b.wrapper
		b.wrapper = filepath.Join(b.work, "weaker")
		if err := os.WriteFile(b.wrapper, []byte("#!/bin/bash\n"+change+"\nexec '"+real+"' \"$@\"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		if err := b.prove(context.Background(), self); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

// Two builds of the same code must look the same, wherever they are kept.
func TestRunsLookTheSameFromAnywhere(t *testing.T) {
	b, work := newBox(t)
	var got []Result
	for _, side := range []string{"base", "head"} {
		bin := filepath.Join(work, side, "tool")
		if err := os.Mkdir(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nif [ \"$1\" = setup ]; then echo \"$HOME/state\" > \"$HOME/settings\"; exit; fi\necho \"$0 $HOME $(cat \"$HOME/settings\")\"; echo ok > \"$(cat \"$HOME/settings\")\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		ready, err := b.Home("")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Run(context.Background(), bin, ready, []string{"setup"}, nil, time.Minute); err != nil {
			t.Fatal(err)
		}
		home, err := b.Home(ready)
		if err != nil {
			t.Fatal(err)
		}
		r, err := b.Run(context.Background(), bin, home, nil, nil, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if got[0] != got[1] || got[0].Exit != 0 || got[0].Stdout != "/cliviz/tool ~ ~/state\n" {
		t.Errorf("got %+v", got)
	}
}
