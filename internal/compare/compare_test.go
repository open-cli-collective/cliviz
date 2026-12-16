package compare

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/open-cli-collective/cliviz/internal/samples"
	"github.com/open-cli-collective/cliviz/internal/sandbox"
	"github.com/open-cli-collective/cliviz/internal/surface"
)

func failed(message string) sandbox.Result { return sandbox.Result{Exit: 1, Stderr: message} }

// New parser wording goes here as well as in refusal or absent.
func TestRefusedAndAbsent(t *testing.T) {
	for message, want := range map[string]struct{ refused, absent bool }{
		`Error: unknown command "x" for "tool"`:                 {true, true},
		`Error: unknown flag: --all`:                            {true, true},
		`Error: unknown shorthand flag: 'a' in -a`:              {true, true},
		`error: unknown option '--all'`:                         {true, true},
		`tool: error: unrecognized arguments: --all`:            {true, true},
		`error: unexpected argument '--all' found`:              {true, true},
		`Error: No such option: --all`:                          {true, true},
		`Error: No such command 'x'.`:                           {true, true},
		`error: unrecognized subcommand 'x'`:                    {true, true},
		`flag provided but not defined: -all`:                   {true, true},
		`Error: accepts 1 arg(s), received 0`:                   {true, false},
		`Error: requires at least 2 arg(s), only received 0`:    {true, false},
		`Error: required flag(s) "to" not set`:                  {true, false},
		`Error: flag needs an argument: --to`:                   {true, false},
		`Error: invalid argument "x" for "--limit" flag`:        {true, false},
		`Error: 'tool old' has been removed.`:                   {true, false},
		`dial tcp: connect: network is unreachable`:             {false, false},
		`no bot token in keyring`:                               {false, false},
		`open settings.yml: no such file or directory`:          {false, false},
		`the server does not know this unknown person, goodbye`: {false, false},
	} {
		r := failed(message)
		if Refused(r) != want.refused || absent.MatchString(message) != want.absent {
			t.Errorf("%s: refused %v, absent %v", message, Refused(r), absent.MatchString(message))
		}
	}
	if !Refused(sandbox.Result{Exit: 2}) || Refused(sandbox.Result{Stdout: "unknown flag"}) || Refused(sandbox.Result{Exit: -1, TimedOut: true}) {
		t.Error("exit codes are read wrongly")
	}
}

// side answers each command line from a table, and everything else with success.
func side(answers map[string]sandbox.Result, documented ...string) Side {
	s := Side{Run: func(_ context.Context, args []string) (sandbox.Result, error) {
		return answers[strings.Join(args, " ")], nil
	}}
	for _, d := range documented {
		s.Samples = append(s.Samples, samples.Sample{Args: strings.Fields(d)})
	}
	return s
}

func TestTryTimeouts(t *testing.T) {
	hung := sandbox.Result{Exit: -1, TimedOut: true}
	base := side(map[string]sandbox.Result{"slow": hung, "both": hung, "serve": failed("unknown command"), "later": failed("unknown command"), "profile": hung}, "hangs", "slow", "both", "later", "profile")
	head := side(map[string]sandbox.Result{"hangs": hung, "both": hung, "serve": hung, "later": hung, "profile": failed("required flag(s) \"profile\" not set")}, "serve")
	r := &Report{Tool: "tool"}
	if err := r.Try(context.Background(), base, head, 2); err != nil {
		t.Fatal(err)
	}
	got := map[string]Outcome{}
	for _, try := range r.Tries {
		got[try.Args[0]] = try.Outcome
	}
	if got["hangs"] != Unfinished || got["slow"] != Unknown || got["both"] != Unknown || got["serve"] != New || got["profile"] != NowRefused || got["later"] != Unknown {
		t.Errorf("got %v", got)
	}
}

func TestSurfaceDoesNotGuessWhenHelpHangs(t *testing.T) {
	hung := sandbox.Result{Exit: -1, TimedOut: true}
	flag := map[string]surface.Flag{"--x": {Name: "--x"}}
	base, head := side(nil), side(map[string]sandbox.Result{"gone --help": hung, "kept --x=1 --help": hung})
	base.Commands = map[string]surface.Command{"gone": {Path: "gone"}, "kept": {Path: "kept", Flags: flag}}
	head.Commands = map[string]surface.Command{"kept": {Path: "kept"}}
	r := &Report{Tool: "tool"}
	if err := Surface(context.Background(), r, base, head); err != nil {
		t.Fatal(err)
	}
	if len(r.Removed)+len(r.Hidden) != 0 || len(r.Notes) != 2 || !r.Partial {
		t.Errorf("removed %v, hidden %v, notes %q", r.Removed, r.Hidden, r.Notes)
	}
}

func TestSurfaceSkipsHelpItCouldNotRead(t *testing.T) {
	read := surface.Command{Path: "x", Usage: "tool x <id>", Flags: map[string]surface.Flag{"--a": {Name: "--a"}}}
	unread := surface.Command{Path: "x", Unread: true}
	for _, c := range [][2]surface.Command{{read, unread}, {unread, read}} {
		base, head := side(nil), side(nil)
		base.Commands, head.Commands = map[string]surface.Command{"x": c[0]}, map[string]surface.Command{"x": c[1]}
		for _, commands := range []map[string]surface.Command{base.Commands, head.Commands} {
			if !commands["x"].Unread {
				commands["x sub"] = surface.Command{Path: "x sub", Usage: "tool x sub"}
			}
		}
		r := &Report{Tool: "tool"}
		if err := Surface(context.Background(), r, base, head); err != nil {
			t.Fatal(err)
		}
		if len(r.Added)+len(r.Removed)+len(r.Changed)+len(r.Hidden) != 0 || len(r.Notes) != 1 {
			t.Errorf("got %+v", r)
		}
	}
}

func TestSetup(t *testing.T) {
	r := &Report{Tool: "tool"}
	if err := r.Setup([]string{"a", "b", "c"}, []string{"", "no", "no"}, []string{"", "", ""}); err != nil || !slices.Equal(r.Notes, []string{"Run first, and only possible with this change: tool b; tool c."}) {
		t.Errorf("%v, %q", err, r.Notes)
	}
	if err := r.Setup([]string{"a"}, []string{"no"}, []string{"no"}); err == nil {
		t.Error("a step that works on neither build was accepted")
	}
}

func TestRenamingAPlaceholderIsNoChange(t *testing.T) {
	f := func(short, kind string) surface.Flag { return surface.Flag{Name: "--x", Short: short, Type: kind} }
	if differs(f("", "string"), f("", "name")) || !differs(f("", "string"), f("", "int")) || !differs(f("", ""), f("", "name")) || !differs(f("-x", ""), f("", "")) {
		t.Error("flag types are compared wrongly")
	}
}

func TestPlainHidesWhatEveryBuildChanges(t *testing.T) {
	r := &Report{Base: strings.Repeat("a1", 20), Head: strings.Repeat("b2", 20)}
	before := r.Plain("v0.0.0-20261201101010-a1a1a1a1a1a1 a1a1a1a 2026-12-01T10:10:10Z v1.2.4-0.20261201101010-a1a1a1a1a1a1")
	after := r.Plain("v0.0.0-20261215090909-b2b2b2b2b2b2 b2b2b2b 2026-12-15T09:09:09Z v1.2.4-0.20261215090909-b2b2b2b2b2b2")
	if before != after {
		t.Errorf("%q and %q differ", before, after)
	}
}

func TestANewCommandWithUnreadHelpIsNoted(t *testing.T) {
	base, head := side(nil), side(nil)
	head.Commands = map[string]surface.Command{"new": {Path: "new", Unread: true}}
	r := &Report{Tool: "tool"}
	if err := Surface(context.Background(), r, base, head); err != nil || len(r.Added) != 0 || len(r.Notes) != 1 || !r.Partial {
		t.Errorf("%v, %+v", err, r)
	}
}

func TestKnowsReadsTheSameWordingAsAbsent(t *testing.T) {
	for message, want := range map[string]bool{"flag provided but not defined: -old": false, "Error: unknown flag: --old": false, "Error: unknown flag: --other": true, "": true} {
		got, _, err := knows(context.Background(), side(map[string]sandbox.Result{"x --old=1 --help": failed(message)}), "x", "--old")
		if err != nil || got != want {
			t.Errorf("%q: %v, %v", message, got, err)
		}
	}
}

func TestFailureAndHelp(t *testing.T) {
	hung := sandbox.Result{Exit: -1, TimedOut: true, Stdout: "partial"}
	if Failure(sandbox.Result{}) != "" || Failure(hung) != "did not finish" || Failure(failed("Error: no")) != "no" {
		t.Error("setup results are read wrongly")
	}
	printed := sandbox.Result{Exit: 1, Stdout: "Usage:"}
	_, root := Help(printed, true)
	_, below := Help(printed, false)
	_, late := Help(hung, false)
	_, empty := Help(sandbox.Result{Stdout: " "}, false)
	if root || !below || late || empty {
		t.Error("help is read wrongly")
	}
}

func TestSurfaceNotesALayoutItCannotRead(t *testing.T) {
	base, head := side(nil), side(nil)
	base.Commands = map[string]surface.Command{"": {Odd: []string{"gone  Was here"}}, "same": {Path: "same", Odd: []string{"0  fine"}}}
	head.Commands = map[string]surface.Command{"": {}, "same": {Path: "same", Odd: []string{"0  fine"}}}
	r := &Report{Tool: "tool"}
	if err := Surface(context.Background(), r, base, head); err != nil || len(r.Notes) != 1 || !r.Partial {
		t.Errorf("%v, %q", err, r.Notes)
	}
}
