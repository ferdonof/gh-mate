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
	"slices"
	"strings"
)

var (
	mainPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*$`)
	servicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9._-]*$`)
)

// maxFolder bounds the folder of a service.
const maxFolder = 200

// Config holds the per-repository parameters.
type Config struct {
	Convention string   // "conventional", or empty when commits are free
	Main       string   // main branch, "main" by default
	Services   []string // monorepo services; empty means one version for the repository
	// Paths is the folder of each service that declares one, keyed by its name
	// as written in Services.
	Paths map[string]string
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
	var folders [][2]string // service and folder, checked once the list is known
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
		// [service "name"] arrives as service.name.<key>. Ignoring a key of it
		// would give the service every pull request, silently.
		if rest, ok := strings.CutPrefix(key, "service."); ok {
			name, found := strings.CutSuffix(rest, ".path")
			if !found {
				return Config{}, fmt.Errorf(".gh-mate: %q is not a setting; a service takes only [service \"<name>\"] path = <folder>", key)
			}
			folders = append(folders, [2]string{name, value})
		}
	}
	if cfg.Paths, err = servicePaths(cfg.Services, folders); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// servicePaths gives each declared folder to its service, named as in the list.
func servicePaths(services []string, folders [][2]string) (map[string]string, error) {
	var paths map[string]string
	for _, f := range folders {
		i := slices.IndexFunc(services, func(s string) bool { return strings.EqualFold(s, f[0]) })
		if i < 0 {
			return nil, fmt.Errorf(".gh-mate: [service %q] names a service that services.list does not have", f[0])
		}
		name := services[i]
		if _, twice := paths[name]; twice {
			return nil, fmt.Errorf(".gh-mate: the service %q has more than one path", name)
		}
		if !validFolder(f[1]) {
			return nil, fmt.Errorf(".gh-mate: service.%s.path %q is not a folder of the repository, such as services/billing", name, f[1])
		}
		if paths == nil {
			paths = map[string]string{}
		}
		paths[name] = f[1]
	}
	return paths, nil
}

// validFolder accepts a relative path of plain segments, none of them "." or "..".
func validFolder(path string) bool {
	if len(path) > maxFolder {
		return false
	}
	for _, s := range strings.Split(path, "/") {
		if s == "." || s == ".." || !segmentPattern.MatchString(s) {
			return false
		}
	}
	return true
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
