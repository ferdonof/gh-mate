package form

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/charmbracelet/x/ansi"

	"gh-mate/internal/config"
)

// keys types one key per read, each one only once the form has drawn and gone
// quiet, since it drops what arrives before it is ready. It ends in Ctrl-C so
// that a script the form does not finish cannot hang the test.
type keys struct {
	script []string
	drawn  func() time.Time
}

func (k *keys) Read(p []byte) (int, error) {
	if len(k.script) == 0 {
		time.Sleep(3 * time.Second)
		return copy(p, "\x03"), io.EOF
	}
	const quiet = 250 * time.Millisecond
	for asked := time.Now(); time.Since(asked) < 10*time.Second; time.Sleep(10 * time.Millisecond) {
		if at := k.drawn(); !at.IsZero() && time.Since(at) > quiet && time.Since(asked) > quiet {
			break
		}
	}
	n := copy(p, k.script[0])
	k.script = k.script[1:]
	return n, nil
}

// screens runs the form on an 80x24 screen and returns everything it showed.
// The view hook of huh runs before the content is set, so it asks the form.
func screens(t *testing.T, o Options, typed ...string) (string, []string, error) {
	t.Helper()
	var mu sync.Mutex
	var shown strings.Builder
	var last time.Time
	old := tune
	t.Cleanup(func() { tune = old })
	tune = func(f *huh.Form) {
		f.WithProgramOptions(tea.WithWindowSize(80, 24)).WithViewHook(func(v tea.View) tea.View {
			mu.Lock()
			defer mu.Unlock()
			shown.WriteString(ansi.Strip(f.View()) + "\n")
			last = time.Now()
			return v
		})
	}
	in := &keys{script: typed, drawn: func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return last
	}}
	o.In, o.Out = in, io.Discard
	args, err := Run(context.Background(), o)
	mu.Lock()
	defer mu.Unlock()
	return shown.String(), args, err
}

func TestTheBranchIsShownWhileTheNameIsTyped(t *testing.T) {
	shown, args, err := screens(t, Options{Args: []string{"feature"}}, "M", "y", " ", "X", "\r")
	if err != nil || !slices.Equal(args, []string{"feature", "My X"}) {
		t.Fatalf("args = %q, err = %v", args, err)
	}
	for _, want := range []string{"Branch: feature/m ", "Branch: feature/my ", "Branch: feature/my-x"} {
		if !strings.Contains(shown, want) {
			t.Errorf("%q was never shown:\n%s", want, shown)
		}
	}
}

func TestABadNameIsRefusedAndExplained(t *testing.T) {
	shown, args, err := screens(t, Options{Args: []string{"feature"}}, "!", "\r", "a", "\r")
	if err != nil || !slices.Equal(args, []string{"feature", "!a"}) {
		t.Fatalf("args = %q, err = %v", args, err)
	}
	// The message wraps at the width of the screen.
	if !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(shown, "┃", " ")), " "), "no letter or digit") {
		t.Errorf("the reason was never shown:\n%s", shown)
	}
}

func TestTheVersionOfTheHighlightedIncrementIsShown(t *testing.T) {
	o := Options{
		Config: config.Config{Services: []string{"billing"}},
		Args:   []string{"release"},
		Tags:   func(string) ([]string, error) { return []string{"billing/1.2.3"}, nil },
	}
	shown, args, err := screens(t, o, "\r", "\x1b[B", "\r")
	if err != nil || !slices.Equal(args, []string{"release", "billing", "minor"}) {
		t.Fatalf("args = %q, err = %v", args, err)
	}
	for _, want := range []string{"Version 2.0.0, branch release/billing-2.0.0", "Version 1.3.0, branch release/billing-1.3.0"} {
		if !strings.Contains(shown, want) {
			t.Errorf("%q was never shown:\n%s", want, shown)
		}
	}
}

func TestAHotfixOfAMonorepoAsksForTheServiceAndThenTheName(t *testing.T) {
	o := Options{
		Config: config.Config{Services: []string{"billing", "mail"}},
		Tags:   func(string) ([]string, error) { return nil, nil }, // release is passed over
	}
	// hotfix is the fifth type; mail is the second service.
	shown, args, err := screens(t, o, "\x1b[B", "\x1b[B", "\x1b[B", "\x1b[B", "\r", "\x1b[B", "\r", "x", "\r")
	if err != nil || !slices.Equal(args, []string{"hotfix", "mail", "x"}) {
		t.Fatalf("args = %q, err = %v\n%s", args, err, shown)
	}
	if !strings.Contains(shown, "Branch: hotfix/x") {
		t.Errorf("the branch was never shown:\n%s", shown)
	}
}
