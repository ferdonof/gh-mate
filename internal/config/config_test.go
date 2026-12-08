package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultsWithoutFile(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), ".gh-mate"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Main != "main" || len(c.Services) != 0 {
		t.Errorf("got %+v", c)
	}
}

func TestParseDesignExample(t *testing.T) {
	src := `[mate]
    main = master            # o master; por defecto, main

[services]                 # solo en monorepos
    list = billing mailController reportworker
`
	c, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if c.Main != "master" {
		t.Errorf("main = %q", c.Main)
	}
	want := []string{"billing", "mailController", "reportworker"}
	if !reflect.DeepEqual(c.Services, want) {
		t.Errorf("services = %v", c.Services)
	}
}

func TestParseEmptyKeepsDefaults(t *testing.T) {
	c, err := Parse([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if c.Main != "main" || len(c.Services) != 0 {
		t.Errorf("got %+v", c)
	}
}

func TestParseIgnoresModelRules(t *testing.T) {
	c, err := Parse([]byte("[model]\n    namePattern = x\n    maxBranchLength = 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Main != "main" {
		t.Errorf("got %+v", c)
	}
}

func TestParseInvalidSyntax(t *testing.T) {
	if _, err := Parse([]byte("[mate\n main = x\n")); err == nil {
		t.Error("expected syntax error")
	}
}

func TestParseInvalidMain(t *testing.T) {
	for _, bad := range []string{"Main", "a b", "-x"} {
		_, err := Parse([]byte("[mate]\n    main = \"" + bad + "\"\n"))
		if err == nil || !strings.Contains(err.Error(), "mate.main") {
			t.Errorf("main=%q: err = %v", bad, err)
		}
	}
}

func TestLoadReadsFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".gh-mate")
	if err := os.WriteFile(p, []byte("[mate]\n    main = master\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil || c.Main != "master" {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestParseDoesNotLetAValueForgeAnotherKey(t *testing.T) {
	// A quoted value with an escaped newline must stay one value.
	c, err := Parse([]byte("[mate]\n    main = \"x\\nservices.list=forged\"\n"))
	if err == nil {
		t.Fatalf("expected the value to be rejected as a branch name, got %+v", c)
	}
	if len(c.Services) != 0 {
		t.Errorf("services were forged: %v", c.Services)
	}
	c, err = Parse([]byte("[services]\n    list = \"a\\nmate.main=Bad b\"\n"))
	// Rejecting the file is the safest outcome; accepting it must not forge main.
	if err == nil && c.Main != "main" {
		t.Errorf("main was forged: %q", c.Main)
	}
}

func TestParseDoesNotFollowIncludes(t *testing.T) {
	dir := t.TempDir()
	inc := filepath.Join(dir, "inc")
	if err := os.WriteFile(inc, []byte("[mate]\n    main = included\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte("[include]\n    path = " + inc + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Main != "main" {
		t.Errorf("an include was followed: %+v", c)
	}
}

func TestParseRejectsHostileServiceNames(t *testing.T) {
	for _, list := range []string{"../x", "a/b", "-x", "a?b", "a#b", "ok ../evil", "a\\\\u001b[31m", "billing Billing"} {
		_, err := Parse([]byte("[services]\n    list = \"" + list + "\"\n"))
		if err == nil || !strings.Contains(err.Error(), "services.list") {
			t.Errorf("%q: err = %v", list, err)
		}
	}
	c, err := Parse([]byte("[services]\n    list = billing mailController x.y_z-1\n"))
	if err != nil || len(c.Services) != 3 {
		t.Errorf("valid names: %+v %v", c, err)
	}
}

func TestParseCommitConvention(t *testing.T) {
	c, err := Parse([]byte("[commits]\n    convention = conventional\n"))
	if err != nil || c.Convention != "conventional" {
		t.Errorf("got %+v %v", c, err)
	}
	// An unknown convention is an error: ignoring it would enforce nothing.
	if _, err := Parse([]byte("[commits]\n    convention = gitmoji\n")); err == nil {
		t.Error("expected an error")
	}
}

func TestParseRefusesTheOldSection(t *testing.T) {
	_, err := Parse([]byte("[flow]\n    main = trunk\n"))
	if err == nil || !strings.Contains(err.Error(), "[mate]") {
		t.Errorf("err = %v", err)
	}
}

func TestParseServiceFolders(t *testing.T) {
	c, err := Parse([]byte("[service \"Billing\"]\n    path = services/billing\n[services]\n    list = billing mailController x.y\n[service \"x.y\"]\n    path = .apps/x_y-1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Paths) != 2 || c.Paths["billing"] != "services/billing" || c.Paths["x.y"] != ".apps/x_y-1" {
		t.Errorf("paths = %q", c.Paths)
	}
}

// The file comes from a branch: a folder that is not plainly inside the
// repository, or a section that would be ignored in silence, is refused.
func TestParseRejectsHostileServiceFolders(t *testing.T) {
	const list = "[services]\n    list = billing mail\n"
	for _, path := range []string{"", "/etc", "../x", "a/../b", "a/..", ".", "./a", "a//b", "a/", "-x", "a/-x", "a b", "a*", "a?b",
		"a\\\\b", "a\\nb", "a\\tb", "servicios/facturación", strings.Repeat("a", 201)} {
		_, err := Parse([]byte(list + "[service \"billing\"]\n    path = \"" + path + "\"\n"))
		if err == nil || !strings.Contains(err.Error(), "service.billing.path") {
			t.Errorf("%q: err = %v", path, err)
		}
	}
	for name, extra := range map[string]string{
		"a service that is not listed": "[service \"other\"]\n    path = a\n",
		"a path without a value":       "[service \"billing\"]\n    path\n",
		"two folders":                  "[service \"billing\"]\n    path = a\n    path = b\n",
		"two sections for one service": "[service \"billing\"]\n    path = a\n[service \"Billing\"]\n    path = b\n",
		"an unknown key":               "[service \"billing\"]\n    paths = a\n",
		"no service name":              "[service]\n    path = a\n",
	} {
		if _, err := Parse([]byte(list + extra)); err == nil || !strings.Contains(err.Error(), "service") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
