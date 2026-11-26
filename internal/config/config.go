// Package config keeps the per-VM settings and resource profiles. The files
// and formats follow the tart-manager shell script.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Profile is a named vCPU and memory size, memory in GiB.
type Profile struct {
	Name   string
	CPUs   int
	MemGiB int
}

// MemBytes is the profile's memory in bytes.
func (p Profile) MemBytes() uint64 { return uint64(p.MemGiB) << 30 }

// DefaultProfiles are used when the profiles file is missing or has no valid line.
var DefaultProfiles = []Profile{
	{"small", 2, 4},
	{"medium", 4, 6},
	{"large", 6, 6},
	{"xlarge", 6, 8},
}

// DefaultProfile is preselected for a VM that has never been booted.
const DefaultProfile = "small"

// Store reads and writes the files in the config directory.
type Store struct {
	Dir string
}

// DefaultDir is ~/.config/tartui.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "tartui"), nil
}

func (s Store) path(name string) string { return filepath.Join(s.Dir, name) }

// Mode is the display mode a VM was last started with: "headless" or "window".
func (s Store) Mode(vm string) (string, bool) {
	mode, ok := getSetting(s.path("display"), vm)
	if !ok || (mode != "headless" && mode != "window") {
		return "", false
	}
	return mode, true
}

func (s Store) SetMode(vm, mode string) error {
	return setSetting(s.path("display"), vm, mode)
}

// LastProfile is the profile a VM was last booted with.
func (s Store) LastProfile(vm string) (string, bool) {
	return getSetting(s.path("profile"), vm)
}

func (s Store) SetLastProfile(vm, profile string) error {
	return setSetting(s.path("profile"), vm, profile)
}

// Profiles reads the profiles file. Blank lines and "#" comments are skipped;
// lines that do not parse are reported in warnings. Falls back to the
// built-in profiles when nothing valid is left.
func (s Store) Profiles() (profiles []Profile, warnings []string) {
	file := s.path("profiles")
	data, err := os.ReadFile(file)
	if err != nil {
		return append([]Profile(nil), DefaultProfiles...), nil
	}
	seen := map[string]bool{}
	for _, raw := range strings.Split(string(data), "\n") {
		line := raw
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		p, ok := parseProfile(fields)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("Ignoring profile line '%s' in %s (want: name vcpu memory_gib).", strings.TrimSpace(line), file))
			continue
		}
		if seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		profiles = append(profiles, p)
	}
	if len(profiles) == 0 {
		warnings = append(warnings, fmt.Sprintf("No valid profile in %s: using the built-in ones.", file))
		profiles = append([]Profile(nil), DefaultProfiles...)
	}
	return profiles, warnings
}

func parseProfile(fields []string) (Profile, bool) {
	if len(fields) != 3 {
		return Profile{}, false
	}
	cpus, err1 := strconv.Atoi(fields[1])
	mem, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil || cpus <= 0 || mem <= 0 {
		return Profile{}, false
	}
	return Profile{Name: fields[0], CPUs: cpus, MemGiB: mem}, true
}

// getSetting reads "<vm>\t<value>" lines and returns the value for vm.
func getSetting(file, vm string) (string, bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(line, "\t")
		if ok && k == vm && v != "" {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// setSetting replaces vm's line (or appends it) and rewrites the file atomically.
func setSetting(file, vm, value string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	var kept []string
	if data, err := os.ReadFile(file); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if line == "" {
				continue
			}
			if k, _, _ := strings.Cut(line, "\t"); k == vm {
				continue
			}
			kept = append(kept, line)
		}
	}
	kept = append(kept, vm+"\t"+value)
	tmp, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(strings.Join(kept, "\n") + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
