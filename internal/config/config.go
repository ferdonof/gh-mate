// Package config reads the per-repository .gh-mate file. It only holds what
// differs between repositories, never model rules.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	mainPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*$`)
	servicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// Config holds the per-repository parameters.
type Config struct {
	Convention string   // "conventional", or empty when commits are free
	Main       string   // main branch, "main" by default
	Services   []string // monorepo services; empty means one version for the repository
}

func defaults() Config { return Config{Main: "main"} }

// LegacyFile is the name the configuration had when the extension was gh flow.
const LegacyFile = ".gh-flow"

// ErrLegacy refuses it: reading nothing instead would drop its rules in silence.
var ErrLegacy = errors.New(LegacyFile + " is no longer read: rename it to .gh-mate, with [mate] instead of [flow], in a pull request merged on GitHub")

// Load reads a .gh-mate file. A missing file yields the defaults, unless the
// file of the old name is there.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- path is the repository's own .gh-mate, chosen by this program
	if errors.Is(err, os.ErrNotExist) {
		switch _, err := os.Lstat(filepath.Join(filepath.Dir(path), LegacyFile)); {
		case err == nil:
			return Config{}, ErrLegacy
		case !errors.Is(err, os.ErrNotExist):
			return Config{}, err
		}
		return defaults(), nil
	}
	if err != nil {
		return Config{}, err
	}
	return Parse(data)
}

// Parse reads .gh-mate content. The file uses git config syntax, so it is
// parsed by git itself (git config -f), which needs a real file.
func Parse(content []byte) (Config, error) {
	cfg := defaults()
	if len(bytes.TrimSpace(content)) == 0 {
		return cfg, nil
	}
	tmp, err := os.CreateTemp("", "gh-mate-*.cfg")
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
		return Config{}, fmt.Errorf(".gh-mate: invalid syntax: %s", strings.TrimSpace(stderr.String()))
	}

	// -z separates entries with NUL and key from value with a newline, so a
	// value that contains a newline cannot pass for another entry.
	for _, entry := range bytes.Split(out, []byte{0}) {
		key, value, _ := strings.Cut(string(entry), "\n")
		if strings.HasPrefix(key, "flow.") {
			return Config{}, errors.New(".gh-mate: rename the [flow] section to [mate]")
		}
		switch key {
		case "mate.main":
			if !mainPattern.MatchString(value) {
				return Config{}, fmt.Errorf(".gh-mate: mate.main %q is not a valid branch name", value)
			}
			cfg.Main = value
		case "commits.convention":
			// Ignoring an unknown value would enforce nothing, silently.
			if value != "conventional" {
				return Config{}, fmt.Errorf(".gh-mate: commits.convention %q is not supported; use conventional", value)
			}
			cfg.Convention = value
		case "services.list":
			services, err := parseServices(value)
			if err != nil {
				return Config{}, err
			}
			cfg.Services = services
		}
	}
	return cfg, nil
}

// parseServices checks every service name: they end up in branch names, tag
// prefixes and API paths, and the file comes from a branch anyone can push to.
func parseServices(value string) ([]string, error) {
	services := strings.Fields(value)
	seen := map[string]bool{}
	for _, s := range services {
		if !servicePattern.MatchString(s) {
			return nil, fmt.Errorf(".gh-mate: services.list has the invalid service name %q", s)
		}
		if seen[strings.ToLower(s)] {
			return nil, fmt.Errorf(".gh-mate: services.list has %q twice (names are compared ignoring case)", s)
		}
		seen[strings.ToLower(s)] = true
	}
	return services, nil
}
