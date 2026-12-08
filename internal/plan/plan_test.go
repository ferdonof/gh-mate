package plan

import (
	"errors"
	"strings"
	"testing"

	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/model"
)

func tags(list ...string) func(string) ([]string, error) {
	return func(prefix string) ([]string, error) {
		var out []string
		for _, t := range list {
			if strings.HasPrefix(t, prefix) {
				out = append(out, t)
			}
		}
		return out, nil
	}
}

var cfg = config.Config{Main: "main", Services: []string{"billing", "mailController"}}

func TestTheWordsTheUserTypesBecomeTheBranchAndTheTitle(t *testing.T) {
	long := "permitir que el usuario recupere su contraseña desde el correo electrónico registrado"
	for _, c := range []struct {
		kind          string
		args          []string
		branch, title string
	}{
		{"feature/crear", []string{"sistema", "login"}, "feature/crear-sistema-login", "Crear sistema login"},
		{"feature/crear sistema login", nil, "feature/crear-sistema-login", "Crear sistema login"},
		{"feature", []string{"crear sistema login"}, "feature/crear-sistema-login", "Crear sistema login"},
		{"feature", []string{"crear-sistema-login"}, "feature/crear-sistema-login", "Crear sistema login"},
		{"bugfix", []string{"Añadir  sesión: usuario/clave (v2.1)"}, "bugfix/anadir-sesion-usuario-clave-v2.1", "Añadir sesión: usuario/clave (v2.1)"},
		{"chore", []string{"x..y", "--force", "$(rm)", "z.lock"}, "chore/x.y-force-rm-z-lock", "X..y --force $(rm) z.lock"},
		{"feature", []string{long}, "feature/permitir-que-el-usuario-recupere-su-contrasena-desde-el", "Permitir que el usuario recupere su contraseña desde el correo electrónico registrado"},
	} {
		p, err := Build(Input{Kind: c.kind, Args: c.args, Config: cfg})
		if err != nil || p.Branch != c.branch || p.Title != c.title {
			t.Errorf("%q %q: branch=%q title=%q err=%v", c.kind, c.args, p.Branch, p.Title, err)
			continue
		}
		if len(p.Branch) > 63 || p.Label != "" || p.Base != "develop" {
			t.Errorf("%+v", p)
		}
		if _, err := model.Parse(p.Branch); err != nil {
			t.Errorf("start must create names check accepts: %v", err)
		}
	}
}

func TestHotfixBranchesFromTheConfiguredMainAndCarriesTheLabel(t *testing.T) {
	c := config.Config{Main: "master"}
	p, err := Build(Input{Kind: "hotfix", Args: []string{"crash"}, Config: c})
	if err != nil {
		t.Fatal(err)
	}
	if p.Base != "master" || p.Target != "master" || p.Label != "release-type/patch" || p.Branch != "hotfix/crash" {
		t.Errorf("%+v", p)
	}
}

func TestInputThatNamesNothingOrIsHostileIsRejected(t *testing.T) {
	bad := []Input{
		{Kind: "feature", Config: cfg},
		{Kind: "feature/", Config: cfg},
		{Kind: "feature", Args: []string{"   "}, Config: cfg},
		{Kind: "feature", Args: []string{"!!!", "..."}, Config: cfg},
		{Kind: "feature", Args: []string{"bad\x1b[2Jname"}, Config: cfg},
		{Kind: "feature", Args: []string{strings.Repeat("a ", 150)}, Config: cfg},
		{Kind: "automated", Args: []string{"x"}, Config: cfg},
		{Kind: "develop/x", Config: cfg},
		{Kind: "nope", Args: []string{"x"}, Config: cfg},
		{Kind: "release/billing", Args: []string{"minor"}, Config: cfg},
		{Kind: "chore", Args: []string{"x"}, Title: "bad\x1b[2Jtitle", Config: cfg},
		{Kind: "chore", Args: []string{"x"}, Title: strings.Repeat("t", 201), Config: cfg},
		{Kind: "chore", Args: []string{"x"}, Title: "  ", Config: cfg},
	}
	for i, in := range bad {
		if p, err := Build(in); err == nil {
			t.Errorf("case %d (%+v): expected an error, got %+v", i, in, p)
		}
	}
}

func TestATitleOverrideIsUsedAsIs(t *testing.T) {
	p, err := Build(Input{Kind: "chore", Args: []string{"x"}, Title: "chore: my own title", Config: cfg})
	if err != nil || p.Title != "chore: my own title" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestReleaseComputesTheNextVersionFromTheLatestTag(t *testing.T) {
	in := Input{Kind: "release", Args: []string{"billing", "minor"}, Config: cfg,
		Tags: tags("billing/1.4.0", "billing/1.9.2", "billing/1.10.0", "mailController/7.0.0")}
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "release/billing-1.11.0" || p.Base != "develop" || p.Target != "main" ||
		p.Label != "release-type/minor" || p.Title != "release: billing 1.11.0" ||
		p.Service != "billing" || p.Version.String() != "1.11.0" || p.PreviousTag != "billing/1.10.0" {
		t.Errorf("%+v", p)
	}
}

func TestReleaseServiceKeepsItsNameInTheTagPrefixAndIsLowercaseInTheBranch(t *testing.T) {
	p, err := Build(Input{Kind: "release", Args: []string{"mailcontroller", "major"}, Config: cfg, Tags: tags("mailController/7.0.0")})
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "release/mailcontroller-8.0.0" || p.Service != "mailController" {
		t.Errorf("%+v", p)
	}
}

func TestReleaseWithoutServices(t *testing.T) {
	c := config.Config{Main: "main"}
	p, err := Build(Input{Kind: "release", Args: []string{"patch"}, Config: c, Tags: tags("1.2.3")})
	if err != nil || p.Branch != "release/1.2.4" || p.Title != "release: 1.2.4" || p.Service != "" {
		t.Errorf("%+v %v", p, err)
	}
	if _, err := Build(Input{Kind: "release", Args: []string{"x", "patch"}, Config: c, Tags: tags("1.2.3")}); err == nil {
		t.Error("a service was given but .gh-mate lists none")
	}
}

func TestReleaseRefusesWhatItCannotComputeSafely(t *testing.T) {
	cases := map[string]Input{
		"unknown service":       {Kind: "release", Args: []string{"ghost", "minor"}, Config: cfg, Tags: tags()},
		"bad increment":         {Kind: "release", Args: []string{"billing", "huge"}, Config: cfg, Tags: tags("billing/1.0.0")},
		"missing increment":     {Kind: "release", Args: []string{"billing"}, Config: cfg, Tags: tags("billing/1.0.0")},
		"no previous tag":       {Kind: "release", Args: []string{"billing", "minor"}, Config: cfg, Tags: tags("mailController/1.0.0")},
		"flag as service":       {Kind: "release", Args: []string{"--force", "minor"}, Config: cfg, Tags: tags()},
		"tags cannot be listed": {Kind: "release", Args: []string{"billing", "minor"}, Config: cfg, Tags: func(string) ([]string, error) { return nil, errors.New("boom") }},
	}
	for name, in := range cases {
		if p, err := Build(in); err == nil {
			t.Errorf("%s: expected an error, got %+v", name, p)
		}
	}
}

// The branch gh mate start creates must pass gh mate check, or the tool would
// create PRs that its own gate rejects.
func TestAReleaseCreatedByStartPassesCheck(t *testing.T) {
	list := []string{"billing/1.4.0", "billing/1.9.2"}
	for _, incr := range []string{"major", "minor", "patch"} {
		p, err := Build(Input{Kind: "release", Args: []string{"billing", incr}, Config: cfg, Tags: tags(list...)})
		if err != nil {
			t.Fatal(err)
		}
		vs, err := check.Validate(check.Input{Head: p.Branch, Base: p.Target, Labels: []string{p.Label}, Config: cfg, Tags: tags(list...)})
		if err != nil || len(vs) != 0 {
			t.Errorf("%s: %v %v", incr, vs, err)
		}
	}
}

func TestWithAConventionTheTitleCarriesThePrefixOfTheBranchType(t *testing.T) {
	c := config.Config{Main: "main", Convention: "conventional"}
	for _, tt := range []struct{ kind, name, title, want string }{
		{"feature", "create login", "", "feat: create login"},
		{"bugfix", "crash-on-save", "", "fix: crash on save"},
		{"hotfix", "crash", "", "fix: crash"},
		{"chore", "update deps", "", "chore: update deps"},
		{"feature", "login", "Add the login", "feat: Add the login"},
		{"feature", "login", "feat(ui)!: login", "feat(ui)!: login"},
		{"feature", "API key rotation", "", "feat: API key rotation"},
		{"feature", "feat: login", "", "feat: login"},
	} {
		p, err := Build(Input{Kind: tt.kind, Args: []string{tt.name}, Title: tt.title, Config: c})
		if err != nil || p.Title != tt.want {
			t.Errorf("%s %q %q: title=%q err=%v", tt.kind, tt.name, tt.title, p.Title, err)
		}
	}
	if _, err := Build(Input{Kind: "feature", Args: []string{"x"}, Title: "fix: x", Config: c}); err == nil {
		t.Error("a title of another type must be refused before anything is created")
	}
}

func TestAHotfixOfAMonorepoNamesItsService(t *testing.T) {
	for _, in := range []Input{
		{Kind: "hotfix", Args: []string{"MailController", "crash", "on send"}, Config: cfg},
		{Kind: "hotfix/mailcontroller", Args: []string{"crash on send"}, Config: cfg},
	} {
		p, err := Build(in)
		if err != nil || p.Branch != "hotfix/crash-on-send" || p.Title != "Crash on send" || p.Service != "mailController" ||
			p.Label != "release-type/patch" || p.ServiceLabel != "service/mailController" {
			t.Errorf("%q %q: %+v %v", in.Kind, in.Args, p, err)
		}
	}
	long := strings.Repeat("s", 43)
	for _, in := range []Input{
		{Kind: "hotfix", Args: []string{"crash"}, Config: cfg},
		{Kind: "hotfix", Args: []string{"billing"}, Config: cfg},
		{Kind: "hotfix", Args: []string{"billing", "  "}, Config: cfg},
		{Kind: "hotfix", Args: []string{"other", "crash"}, Config: cfg},
		// GitHub labels hold 50 characters.
		{Kind: "hotfix", Args: []string{long, "crash"}, Config: config.Config{Main: "main", Services: []string{long, "b"}}},
	} {
		if p, err := Build(in); err == nil {
			t.Errorf("%q: expected an error, got %+v", in.Args, p)
		}
	}
}

func TestAHotfixWithOneServiceOrNoneTakesNoServiceArgument(t *testing.T) {
	for service, services := range map[string][]string{"": nil, "billing": {"billing"}} {
		p, err := Build(Input{Kind: "hotfix", Args: []string{"billing", "crash"}, Config: config.Config{Main: "main", Services: services}})
		if err != nil || p.Branch != "hotfix/billing-crash" || p.Service != service || p.ServiceLabel != "" {
			t.Errorf("%v: %+v %v", services, p, err)
		}
	}
}

func TestNextPatchIsTheVersionAfterTheLatestTagOfTheService(t *testing.T) {
	p := Plan{Service: "billing"}
	if err := p.NextPatch(tags("billing/1.2.3", "billing/1.2.10", "mailController/9.0.0")); err != nil || p.Version.String() != "1.2.11" || p.PreviousTag != "billing/1.2.10" {
		t.Errorf("%+v %v", p, err)
	}
	p = Plan{}
	if err := p.NextPatch(tags("2.0.0")); err != nil || p.Version.String() != "2.0.1" || p.PreviousTag != "2.0.0" {
		t.Errorf("%+v %v", p, err)
	}
	p = Plan{Service: "billing"}
	if err := p.NextPatch(tags()); err != nil || p.PreviousTag != "" {
		t.Errorf("no tag yet is not an error: %+v %v", p, err)
	}
	if err := p.NextPatch(func(string) ([]string, error) { return nil, errors.New("down") }); err == nil {
		t.Error("tags that cannot be read are an error")
	}
}
