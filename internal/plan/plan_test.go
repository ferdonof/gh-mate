package plan

import (
	"errors"
	"strings"
	"testing"

	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/model"
	"gh-mate/internal/version"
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
		p.Label != "release-type/minor" || p.Title != "RELEASE billing v1.11.0" ||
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
	if err != nil || p.Branch != "release/1.2.4" || p.Title != "RELEASE v1.2.4" || p.Service != "" {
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

func TestReleaseAutoTakesTheIncrementFromTheDecisionOfTheCaller(t *testing.T) {
	var got [3]string
	in := Input{Kind: "release", Args: []string{"billing", "auto"}, Config: cfg, Tags: tags("billing/1.4.0", "billing/1.9.2", "mailController/7.0.0"),
		Auto: func(service, previousTag, base string) (Decision, error) {
			got = [3]string{service, previousTag, base}
			return Decision{Increment: "minor", Reason: "auto: minor (the reason)"}, nil
		}}
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if got != [3]string{"billing", "billing/1.9.2", "develop"} {
		t.Errorf("the caller must get the service, the previous tag and the base: %v", got)
	}
	if p.Branch != "release/billing-1.10.0" || p.Label != "release-type/minor" || p.Version.String() != "1.10.0" || p.AutoReason != "auto: minor (the reason)" {
		t.Errorf("%+v", p)
	}
	same, err := Build(Input{Kind: "release", Args: []string{"billing", "minor"}, Config: cfg, Tags: in.Tags})
	if err != nil || same.Branch != p.Branch || same.Title != p.Title || same.Label != p.Label || same.Body != p.Body {
		t.Errorf("the same release as a typed increment would make:\n%+v\n%+v (%v)", p, same, err)
	}
}

func TestReleaseAutoWithoutServicesAndItsErrors(t *testing.T) {
	c := config.Config{Main: "main"}
	auto := func(string, string, string) (Decision, error) { return Decision{Increment: "patch", Reason: "r"}, nil }
	p, err := Build(Input{Kind: "release", Args: []string{"auto"}, Config: c, Tags: tags("1.2.3"), Auto: auto})
	if err != nil || p.Branch != "release/1.2.4" {
		t.Errorf("%+v %v", p, err)
	}
	if _, err := Build(Input{Kind: "release", Args: []string{"auto"}, Config: c, Tags: tags("1.2.3")}); err == nil {
		t.Error("auto without a way to decide is an error, never a guess")
	}
	boom := func(string, string, string) (Decision, error) { return Decision{}, errors.New("nothing to release") }
	if _, err := Build(Input{Kind: "release", Args: []string{"auto"}, Config: c, Tags: tags("1.2.3"), Auto: boom}); err == nil || err.Error() != "nothing to release" {
		t.Errorf("the reason must reach the user as it is: %v", err)
	}
	wrong := func(string, string, string) (Decision, error) { return Decision{Increment: "huge"}, nil }
	if _, err := Build(Input{Kind: "release", Args: []string{"auto"}, Config: c, Tags: tags("1.2.3"), Auto: wrong}); err == nil {
		t.Error("an increment that is not major, minor or patch must be refused")
	}
	if _, err := Build(Input{Kind: "release", Args: []string{"auto"}, Config: c, Tags: tags(), Auto: auto}); err == nil {
		t.Error("with no previous tag there is nothing to increment, auto or not")
	}
	if _, err := Build(Input{Kind: "feature", Args: []string{"auto"}, Config: c, Auto: auto}); err != nil {
		t.Errorf("auto is only an increment: a feature called auto is still a feature: %v", err)
	}
}

// The title is only a default: --title changes it on purpose, and the branch
// does not depend on it.
func TestReleaseTitleIsRELEASEAndTheVersionUnlessItIsChangedOnPurpose(t *testing.T) {
	c := config.Config{Main: "main", Convention: "conventional"}
	p, err := Build(Input{Kind: "release", Args: []string{"minor"}, Config: c, Tags: tags("1.2.3")})
	if err != nil || p.Title != "RELEASE v1.3.0" || p.Branch != "release/1.3.0" {
		t.Errorf("%+v %v", p, err)
	}
	p, err = Build(Input{Kind: "release", Args: []string{"billing", "major"}, Title: "Billing, the big one", Config: cfg, Tags: tags("billing/1.4.0")})
	if err != nil || p.Title != "Billing, the big one" || p.Branch != "release/billing-2.0.0" {
		t.Errorf("--title must still win, and a release is not given a Conventional Commits prefix: %+v %v", p, err)
	}
}

func TestSupportIsCutFromTheLatestTagOfItsLine(t *testing.T) {
	single := config.Config{Main: "main"}
	p, err := Build(Input{Kind: "support", Args: []string{"1.2"}, Config: single, Tags: tags("1.1.0", "1.2.0", "1.2.3", "1.2.x", "1.3.0", "2.2.9", "billing/1.2.8")})
	if err != nil || p.Def.Kind != "support" || p.Branch != "support/1.2" || p.PreviousTag != "1.2.3" || p.Service != "" || p.Title != "" {
		t.Errorf("%+v %v", p, err)
	}
	// "support/1.2" names the type and the line at once, as feature/<words> does.
	if p, err = Build(Input{Kind: "support/1.2", Config: single, Tags: tags("1.2.0")}); err != nil || p.Branch != "support/1.2" || p.PreviousTag != "1.2.0" {
		t.Errorf("%+v %v", p, err)
	}
	for _, service := range []string{"billing", "Billing"} {
		p, err = Build(Input{Kind: "support", Args: []string{service, "1.2"}, Config: cfg, Tags: tags("billing/1.2.0", "billing/1.2.7", "billing/1.3.0", "mailController/1.2.9")})
		if err != nil || p.Branch != "support/billing-1.2" || p.PreviousTag != "billing/1.2.7" || p.Service != "billing" {
			t.Errorf("%s: %+v %v", service, p, err)
		}
	}
	p, err = Build(Input{Kind: "support", Args: []string{"mailController", "1.2"}, Config: cfg, Tags: tags("mailController/1.2.9")})
	if err != nil || p.Branch != "support/mailcontroller-1.2" || p.Service != "mailController" {
		t.Errorf("the branch is in lowercase, the service as written in .gh-mate: %+v %v", p, err)
	}
}

func TestSupportRefusesWhatItCannotCutAndSaysWhy(t *testing.T) {
	single := config.Config{Main: "main"}
	for _, c := range []struct {
		args  []string
		cfg   config.Config
		title string
		want  string
	}{
		{[]string{"4.0"}, single, "", "no tag"},
		{[]string{"1"}, single, "", "MAJOR.MINOR"},
		{[]string{"1.2.3"}, single, "", "MAJOR.MINOR"},
		{[]string{"1.x"}, single, "", "MAJOR.MINOR"},
		{nil, single, "", "line"},
		{[]string{"1.2", "extra"}, single, "", "line"},
		{[]string{"billing", "1.2"}, single, "", "MAJOR.MINOR"},
		{[]string{"1.2"}, cfg, "", "service"},
		{[]string{"other", "1.2"}, cfg, "", "service"},
		{[]string{"billing"}, cfg, "", "line"},
		{[]string{"1.2"}, single, "A title", "--title"},
	} {
		_, err := Build(Input{Kind: "support", Args: c.args, Config: c.cfg, Title: c.title, Tags: tags("1.2.0", "billing/1.2.0")})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v (title %q): err = %v, want %q", c.args, c.title, err, c.want)
		}
	}
	if _, err := Build(Input{Kind: "support", Args: []string{"1.2"}, Config: single, Tags: func(string) ([]string, error) { return nil, errors.New("boom") }}); err == nil {
		t.Error("tags that cannot be read stop it: it fails closed")
	}
}

func TestAHotfixOnASupportLineBranchesFromItAndGoesIntoIt(t *testing.T) {
	single := config.Config{Main: "main"}
	p, err := Build(Input{Kind: "hotfix", Args: []string{"fix", "totals"}, On: "support/1.2", Config: single, Tags: tags("1.2.3")})
	if err != nil || p.Branch != "hotfix/fix-totals" || p.Base != "support/1.2" || p.Target != "support/1.2" || p.Label != "release-type/patch" || p.Title != "Fix totals" {
		t.Errorf("%+v %v", p, err)
	}
	p, err = Build(Input{Kind: "hotfix", Args: []string{"billing", "fix", "totals"}, On: "support/billing-1.2", Config: cfg, Tags: tags("billing/1.2.3")})
	if err != nil || p.Base != "support/billing-1.2" || p.Service != "billing" || p.ServiceLabel != "service/billing" {
		t.Errorf("%+v %v", p, err)
	}
	// Without --on a hotfix is what it always was.
	if p, err = Build(Input{Kind: "hotfix", Args: []string{"fix", "totals"}, Config: single, Tags: tags("1.2.3")}); err != nil || p.Base != "main" || p.Target != "main" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestOnRefusesWhatIsNotTheSupportLineOfTheHotfix(t *testing.T) {
	single := config.Config{Main: "main"}
	for _, c := range []struct {
		kind string
		args []string
		cfg  config.Config
		on   string
		want string
	}{
		{"hotfix", []string{"fix"}, single, "main", "support"},
		{"hotfix", []string{"fix"}, single, "develop", "support"},
		{"hotfix", []string{"fix"}, single, "feature/x", "support"},
		{"hotfix", []string{"fix"}, single, "support/", "support"},
		{"hotfix", []string{"fix"}, single, "support/1.x", "MAJOR.MINOR"},
		{"hotfix", []string{"fix"}, single, "support/billing-1.2", "line"},
		{"hotfix", []string{"billing", "fix"}, cfg, "support/mailcontroller-1.2", "service"},
		{"hotfix", []string{"billing", "fix"}, cfg, "support/1.2", "line"},
		{"feature", []string{"login"}, single, "support/1.2", "--on"},
		{"release", []string{"minor"}, single, "support/1.2", "--on"},
		{"support", []string{"1.2"}, single, "support/1.2", "--on"},
	} {
		_, err := Build(Input{Kind: c.kind, Args: c.args, On: c.on, Config: c.cfg, Tags: tags("1.2.0", "billing/1.2.0")})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %v on %q: err = %v, want %q", c.kind, c.args, c.on, err, c.want)
		}
	}
}

func TestTheNextPatchOfAHotfixOnALineIsTheNextOfThatLineOnly(t *testing.T) {
	single := config.Config{Main: "main"}
	p, err := Build(Input{Kind: "hotfix", Args: []string{"fix"}, On: "support/1.2", Config: single, Tags: tags("1.2.0")})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.NextPatch(tags("1.1.9", "1.2.0", "1.2.3", "1.3.0", "2.0.1")); err != nil || p.Version.String() != "1.2.4" || p.PreviousTag != "1.2.3" {
		t.Errorf("%v %q %v", p.Version, p.PreviousTag, err)
	}
	p.Version, p.PreviousTag = version.Version{}, ""
	if err := p.NextPatch(tags("1.3.0", "2.0.1")); err == nil || !strings.Contains(err.Error(), "1.2") {
		t.Errorf("a line that has no tag cannot give a version: %v", err)
	}
	// The same hotfix without --on takes the latest tag of the repository.
	q, _ := Build(Input{Kind: "hotfix", Args: []string{"fix"}, Config: single, Tags: tags()})
	if err := q.NextPatch(tags("1.2.3", "2.0.1")); err != nil || q.Version.String() != "2.0.2" {
		t.Errorf("%v %v", q.Version, err)
	}
}
