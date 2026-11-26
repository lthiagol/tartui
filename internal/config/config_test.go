package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfilesDefaultWhenFileMissing(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	ps, warns := s.Profiles()
	if len(warns) != 0 || len(ps) != len(DefaultProfiles) {
		t.Fatalf("got %d profiles, warnings %q", len(ps), warns)
	}
}

func TestProfilesSkipCommentsBadLinesAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	content := `# name vcpu memory_gib
small   2 4   # trailing comment
bogus   x 4
medium  4 6
medium  8 8
extra   1 2 3
`
	if err := os.WriteFile(filepath.Join(dir, "profiles"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ps, warns := Store{Dir: dir}.Profiles()
	if len(ps) != 2 || ps[0].Name != "small" || ps[1].Name != "medium" || ps[1].CPUs != 4 {
		t.Fatalf("profiles = %+v", ps)
	}
	if len(warns) != 2 {
		t.Errorf("want 2 warnings for the two bad lines, got %q", warns)
	}
}

func TestProfilesFallBackWhenNothingValid(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "profiles"), []byte("junk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ps, warns := Store{Dir: dir}.Profiles()
	if len(ps) != len(DefaultProfiles) {
		t.Fatalf("want built-in profiles, got %+v", ps)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "No valid profile") {
		t.Errorf("warnings = %q", warns)
	}
}

func TestSettingsReplaceOwnLineOnly(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.SetMode("a", "headless"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMode("b", "window"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMode("a", "window"); err != nil {
		t.Fatal(err)
	}
	if m, ok := s.Mode("a"); !ok || m != "window" {
		t.Errorf("a = %q %v", m, ok)
	}
	if m, ok := s.Mode("b"); !ok || m != "window" {
		t.Errorf("b = %q %v", m, ok)
	}
	data, _ := os.ReadFile(filepath.Join(s.Dir, "display"))
	if strings.Count(string(data), "a\t") != 1 {
		t.Errorf("duplicate lines for a: %q", data)
	}
}

func TestModeRejectsUnknownValue(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.Dir, "display"), []byte("vm\tsideways\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Mode("vm"); ok {
		t.Error("invalid mode should not be returned")
	}
}

func TestLastProfileRoundTrip(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.SetLastProfile("vm", "large"); err != nil {
		t.Fatal(err)
	}
	if p, ok := s.LastProfile("vm"); !ok || p != "large" {
		t.Errorf("last = %q %v", p, ok)
	}
}
