// Package gittest keeps the tests that run git away from the repository they are
// started in.
package gittest

import (
	"os"
	"os/exec"
	"strings"
)

// Isolate removes the variables that bind git to one repository. A git hook
// exports some of them, and the git commands a test runs in its own temporary
// repository would then read or write the real one. Call it from TestMain.
func Isolate() {
	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		panic("cannot isolate the tests from the surrounding repository: " + err.Error())
	}
	for _, name := range strings.Fields(string(out)) {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
}
