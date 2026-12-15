package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	if err != nil {
		if os.Getenv("CLIVIZ_REQUIRE_TOOLS") == "" {
			t.Skip(err)
		}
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
	for _, want := range []string{"the network is reachable", "home directory is readable", "the caller's environment is readable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("did not notice that %s: %v", want, err)
		}
	}
}

func TestRunHasNoTerminal(t *testing.T) {
	b, _ := newBox(t)
	if r, _ := shell(t, b, "echo typed > /dev/tty", time.Minute); r.Exit == 0 {
		t.Errorf("opened the terminal: %+v", r)
	}
}

func TestMacCannotReachTheKeychain(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	b, _ := newBox(t)
	if err := exec.Command("/usr/bin/security", "list-keychains").Run(); err != nil {
		t.Skip("no keychain to compare with")
	}
	if r, _ := shell(t, b, "/usr/bin/security list-keychains", time.Minute); r.Exit == 0 {
		t.Errorf("reached the keychain: %+v", r)
	}
}
