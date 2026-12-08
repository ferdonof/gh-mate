package account

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Fetching from one repository and pushing to another would make gh mate force
// push or delete branches somewhere it never verified.
func TestOriginRefusesAPushURLForAnotherRepository(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	const fetch = "https://github.com/Acme/gh-mate.git"
	for _, c := range []struct {
		name   string
		config [][]string
		ok     bool
	}{
		{"no push url", nil, true},
		{"same repository over ssh", [][]string{{"remote.origin.pushurl", "git@github.com:acme/gh-mate.git"}}, true},
		{"another repository", [][]string{{"remote.origin.pushurl", "https://github.com/mallory/gh-mate.git"}}, false},
		{"another host", [][]string{{"remote.origin.pushurl", "https://evil.example/acme/gh-mate.git"}}, false},
		{"a local mirror", [][]string{{"remote.origin.pushurl", "/srv/mirror.git"}}, false},
		{"one of two", [][]string{
			{"--add", "remote.origin.pushurl", fetch},
			{"--add", "remote.origin.pushurl", "https://github.com/mallory/gh-mate.git"},
		}, false},
		{"pushInsteadOf", [][]string{{"url.https://github.com/mallory/.pushInsteadOf", "https://github.com/Acme/"}}, false},
	} {
		dir := t.TempDir()
		run := func(args ...string) {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		run("init", "-q")
		run("remote", "add", "origin", fetch)
		for _, kv := range c.config {
			run(append([]string{"config"}, kv...)...)
		}
		r, err := Origin(dir)
		if c.ok && (err != nil || r.Repo != "gh-mate") {
			t.Errorf("%s: %v %+v", c.name, err, r)
		}
		if !c.ok && (err == nil || !strings.Contains(err.Error(), "push")) {
			t.Errorf("%s must be refused, got %v %+v", c.name, err, r)
		}
	}
}
