package cmd

import (
	"io"
	"strings"
	"testing"
	"time"
)

const (
	enter = "\r"
	down  = "\x1b[B"
	esc   = "\x1b"
	ctrlC = "\x03"
)

// keyboard is a user at a terminal: one key at a time, with a pause so that the
// form is ready for it, since it drops what arrives before. The form draws
// nothing on a buffer, so there is no signal to wait for: the pauses are wide
// enough for a slow CI runner. A script the form does not finish ends in Ctrl-C,
// so a broken form fails the test instead of hanging it.
type keyboard struct {
	keys    []string
	started bool
}

func typing(parts ...string) *keyboard {
	k := &keyboard{}
	for _, p := range parts {
		if strings.HasPrefix(p, "\x1b") {
			k.keys = append(k.keys, p)
			continue
		}
		for _, r := range p {
			k.keys = append(k.keys, string(r))
		}
	}
	return k
}

func (k *keyboard) Read(p []byte) (int, error) {
	if len(k.keys) == 0 {
		time.Sleep(3 * time.Second)
		return copy(p, ctrlC), io.EOF
	}
	pause := 300 * time.Millisecond
	if !k.started {
		pause, k.started = 1500*time.Millisecond, true
	}
	time.Sleep(pause)
	n := copy(p, k.keys[0])
	k.keys = k.keys[1:]
	return n, nil
}

func TestStartWithoutArgumentsAsksForTypeAndName(t *testing.T) {
	e := newStartEnv(t)
	e.serve("bugfix/fix-login")
	e.postPages[pullsPost] = prJSON(9, "bugfix/fix-login", "develop")
	e.in = typing(down, enter, "fix login", enter)

	if err := e.run(true, "", "start"); err != nil {
		t.Fatalf("%v\n%q", err, e.out.String())
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "bugfix/fix-login" {
		t.Errorf("current branch = %q", got)
	}
	if len(e.posts) != 1 || !strings.Contains(e.posts[0], `"title":"Fix login"`) {
		t.Errorf("posts = %v", e.posts)
	}
	if !strings.Contains(e.out.String(), "bugfix/fix-login") {
		t.Errorf("output = %q", e.out.String())
	}
}

func TestStartFormKeepsTheFlags(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/login")
	e.in = typing("login", enter)
	before := gitIn(t, e.dir, "for-each-ref", "refs/heads")

	if err := e.run(true, "", "start", "feature", "--dry-run", "--title", "My title"); err != nil {
		t.Fatalf("%v\n%q", err, e.out.String())
	}
	if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref", "refs/heads") != before {
		t.Errorf("a dry run changed something: %v", e.posts)
	}
	if out := e.out.String(); !strings.Contains(out, "My title") || !strings.Contains(out, dryRunDone) {
		t.Errorf("output = %q", out)
	}
}

func TestStartFormForAReleaseAsksForServiceAndBump(t *testing.T) {
	e, _ := releaseWithHistory(t)
	// release is the fourth type; one service; minor is the second increment.
	e.in = typing(down, down, down, enter, enter, down, enter)

	if err := e.run(true, "", "start", "--dry-run"); err != nil {
		t.Fatalf("%v\n%q", err, e.out.String())
	}
	if out := e.out.String(); !strings.Contains(out, "release/billing-1.1.0") || !strings.Contains(out, "1.1.0") {
		t.Errorf("output = %q", out)
	}
}

func TestStartFormCancelChangesNothing(t *testing.T) {
	for name, key := range map[string]string{"ctrl-c": ctrlC, "esc": esc} {
		t.Run(name, func(t *testing.T) {
			e := newStartEnv(t)
			e.pages[cfgDevelop] = "HTTP 404"
			e.in = typing(key)
			before := gitIn(t, e.dir, "for-each-ref")

			err := e.run(true, "", "start")
			if err == nil || !strings.Contains(err.Error(), "cancelled: nothing was changed") {
				t.Errorf("err = %v", err)
			}
			if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
				t.Errorf("a cancelled form changed something: %v", e.posts)
			}
		})
	}
}

func TestStartMissingArgumentsStillFailWithoutAForm(t *testing.T) {
	for _, tc := range []struct {
		interactive bool
		args        []string
		want        string
	}{
		{false, []string{"start"}, "requires at least 1 arg(s), only received 0"},
		{true, []string{"start", "--no-interactive"}, "requires at least 1 arg(s), only received 0"},
		{false, []string{"start", "feature"}, "usage: gh mate start feature <name in words>"},
		{true, []string{"start", "feature", "--no-interactive"}, "usage: gh mate start feature <name in words>"},
	} {
		e := newStartEnv(t)
		e.pages[cfgDevelop] = "HTTP 404"
		e.in = typing("x", enter)
		if err := e.run(tc.interactive, "", tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v interactive=%v: err = %v", tc.args, tc.interactive, err)
		}
		if len(e.posts) != 0 {
			t.Errorf("posts = %v", e.posts)
		}
	}
}

func TestStartFormAsksOnlyTheIncrementWhenTheServiceIsGiven(t *testing.T) {
	e, _ := releaseWithHistory(t)
	e.pages[e.prList("release/billing-1.0.1")] = "[]"
	e.in = typing(down, down, enter)

	if err := e.run(true, "", "start", "release", "billing", "--dry-run"); err != nil {
		t.Fatalf("%v\n%q", err, e.out.String())
	}
	if out := e.out.String(); !strings.Contains(out, "release/billing-1.0.1") {
		t.Errorf("output = %q", out)
	}
}

func TestStartFormWithBranchOnlyDoesNotOfferARelease(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	// the fourth type is hotfix when release is not offered
	e.in = typing(down, down, down, enter, "login", enter)

	if err := e.run(true, "", "start", "--branch-only"); err != nil {
		t.Fatalf("%v\n%q", err, e.out.String())
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "hotfix/login" {
		t.Errorf("current branch = %q", got)
	}
}
