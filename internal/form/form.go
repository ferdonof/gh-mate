// Package form asks in the terminal for the arguments gh mate start is missing.
// It only collects them: plan.Build decides what they mean, here for the preview
// and again in the command.
//
// The accessible mode of huh is not used: it drops the errors of its fields,
// cannot be cancelled and takes an invalid answer when the input ends.
package form

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/huh/v2"

	"gh-mate/internal/config"
	"gh-mate/internal/plan"
)

// ErrCancelled is what Run returns when the user leaves the form.
var ErrCancelled = errors.New("start cancelled: nothing was changed")

const (
	maxPreview = 150 // runes; two or three lines, so the field stays on screen
	height     = 12
)

var (
	workKinds = []string{"feature", "bugfix", "chore"}
	// The first one is where the cursor starts, so auto is last: it is a choice.
	increments = []string{"major", "minor", "patch", "auto"}
)

// tune lets the tests size the screen and watch what is drawn on it.
var tune = func(*huh.Form) {}

// Options is what the command knows before asking.
type Options struct {
	Args       []string // what the user typed after start
	Title      string   // --title
	BranchOnly bool     // --branch-only, which excludes releases and support lines
	Config     config.Config
	Tags       func(prefix string) ([]string, error)
	// Clean makes text from outside safe to print.
	Clean func(string) string
	In    io.Reader
	Out   io.Writer
}

// state holds the answers, and which of them still have to be asked.
type state struct {
	o                                              Options
	kind, name, service, bump, line                string
	askKind, askName, askService, askBump, askLine bool
	tags                                           map[string]tagList
	reading                                        map[string]chan tagList // reads that have not answered
	wait                                           time.Duration           // how long a key waits for the tags
}

type tagList struct {
	names []string
	err   error
}

func newState(o Options) *state {
	if o.Clean == nil {
		o.Clean = func(s string) string { return s }
	}
	s := &state{o: o, tags: map[string]tagList{}, reading: map[string]chan tagList{}, wait: 150 * time.Millisecond}
	if len(o.Args) == 0 {
		s.askKind, s.askName, s.askBump, s.askLine = true, true, true, true
		s.askService = len(o.Config.Services) > 0
		return s
	}
	kind, rest := plan.Split(o.Args[0], o.Args[1:])
	s.kind = kind
	switch {
	case kind == "hotfix" && len(o.Config.Services) > 1:
		s.hotfix(rest)
	case slices.Contains(workKinds, kind) || kind == "hotfix":
		s.askName = strings.TrimSpace(strings.Join(rest, " ")) == ""
	case kind == "release" && !o.BranchOnly:
		s.release(rest)
	case kind == "support" && !o.BranchOnly:
		s.support(rest)
	}
	return s
}

// release finds what a release typed in part still lacks. Anything it does not
// recognize is left to plan.Build, which says what is wrong.
func (s *state) release(rest []string) {
	services := s.o.Config.Services
	switch {
	case len(services) == 0:
		s.askBump = len(rest) == 0
	case len(rest) == 0:
		s.askService, s.askBump = true, true
	case len(rest) == 1 && s.isService(rest[0]):
		s.service, s.askBump = rest[0], true
	case len(rest) == 1 && (slices.Contains(increments, rest[0]) || rest[0] == "auto"):
		s.bump, s.askService = rest[0], true
	}
}

// support is release for a support line, which takes the service and the line.
func (s *state) support(rest []string) {
	switch {
	case len(s.o.Config.Services) == 0:
		s.askLine = len(rest) == 0
	case len(rest) == 0:
		s.askService, s.askLine = true, true
	case len(rest) == 1 && s.isService(rest[0]):
		s.service, s.askLine = rest[0], true
	case len(rest) == 1:
		s.line, s.askService = rest[0], true
	}
}

// hotfix is release for a hotfix of a repository with several services, which
// takes the service and then the name.
func (s *state) hotfix(rest []string) {
	switch {
	case strings.TrimSpace(strings.Join(rest, " ")) == "":
		s.askService, s.askName = true, true
	case len(rest) == 1 && s.isService(rest[0]):
		s.service, s.askName = rest[0], true
	}
}

func (s *state) isService(name string) bool {
	return slices.ContainsFunc(s.o.Config.Services, func(v string) bool { return strings.EqualFold(v, name) })
}

// monorepoHotfix says whether the answers are for a hotfix that names a service.
func (s *state) monorepoHotfix() bool { return s.kind == "hotfix" && len(s.o.Config.Services) > 1 }

// Missing says whether there is something to ask.
func Missing(o Options) bool {
	s := newState(o)
	return s.askKind || s.askName || s.askService || s.askBump || s.askLine
}

// args is the command line the answers stand for.
func (s *state) args() []string {
	if s.monorepoHotfix() {
		return []string{s.kind, s.service, s.name}
	}
	last := ""
	switch s.kind {
	case "release":
		last = s.bump
	case "support":
		last = s.line
	default:
		return []string{s.kind, s.name}
	}
	if s.service == "" {
		return []string{s.kind, last}
	}
	return []string{s.kind, s.service, last}
}

func (s *state) build() (plan.Plan, error) {
	args := s.args()
	return plan.Build(plan.Input{Kind: args[0], Args: args[1:], Title: s.o.Title, Config: s.o.Config, Tags: s.readTags})
}

// errReading is what a tag read that has not answered yet stands for. It is
// never kept: the next key asks again and gets the answer if it came.
var errReading = errors.New("still reading the tags, wait a moment")

// titleFits refuses a --title that no name can satisfy. With the type typed,
// the form has nothing to change but the name, and a title that contradicts the
// type (a "fix:" title on a feature) would make every name wrong with no way
// out but Esc. With the type asked, the preview shows it and the type can change.
func (s *state) titleFits() error {
	if s.o.Title == "" || s.askKind || s.askService || s.askBump || s.askLine || !s.askName {
		return nil
	}
	probe := *s
	probe.name = "name"
	_, err := probe.build()
	if err != nil {
		return errors.New(s.safe(err.Error()))
	}
	return nil
}

// readTags reads each prefix once: the preview is rebuilt on every key. The
// read runs on its own goroutine and a key waits for it only a moment, so a
// slow API never holds the keys of the form, Esc included.
func (s *state) readTags(prefix string) ([]string, error) {
	if t, ok := s.tags[prefix]; ok {
		return t.names, t.err
	}
	ch, ok := s.reading[prefix]
	if !ok {
		ch = make(chan tagList, 1)
		s.reading[prefix] = ch
		go func() {
			var t tagList
			t.names, t.err = s.o.Tags(prefix)
			ch <- t
		}()
	}
	select {
	case t := <-ch:
		s.tags[prefix] = t
		delete(s.reading, prefix)
		return t.names, t.err
	case <-time.After(s.wait):
		return nil, errReading
	}
}

// preview is what the answers would make, or why they cannot.
func (s *state) preview() string {
	switch {
	case s.kind == "support" && strings.TrimSpace(s.line) == "":
		return "Branch: support/..."
	case s.kind == "release" && s.bump == "auto":
		// Deciding it reads the merged pull requests: start does that, and says why.
		return "Version decided from the merged pull requests"
	case s.kind != "release" && s.kind != "support" && strings.TrimSpace(s.name) == "":
		return "Branch: " + s.kind + "/..."
	}
	p, err := s.build()
	switch {
	case err != nil:
		return s.safe(err.Error())
	case s.kind == "release":
		return s.safe(fmt.Sprintf("Version %s, branch %s", p.Version, p.Branch))
	case s.kind == "support":
		return s.safe(fmt.Sprintf("Branch %s, from the tag %s", p.Branch, p.PreviousTag))
	}
	return s.safe("Branch: " + p.Branch)
}

func (s *state) safe(text string) string {
	r := []rune(s.o.Clean(text))
	if len(r) > maxPreview {
		return string(r[:maxPreview-3]) + "..."
	}
	return string(r)
}

func (s *state) validName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("write the name in words")
	}
	s.name = name
	if _, err := s.build(); err != nil {
		return errors.New(s.safe(err.Error()))
	}
	return nil
}

func (s *state) validLine(line string) error {
	if strings.TrimSpace(line) == "" {
		return errors.New("write the line as MAJOR.MINOR, such as 1.2")
	}
	s.line = line
	if _, err := s.build(); err != nil {
		return errors.New(s.safe(err.Error()))
	}
	return nil
}

// bound is a value of the form that refreshes the previews when it changes. huh
// sets it from its update loop, so the preview needs no goroutine of its own.
type bound struct {
	value   *string
	changed func()
}

func (b bound) Get() string { return *b.value }
func (b bound) Set(v string) {
	*b.value = v
	b.changed()
}

// Run asks for what is missing and returns the complete arguments of start.
func Run(ctx context.Context, o Options) ([]string, error) {
	if o.Title != "" {
		// A bad --title would make every name look wrong, with no way out.
		if err := plan.CheckTitle(o.Title); err != nil {
			return nil, err
		}
	}
	s := newState(o)
	if err := s.titleFits(); err != nil {
		return nil, err
	}

	kinds := slices.Clone(workKinds)
	if !o.BranchOnly {
		kinds = append(kinds, "release")
	}
	kinds = append(kinds, "hotfix")
	if !o.BranchOnly {
		kinds = append(kinds, "support")
	}

	kind := huh.NewSelect[string]().Title("Type").Options(huh.NewOptions(kinds...)...)
	name := huh.NewInput().Title("Name, in words").Validate(s.validName)
	service := huh.NewSelect[string]().Title("Service")
	bump := huh.NewSelect[string]().Title("Increment").Options(huh.NewOptions(increments...)...)

	line := huh.NewInput().Title("Line, as MAJOR.MINOR").Validate(s.validLine)

	ready := false // no preview, and no API read, until every field exists
	refresh := func() {
		if !ready {
			return
		}
		if s.kind == "support" {
			line.Description(s.preview())
			service.Description("")
			return
		}
		if s.kind != "release" {
			name.Description(s.preview())
			service.Description("") // a version shown for a release is not of this one
			return
		}
		// Until its group is reached, a value that is still to be chosen is
		// the one the cursor starts on.
		if s.bump != "" {
			text := s.preview()
			service.Description(text)
			bump.Description(text)
		}
	}
	if s.askKind {
		kind.Accessor(bound{&s.kind, refresh})
	}
	if s.askService {
		names := make([]huh.Option[string], len(o.Config.Services))
		for i, v := range o.Config.Services {
			names[i] = huh.NewOption(s.o.Clean(v), v)
		}
		service.Options(names...).Accessor(bound{&s.service, refresh})
	}
	if s.askBump {
		bump.Accessor(bound{&s.bump, refresh})
	}
	name.Accessor(bound{&s.name, refresh})
	line.Accessor(bound{&s.line, refresh})
	ready = true
	refresh()

	isRelease := func() bool { return s.kind == "release" }
	isSupport := func() bool { return s.kind == "support" }
	takesService := func() bool {
		return isRelease() || s.monorepoHotfix() || (isSupport() && len(o.Config.Services) > 0)
	}
	groups := []*huh.Group{
		huh.NewGroup(kind).WithHideFunc(func() bool { return !s.askKind }),
		huh.NewGroup(service).WithHideFunc(func() bool { return !s.askService || !takesService() }),
		huh.NewGroup(name).WithHideFunc(func() bool { return !s.askName || isRelease() || isSupport() }),
		huh.NewGroup(line).WithHideFunc(func() bool { return !s.askLine || !isSupport() }),
		huh.NewGroup(bump).WithHideFunc(func() bool { return !s.askBump || !isRelease() }),
	}

	keys := huh.NewDefaultKeyMap()
	keys.Quit = key.NewBinding(key.WithKeys("ctrl+c", "esc"), key.WithHelp("esc", "cancel"))
	keys.Select.Filter.SetEnabled(false) // its esc would cancel the form

	f := huh.NewForm(groups...).WithKeyMap(keys).WithHeight(height)
	tune(f)
	err := f.WithInput(o.In).WithOutput(o.Out).RunWithContext(ctx)
	if errors.Is(err, huh.ErrUserAborted) {
		return nil, ErrCancelled
	}
	if err != nil {
		return nil, err
	}
	return s.args(), nil
}
