package report

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/open-cli-collective/cliviz/internal/compare"
	"github.com/open-cli-collective/cliviz/internal/samples"
	"github.com/open-cli-collective/cliviz/internal/sandbox"
)

func report(outcomes ...compare.Outcome) *compare.Report {
	r := &compare.Report{Tool: "tool"}
	for _, o := range outcomes {
		r.Tries = append(r.Tries, compare.Try{Sample: samples.Sample{Args: []string{"send", "a b"}}, Outcome: o, After: sandbox.Result{Exit: 1, Stderr: "Error: <b>no</b>"}})
	}
	return r
}

func TestHeadline(t *testing.T) {
	added := report(compare.Works)
	added.Added = []compare.Change{{Path: "new"}, {Path: "a", Flag: "--x"}, {Path: "b", Flag: "--x"}}
	hidden := report(compare.Works)
	hidden.Hidden = []compare.Change{{Path: "a", Flag: "--old"}}
	partial := report(compare.Works)
	partial.Partial = true
	partialAdded, partialBreak := report(), report(compare.Breaks)
	partialAdded.Partial, partialBreak.Partial = true, true
	partialAdded.Added = []compare.Change{{Path: "a", Flag: "--x"}}
	for want, r := range map[string]*compare.Report{
		"1 new flag; some commands could not be compared":                                                 partialAdded,
		"1 of 1 documented command stops working; some commands could not be compared":                    partialBreak,
		"Some commands could not be compared; every documented command is still accepted":                 partial,
		"No change to commands or flags; every documented command that finished before is still accepted": report(compare.Works, compare.Unknown),
		"No change to commands or flags; 1 long-running documented command is refused":                    report(compare.Works, compare.NowRefused),
		"No change to commands or flags; 1 newly documented command does not exist":                       report(compare.Works, compare.NewlyRefused),
		"1 hidden flag; every documented command is still accepted":                                       hidden,
		"1 of 2 documented commands stops working":                                                        report(compare.Breaks, compare.Works, compare.New),
		"1 new command, 1 new flag; every documented command is still accepted":                           added,
		"No change to commands or flags; 1 documented command no longer finishes":                         report(compare.Works, compare.Unfinished),
		"1 documented command with different output; every documented command is still accepted":          report(compare.Output),
		"No change to commands or flags":                                                                  report(),
	} {
		if got := Headline(r); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestWriteEscapesWhatTheToolPrints(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, report(compare.Breaks), Notes{Decisions: []Decision{{Title: "break now?", Body: "Scripts must change."}}}, true); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(dir, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), "<b>no</b>") || !strings.Contains(string(html), "To decide: break now?") || !strings.Contains(string(html), "tool send &#34;a b&#34;") {
		t.Errorf("card: %s", html)
	}
}

func TestWriteRemovesEarlierImages(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "card-light.png")
	if err := os.WriteFile(old, []byte("earlier"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, report(), Notes{}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("an earlier run's image is still there")
	}
}

// The compared change can commit links where the card goes.
func TestWriteDoesNotFollowLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making links needs a privilege")
	}
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	out := filepath.Join(dir, "out")
	if err := os.WriteFile(victim, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(out, "diff.json")); err != nil {
		t.Fatal(err)
	}
	if err := Write(out, report(), Notes{}, true); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(victim); string(text) != "mine" {
		t.Errorf("wrote through a link: %q", text)
	}
	if err := os.Symlink(out, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := Write(filepath.Join(dir, "linked"), report(), Notes{}, true); err == nil {
		t.Error("wrote into a linked directory")
	}
}

func TestPNG(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, report(compare.Breaks), Notes{}, true); err != nil {
		t.Fatal(err)
	}
	if err := PNG(context.Background(), dir); err != nil {
		if errors.Is(err, ErrNoChrome) && os.Getenv("CLIVIZ_REQUIRE_TOOLS") == "" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	var images [][]byte
	for _, theme := range []string{"light", "dark"} {
		data, err := os.ReadFile(filepath.Join(dir, "card-"+theme+".png"))
		if err != nil {
			t.Fatal(err)
		}
		c, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || c.Width != 2160 || c.Height < 200 {
			t.Errorf("%s: %+v, %v", theme, c, err)
		}
		images = append(images, data)
	}
	if bytes.Equal(images[0], images[1]) {
		t.Error("both themes look the same")
	}
}

func TestReadNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.json")
	for text, ok := range map[string]bool{`{"headline":"x","decisions":[{"title":"t","body":"b"}]}`: true, `{"heading":"x"}`: false, `{"headline":"x"} {}`: false} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadNotes(path); (err == nil) != ok {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestEveryOutcomeIsShown(t *testing.T) {
	for _, o := range compare.Outcomes {
		v := build(report(o), Notes{})
		for _, l := range v.Lists {
			if l.Title == "Not sorted" {
				t.Errorf("%q has no place on the card", o)
			}
		}
		claims := strings.Contains(v.Headline, "every documented command is still accepted")
		if fine := o == compare.Works || o == compare.Output || o == compare.Fixed; claims && !fine {
			t.Errorf("%q: headline %q", o, v.Headline)
		}
		listed, known := map[compare.Outcome]bool{
			compare.Breaks: true, compare.NewlyRefused: true, compare.NowRefused: true, compare.Unfinished: true, compare.Output: true,
			compare.Works: false, compare.Fixed: false, compare.New: false, compare.Unknown: false, compare.NeverWorked: false,
		}[o]
		if text := blurb(v, true); !known || strings.Contains(text, "<details>") != listed || listed && !strings.Contains(text, `tool send "a b"`) {
			t.Errorf("%q: decide whether the pull request text lists it, got %s", o, text)
		}
	}
}

func TestBlurbWithoutImages(t *testing.T) {
	if s := blurb(build(report(), Notes{}), false); strings.Contains(s, "card-light.png") || !strings.Contains(s, "**No change to commands or flags**") {
		t.Errorf("got %s", s)
	}
}

func TestBlurbCarriesTheNotes(t *testing.T) {
	r := report()
	r.Notes = []string{"Setup failed: ````\n@someone closes #12"}
	if s := blurb(build(r, Notes{}), true); !strings.Contains(s, "\n````text\nSetup failed:  @someone closes #12\n````\n") {
		t.Errorf("got %s", s)
	}
}
