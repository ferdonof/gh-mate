package dashboard

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func press(key string) tea.KeyPressMsg {
	switch key {
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
}

func send(m Model, msgs ...tea.Msg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, msg := range msgs {
		next, c := m.Update(msg)
		m, cmd = next.(Model), c
	}
	return m, cmd
}

func keys(m Model, pressed ...string) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range pressed {
		m, cmd = send(m, press(k))
	}
	return m, cmd
}

func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

var sample = Snapshot{Rows: []Row{
	{Branch: "feature/a", Base: "develop", Current: true, Number: 7, State: "draft", Checks: "1 passed, 0 failed, 0 running", Review: "none yet", Title: "Add a", Author: "alice", URL: "https://github.com/acme/x/pull/7"},
	{Branch: "feature/b", Base: "develop", Number: 8, State: "ready", Checks: "none, 1 required not met", Review: "approved by 1", Unmet: []string{`required check "build" is missing on the head commit`}},
	{Branch: "feature/c", State: "no open PR"},
}}

// loaded is a screen whose first read finished.
func loaded(t *testing.T, s Snapshot, selected string) Model {
	t.Helper()
	m := New(func() Snapshot { return s }, selected)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("the screen must read when it opens")
	}
	m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 40}, cmd())
	return m
}

func screen(m Model) string { return ansi.Strip(m.View().Content) }

func has(t *testing.T, m Model, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(screen(m), p) {
			t.Errorf("the screen lacks %q:\n%s", p, screen(m))
		}
	}
}

func asked(t *testing.T, m Model, cmd tea.Cmd, branch string, args ...string) {
	t.Helper()
	r, ok := m.Request()
	if !ok || !quits(cmd) || !slices.Equal(r.Args, args) || r.Branch != branch {
		t.Errorf("request = %+v %v (quit %v), want %v on %q\n%s", r, ok, quits(cmd), args, branch, screen(m))
	}
}

func idle(t *testing.T, m Model, cmd tea.Cmd) {
	t.Helper()
	if r, ok := m.Request(); ok || quits(cmd) {
		t.Errorf("nothing may run: %+v, quit %v", r, quits(cmd))
	}
}

func TestTheListShowsStateChecksReviewAndKeys(t *testing.T) {
	m := loaded(t, sample, "")
	has(t, m, "feature/a", "#7 draft", "1 passed", "feature/b", "#8 ready", "required not met", "approved by 1", "feature/c", "no open PR",
		"r ready", "u update", "f finish", "a abort", "g refresh", "q quit", "Add a", "pull/7")
	m, _ = keys(m, "down")
	has(t, m, `required check "build" is missing`)
	if !m.View().AltScreen {
		t.Error("the screen must not scroll the terminal away")
	}
}

func TestActionsRunTheCommandOfTheSelectedRow(t *testing.T) {
	m, cmd := keys(loaded(t, sample, ""), "down", "r")
	asked(t, m, cmd, "", "ready", "--pr", "8")
	m, cmd = keys(loaded(t, sample, ""), "u")
	asked(t, m, cmd, "feature/a", "update")
}

func TestFinishAndAbortNeedAConfirmationAndPassNoOverride(t *testing.T) {
	m, cmd := keys(loaded(t, sample, ""), "down", "f")
	idle(t, m, cmd)
	has(t, m, "Finish PR #8", "feature/b", "[y/N]")
	m, cmd = keys(m, "y")
	asked(t, m, cmd, "", "finish", "--pr", "8")

	m, cmd = keys(loaded(t, sample, ""), "a")
	idle(t, m, cmd)
	has(t, m, "Abort feature/a", "PR #7", "[y/N]")
	m, cmd = keys(m, "y")
	asked(t, m, cmd, "feature/a", "abort")

	for _, other := range []string{"n", "enter", "esc", "q", "f", "Y"} {
		m, cmd = keys(loaded(t, sample, ""), "f", other)
		idle(t, m, cmd)
		if strings.Contains(screen(m), "[y/N]") {
			t.Errorf("%q must cancel", other)
		}
		m, cmd = keys(m, "y")
		idle(t, m, cmd)
	}
}

func TestActionsThatCannotApplyExplainWhy(t *testing.T) {
	for _, tc := range []struct {
		moves []string
		want  string
	}{
		{[]string{"down", "u"}, "git switch feature/b"},
		{[]string{"down", "a"}, "git switch feature/b"},
		{[]string{"down", "down", "r"}, "no open pull request"},
		{[]string{"down", "down", "f"}, "no open pull request"},
	} {
		m, cmd := keys(loaded(t, sample, ""), tc.moves...)
		idle(t, m, cmd)
		has(t, m, tc.want)
	}
	fork := Snapshot{Rows: []Row{{Branch: "feature/a", Fork: true, Number: 9, State: "ready"}}}
	m, cmd := keys(loaded(t, fork, ""), "a")
	idle(t, m, cmd)
	has(t, m, "fork")
}

func TestNothingActsWhileReadingAndQuitAlwaysWorks(t *testing.T) {
	m := New(func() Snapshot { return sample }, "")
	has(t, m, "Reading")
	for _, k := range []string{"r", "u", "f", "a", "g"} {
		next, cmd := keys(m, k)
		idle(t, next, cmd)
		if cmd != nil {
			t.Errorf("%q must wait for the read", k)
		}
	}
	for _, k := range []string{"q", "esc", "ctrl+c"} {
		next, cmd := keys(m, k)
		if _, ok := next.Request(); ok || !quits(cmd) {
			t.Errorf("%q must quit", k)
		}
	}
}

func TestRefreshReadsAgain(t *testing.T) {
	reads := 0
	m := New(func() Snapshot { reads++; return Snapshot{Rows: []Row{{Branch: "feature/a", State: "no open PR"}}} }, "")
	m, _ = send(m, m.Init()())
	m, cmd := keys(m, "g")
	if cmd == nil {
		t.Fatal("refresh must read")
	}
	has(t, m, "Reading")
	m, _ = send(m, cmd())
	if reads != 2 || strings.Contains(screen(m), "Reading") {
		t.Errorf("reads = %d:\n%s", reads, screen(m))
	}
}

func TestTheSelectionIsKeptByBranch(t *testing.T) {
	m, _ := keys(loaded(t, sample, ""), "down")
	m, cmd := keys(loaded(t, sample, m.Selected()), "r")
	asked(t, m, cmd, "", "ready", "--pr", "8")
}

func TestAFailedReadIsNeverShownAsEmpty(t *testing.T) {
	m := loaded(t, Snapshot{Errors: []string{"listing the pull requests: HTTP 500"}}, "")
	has(t, m, "Error: listing the pull requests: HTTP 500")
	if strings.Contains(screen(m), "No branches") {
		t.Errorf("a failed read is not an empty list:\n%s", screen(m))
	}
	has(t, loaded(t, Snapshot{}, ""), "No branches")
	has(t, loaded(t, Snapshot{Rows: []Row{{Branch: "feature/a", Number: 1, State: "ready", Checks: "error", Errors: []string{"reading the checks: HTTP 502"}}}}, ""), "checks: error", "Error: reading the checks: HTTP 502")
}

func TestHostileTextIsNeutralizedAndCut(t *testing.T) {
	bad := "x\x1b[2J\x1b]0;t\a\r\n\u202e\u009b" + strings.Repeat("A", 5000)
	m := loaded(t, Snapshot{
		Errors: []string{bad},
		Rows:   []Row{{Branch: bad, Base: bad, Number: 1, Title: bad, Author: bad, URL: bad, State: bad, Checks: bad, Review: bad, Unmet: []string{bad}, Errors: []string{bad}}},
	}, "")
	m, _ = keys(m, "f")
	raw := m.View().Content
	for _, r := range []string{"\x1b", "\a", "\r", "\u202e", "\u009b"} {
		if strings.Contains(raw, r) {
			t.Errorf("%q reached the screen", r)
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		if n := ansi.StringWidth(line); n > 100 {
			t.Errorf("a line is %d wide", n)
		}
	}
	if len(raw) > 10000 {
		t.Errorf("the screen is %d bytes", len(raw))
	}
}

func TestALongListScrollsWithTheCursor(t *testing.T) {
	var s Snapshot
	for i := range 60 {
		s.Rows = append(s.Rows, Row{Branch: "feature/n" + string(rune('A'+i)), State: "no open PR"})
	}
	m := loaded(t, s, "")
	m, _ = send(m, tea.WindowSizeMsg{Width: 80, Height: 20})
	for range 59 {
		m, _ = keys(m, "down")
	}
	has(t, m, "> ", s.Rows[59].Branch, "q quit")
	if n := strings.Count(screen(m), "\n"); n >= 20 {
		t.Errorf("%d lines do not fit in 20:\n%s", n, screen(m))
	}
}

// slow types one key per read, so the first read of the screen can finish.
type slow []string

func (s *slow) Read(p []byte) (int, error) {
	if len(*s) == 0 {
		time.Sleep(3 * time.Second)
		return copy(p, "\x03"), io.EOF
	}
	time.Sleep(150 * time.Millisecond)
	n := copy(p, (*s)[0])
	*s = (*s)[1:]
	return n, nil
}

func TestRunReturnsTheChoiceTypedOnTheRealProgram(t *testing.T) {
	in := slow{"f", "y"}
	m, err := Run(context.Background(), New(func() Snapshot { return sample }, ""), &in, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := m.Request(); !ok || !slices.Equal(r.Args, []string{"finish", "--pr", "7"}) {
		t.Errorf("request = %+v %v", r, ok)
	}
}

func TestTheQuestionAndTheKeysAreNeverCutOff(t *testing.T) {
	long := "feature/" + strings.Repeat("b", 1000)
	s := Snapshot{Rows: []Row{{Branch: long, Base: long, Author: long, Current: true, Number: 7, State: "ready"}}}
	for _, k := range []string{"f", "a"} {
		m := loaded(t, s, "")
		m, _ = send(m, tea.WindowSizeMsg{Width: 40, Height: 30})
		has(t, m, "q quit")
		m, _ = keys(m, k)
		has(t, m, "[y/N]", "PR #7", "q quit")
	}
	theirs := Snapshot{Rows: []Row{{Branch: "feature/a", Author: "bob", Current: true, Number: 7, State: "ready"}}}
	m, _ := keys(loaded(t, theirs, ""), "a")
	has(t, m, "close PR #7 by bob")
}
