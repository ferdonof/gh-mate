// Package config reads the per-repository .gh-flow file. It only holds what
// differs between repositories, never model rules.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var mainPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*$`)

// Config holds the per-repository parameters.
type Config struct {
	Main     string   // main branch, "main" by default
	Services []string // monorepo services; empty means one version for the repository
}

func defaults() Config { return Config{Main: "main"} }

// Load reads a .gh-flow file. A missing file yields the defaults.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- path is the repository's own .gh-flow, chosen by this program
	if errors.Is(err, os.ErrNotExist) {
		return defaults(), nil
	}
	if err != nil {
		return Config{}, err
	}
	return Parse(data)
}

// Parse reads .gh-flow content. The file uses git config syntax, so it is
// parsed by git itself (git config -f), which needs a real file.
func Parse(content []byte) (Config, error) {
	cfg := defaults()
	if len(bytes.TrimSpace(content)) == 0 {
		return cfg, nil
	}
	tmp, err := os.CreateTemp("", "gh-flow-*.cfg")
	if err != nil {
		return Config{}, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return Config{}, err
	}
	if err := tmp.Close(); err != nil {
		return Config{}, err
	}

	cmd := exec.Command("git", "config", "-f", tmp.Name(), "--list", "-z") // #nosec G204 -- the path is our own temp file, argument list, no shell
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return Config{}, fmt.Errorf(".gh-flow: invalid syntax: %s", strings.TrimSpace(stderr.String()))
	}

	// -z separates entries with NUL and key from value with a newline, so a
	// value that contains a newline cannot pass for another entry.
	for _, entry := range bytes.Split(out, []byte{0}) {
		key, value, _ := strings.Cut(string(entry), "\n")
		switch key {
		case "flow.main":
			if !mainPattern.MatchString(value) {
				return Config{}, fmt.Errorf(".gh-flow: flow.main %q is not a valid branch name", value)
			}
			cfg.Main = value
		case "services.list":
			cfg.Services = strings.Fields(value)
		}
	}
	return cfg, nil
}
