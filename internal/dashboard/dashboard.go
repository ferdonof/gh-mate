// Package dashboard is the screen of gh mate dashboard. It only lists and lets
// the user choose: reading is given to it, and it runs nothing itself. A choice
// closes the screen and is returned, so the caller runs the real command with
// its own guards and output.
package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Row is one branch, or one pull request, of the list. Its texts come from the
// repository and the API: the screen neutralizes and cuts all of them.
type Row struct {
	Branch, Base          string
	Current               bool // the branch is the one checked out
	Fork                  bool // the PR comes from another repository
	Number                int  // 0 when there is no PR to act on
	Title, Author, URL    string
	State, Checks, Review string
	Unmet, Errors         []string
}

// Snapshot is what one read found. Errors are what could not be read.
type Snapshot struct {
	Rows   []Row
	Errors []string
}

// Request is the command the user chose.
type Request struct {
	Args []string // the arguments of gh mate
	// Branch is set when the command acts on the checked-out branch: it must
	// still be this one when it runs.
	Branch string
}

const (
	maxText     = 300 // runes of any text from outside
	maxName     = 80  // columns of a name inside a question or a note
	maxErrors   = 5
	detailLines = 8
	title       = "gh mate dashboard"
	help        = "up/down move · r ready · u update · f finish · a abort · g refresh · q quit    (* checked out)"
)

type loadedMsg Snapshot

// Model is the screen.
type Model struct {
	load          func() Snapshot
	snapshot      Snapshot
	loading       bool
	cursor        int
	selected      string // the row to be on after a read
	note          string
	question      string
	pending       Request // what a yes to the question runs
	chosen        *Request
	width, height int
}

// New is a screen that reads with load and starts on the row that Selected
// returned before, if it is still there.
func New(load func() Snapshot, selected string) Model {
	return Model{load: load, selected: selected, loading: true, width: 80}
}

func key(r Row) string { return r.Branch + "#" + strconv.Itoa(r.Number) }

// Request is the command the user chose, if any.
func (m Model) Request() (Request, bool) {
	if m.chosen == nil {
		return Request{}, false
	}
	return *m.chosen, true
}

// Selected identifies the row under the cursor, for the next New.
func (m Model) Selected() string { return m.selected }

func (m Model) read() tea.Cmd {
	load := m.load
	return func() tea.Msg { return loadedMsg(load()) }
}

// Init reads the list.
func (m Model) Init() tea.Cmd { return m.read() }

// Update handles a key, the size of the terminal or the end of a read.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case loadedMsg:
		m.snapshot, m.loading = Snapshot(msg), false
		m.cursor = max(0, slices.IndexFunc(m.snapshot.Rows, func(r Row) bool { return key(r) == m.selected }))
		m = m.move(0)
	case tea.KeyPressMsg:
		return m.press(msg.String())
	}
	return m, nil
}

func (m Model) move(by int) Model {
	if len(m.snapshot.Rows) > 0 {
		m.cursor = min(max(m.cursor+by, 0), len(m.snapshot.Rows)-1)
		m.selected = key(m.snapshot.Rows[m.cursor])
	}
	return m
}

func (m Model) press(k string) (tea.Model, tea.Cmd) {
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	// A question takes the next key, whatever it is: only y goes on.
	if m.question != "" {
		m.question = ""
		if k != "y" {
			m.note = "Cancelled: nothing was done"
			return m, nil
		}
		return m.choose(m.pending)
	}
	m.note = ""
	switch k {
	case "q", "esc":
		return m, tea.Quit
	case "up", "k":
		return m.move(-1), nil
	case "down", "j":
		return m.move(1), nil
	}
	if !slices.Contains([]string{"r", "u", "f", "a", "g"}, k) {
		return m, nil
	}
	if m.loading {
		m.note = "Still reading; wait for the list"
		return m, nil
	}
	if k == "g" {
		m.loading = true
		return m, m.read()
	}
	if len(m.snapshot.Rows) == 0 {
		return m, nil
	}
	return m.act(k, m.snapshot.Rows[m.cursor])
}

func (m Model) choose(r Request) (tea.Model, tea.Cmd) {
	m.chosen = &r
	return m, tea.Quit
}

func (m Model) act(k string, r Row) (tea.Model, tea.Cmd) {
	number := strconv.Itoa(r.Number)
	// Cut each name, not the sentence: the end of a question must stay.
	branch, base, by := short(r.Branch), short(r.Base), ""
	if r.Author != "" {
		by = " by " + short(r.Author)
	}
	switch k {
	case "r", "f":
		if r.Number <= 0 {
			m.note = fmt.Sprintf("%s has no open pull request to act on", branch)
			return m, nil
		}
		if k == "r" {
			return m.choose(Request{Args: []string{"ready", "--pr", number}})
		}
		m.pending = Request{Args: []string{"finish", "--pr", number}}
		m.question = fmt.Sprintf("Finish PR #%d%s (%s into %s)? It merges it and deletes the branch. [y/N]", r.Number, by, branch, base)
	case "u", "a":
		command := map[string]string{"u": "update", "a": "abort"}[k]
		switch {
		case r.Fork:
			m.note = fmt.Sprintf("PR #%d comes from a fork; %s only works on a branch of this repository", r.Number, command)
		case !r.Current:
			m.note = fmt.Sprintf("%s works on the checked-out branch; quit and run: git switch %s", command, branch)
		case k == "u":
			return m.choose(Request{Args: []string{command}, Branch: r.Branch})
		default:
			closing := ""
			if r.Number > 0 {
				closing = fmt.Sprintf("close PR #%d%s and ", r.Number, by)
			}
			m.pending = Request{Args: []string{command}, Branch: r.Branch}
			m.question = fmt.Sprintf("Abort %s: %sdelete the branch? abort shows what would be lost and asks again. [y/N]", branch, closing)
		}
	}
	return m, nil
}

// clean makes text from outside safe to draw: control, formatting and other
// unprintable characters could move the cursor or reorder what is read.
func clean(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n++; n > maxText {
			b.WriteString("...")
			break
		}
		switch {
		case r == '\n' || r == '\t':
			r = ' '
		case !unicode.IsPrint(r):
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func short(s string) string { return ansi.Truncate(clean(s), maxName, "...") }

// View draws the screen. The keys and the question come first, so a short
// terminal cuts the details and never what a key is about to do.
func (m Model) View() tea.View {
	var lines []string
	width := max(m.width, 20)
	// cut keeps a text on one line; wrap shows it whole.
	cut := func(s string) { lines = append(lines, ansi.Truncate(s, width, "...")) }
	wrap := func(s string) { lines = append(lines, strings.Split(ansi.Wrap(s, width, ""), "\n")...) }

	cut(title)
	wrap(help)
	switch {
	case m.question != "":
		wrap(m.question) // its names were cleaned when it was written
	case m.note != "":
		wrap(m.note)
	case m.loading:
		cut("Reading...")
	default:
		cut("")
	}
	for i, e := range m.snapshot.Errors {
		if i == maxErrors {
			cut(fmt.Sprintf("Error: %d more", len(m.snapshot.Errors)-i))
			break
		}
		wrap("Error: " + clean(e))
	}

	rows := m.snapshot.Rows
	if len(rows) == 0 && len(m.snapshot.Errors) == 0 && !m.loading {
		cut("No branches of the model and no open pull requests of yours")
	}
	branch := 0
	for _, r := range rows {
		branch = max(branch, min(ansi.StringWidth(clean(r.Branch)), 40))
	}
	first, last := 0, len(rows)
	if m.height > 0 {
		room := max(m.height-len(lines)-detailLines-1, 3)
		if len(rows) > room {
			first = min(max(m.cursor-room/2, 0), len(rows)-room)
			last = first + room
		}
	}
	for i := first; i < last; i++ {
		r := rows[i]
		mark := []byte("  ")
		if i == m.cursor {
			mark[0] = '>'
		}
		if r.Current {
			mark[1] = '*'
		}
		name := ansi.Truncate(clean(r.Branch), branch, "...")
		pad := strings.Repeat(" ", max(branch-ansi.StringWidth(name), 0))
		cut(fmt.Sprintf("%s %s%s  %s", mark, name, pad, summary(r)))
	}

	if len(rows) > 0 {
		lines = append(lines, details(rows[m.cursor], width)...)
	}
	if m.height > 0 && len(lines) >= m.height {
		lines = lines[:max(m.height-1, 1)]
	}
	v := tea.NewView(strings.Join(lines, "\n") + "\n")
	v.AltScreen = true
	return v
}

// summary is the state, checks and review of a row.
func summary(r Row) string {
	s := clean(r.State)
	if r.Number > 0 {
		s = fmt.Sprintf("#%d %s", r.Number, s)
	}
	if r.Checks != "" {
		s += "  checks: " + clean(r.Checks)
	}
	if r.Review != "" {
		s += "  review: " + clean(r.Review)
	}
	return s
}

// details is everything about the selected row, whole.
func details(r Row, width int) []string {
	lines := []string{""}
	add := func(s string) { lines = append(lines, strings.Split(ansi.Wrap(s, width, ""), "\n")...) }
	head := clean(r.Branch)
	if r.Base != "" {
		head += " into " + clean(r.Base)
	}
	if r.Fork {
		head += " (from a fork)"
	}
	add(head)
	for _, e := range r.Errors {
		add("Error: " + clean(e))
	}
	for _, u := range r.Unmet {
		add("  " + clean(u))
	}
	if r.Number > 0 {
		add(clean(r.Title) + "  (by " + clean(r.Author) + ")")
		add(clean(r.URL))
		add("Checks: " + clean(r.Checks))
		add("Review: " + clean(r.Review))
	}
	return lines
}

// Run shows the screen until the user quits or chooses an action.
func Run(ctx context.Context, m Model, in io.Reader, out io.Writer) (Model, error) {
	final, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return Model{}, nil // a quit like any other
	}
	if err != nil {
		return Model{}, fmt.Errorf("the dashboard could not run: %w", err)
	}
	done, ok := final.(Model)
	if !ok {
		return Model{}, errors.New("internal error: the dashboard ended in another screen")
	}
	return done, nil
}
