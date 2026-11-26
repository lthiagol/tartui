// Package smoke runs the real tartui code against a scripted stand-in for the
// tart CLI. Nothing here needs Tart or macOS: the fake keeps VM state in
// files, and the binary, the tart client and the host helpers are all real.
package smoke

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"tartui/internal/config"
	"tartui/internal/host"
	"tartui/internal/manager"
	"tartui/internal/tart"
	"tartui/internal/ui"
)

// fakeTartScript reads fake-tart.sh, so `make mock` runs the same script.
func fakeTartScript(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("fake-tart.sh")
	must(t, err)
	return data
}

type env struct {
	dir   string
	bin   string // built tartui binary
	fake  string // fake tart script
	home  string // TART_HOME
	state string // FAKE_TART_STATE
}

// setup builds tartui, writes the fake tart, creates one stopped VM named
// "demo" (2 vCPU, 4 GiB), and points the environment at all of it. HOME is a
// temp dir, so settings and logs never touch the real user's files.
func setup(t *testing.T) env {
	t.Helper()
	e := env{dir: t.TempDir()}
	e.fake = filepath.Join(e.dir, "tart")
	e.home = filepath.Join(e.dir, "tart-home")
	e.state = filepath.Join(e.dir, "state")
	e.bin = filepath.Join(e.dir, "tartui")
	must(t, os.WriteFile(e.fake, fakeTartScript(t), 0o755))
	must(t, os.MkdirAll(e.state, 0o755))
	must(t, os.MkdirAll(filepath.Join(e.home, "vms", "demo"), 0o755))
	must(t, os.WriteFile(filepath.Join(e.home, "vms", "demo", "config.json"),
		[]byte(`{"cpuCount":2,"memorySize":4294967296}`), 0o644))
	must(t, os.WriteFile(filepath.Join(e.home, "vms", "demo", "disk.img"), nil, 0o644))
	must(t, os.WriteFile(filepath.Join(e.state, "demo.state"), []byte("stopped\n"), 0o644))

	build := exec.Command("go", "build", "-o", e.bin, "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	t.Setenv("TART", e.fake)
	t.Setenv("TART_HOME", e.home)
	t.Setenv("FAKE_TART_STATE", e.state)
	t.Setenv("HOME", filepath.Join(e.dir, "userhome"))
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e env) manager(t *testing.T) *manager.Manager {
	t.Helper()
	home := os.Getenv("HOME")
	return &manager.Manager{
		Tart:            &tart.Client{Bin: e.fake, Home: e.home},
		Host:            host.System{},
		Store:           config.Store{Dir: filepath.Join(home, ".config", "tartui")},
		Clock:           manager.RealClock{},
		LogDir:          filepath.Join(home, "Library", "Logs", "tartui"),
		NetBridged:      "en0",
		ShutdownTimeout: 60,
		StartTimeout:    45,
		StartGrace:      10,
	}
}

// vmState reads the fake tart's own record of a VM.
func (e env) vmState(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.state, name+".state"))
	must(t, err)
	return strings.TrimSpace(string(data))
}

func (e env) calls(t *testing.T) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(e.state, "calls"))
	return string(data)
}

func runBin(t *testing.T, bin string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

// TestSmokeCLI runs the built binary's subcommands against the fake tart.
func TestSmokeCLI(t *testing.T) {
	e := setup(t)

	out, code := runBin(t, e.bin, "resources")
	if code != 0 || !strings.Contains(out, "demo") || !strings.Contains(out, "stopped") || !strings.Contains(out, "2") || !strings.Contains(out, "4 GiB") {
		t.Errorf("resources (rc=%d):\n%s", code, out)
	}

	out, code = runBin(t, e.bin, "--status", "demo")
	if code != 0 || strings.TrimSpace(out) != "stopped" {
		t.Errorf("--status demo (rc=%d): %q", code, out)
	}
	if _, code = runBin(t, e.bin, "--status", "missing"); code == 0 {
		t.Error("--status on an unknown VM should exit non-zero")
	}

	out, code = runBin(t, e.bin, "doctor")
	if code != 0 || !strings.Contains(out, "demo") || !strings.Contains(out, "free") {
		t.Errorf("doctor (rc=%d):\n%s", code, out)
	}

	out, code = runBin(t, e.bin, "unlock", "demo")
	if code == 0 || !strings.Contains(out, "nothing to clear") {
		t.Errorf("unlock with no lock (rc=%d): %s", code, out)
	}

	if out, code = runBin(t, e.bin, "no-such-command"); code == 0 || !strings.Contains(out, "unknown argument") {
		t.Errorf("unknown argument (rc=%d): %s", code, out)
	}
	if out, code = runBin(t, e.bin, "help"); code != 0 || !strings.Contains(out, "Usage:") {
		t.Errorf("help (rc=%d): %s", code, out)
	}
}

// TestSmokeExitStatusIsQuiet pins F10: a non-zero exit from a subcommand is
// only its status, with no "tartui: exit 1" line on stderr.
func TestSmokeExitStatusIsQuiet(t *testing.T) {
	e := setup(t)
	for _, args := range [][]string{{"--status", "missing"}, {"--vm-alive", "missing"}} {
		cmd := exec.Command(e.bin, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 1 {
			t.Errorf("%v: want exit 1, got %v", args, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("%v: stderr = %q, want nothing", args, stderr.String())
		}
	}
}

// TestSmokeLifecycle drives start, suspend, resume and stop through the real
// manager, then the stop through the TUI, and checks the fake tart's record.
func TestSmokeLifecycle(t *testing.T) {
	e := setup(t)
	mgr := e.manager(t)

	if err := mgr.Start("demo", "headless"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := e.vmState(t, "demo"); got != "running" {
		t.Fatalf("after start: %s", got)
	}
	if !strings.Contains(e.calls(t), "run --no-graphics --net-bridged=en0 demo") {
		t.Errorf("tart run args wrong:\n%s", e.calls(t))
	}

	if err := mgr.Suspend("demo"); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if got := e.vmState(t, "demo"); got != "paused" {
		t.Fatalf("after suspend: %s", got)
	}

	mode, ok := mgr.SavedMode("demo")
	if !ok || mode != "headless" {
		t.Fatalf("saved mode = %q, %v", mode, ok)
	}
	if err := mgr.CheckResume("demo"); err != nil {
		t.Fatalf("resume check: %v", err)
	}
	if err := mgr.Start("demo", mode); err != nil {
		t.Fatalf("resume: %v", err)
	}

	// Stop through the TUI at phone size: open the VM, pick Stop, confirm Yes.
	m := ui.New(mgr)
	m = drive(t, m, m.Init()())
	// The size goes in without running its command: the refresh timer it arms
	// would keep the drain going for good.
	next, _ := m.Update(tea.WindowSizeMsg{Width: 50, Height: 40})
	m = next.(ui.Model)
	m = press(t, m, "enter") // open demo
	if !hasRow(view(m), "demo", "● running") {
		t.Fatalf("the detail should show demo running:\n%s", view(m))
	}
	if !hasRow(view(m), "■ Stop") || hasRow(view(m), "■ Start") {
		t.Fatalf("a running VM should offer Stop, not Start:\n%s", view(m))
	}
	m = press(t, m, "enter") // Stop
	m = press(t, m, "enter") // Yes

	if got := e.vmState(t, "demo"); got != "stopped" {
		t.Fatalf("after TUI stop: %s\n%s", got, e.calls(t))
	}
	if !hasRow(view(m), "demo", "○ stopped") || !hasRow(view(m), "■ Start") || hasRow(view(m), "■ Stop") {
		t.Errorf("after the stop demo should show stopped and offer Start:\n%s", view(m))
	}
}

// hasRow reports whether a row of the frame holds every part. Colour codes are
// taken out first, so the parts are matched as the user sees them.
func hasRow(frame string, parts ...string) bool {
	for _, l := range strings.Split(ansi.Strip(frame), "\n") {
		ok := true
		for _, p := range parts {
			if !strings.Contains(l, p) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// TestSmokeProfileApplies checks that a profile change reaches the fake's
// config files through tart set.
func TestSmokeProfileApplies(t *testing.T) {
	e := setup(t)
	mgr := e.manager(t)
	if err := mgr.ApplyProfile("demo", "xlarge"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(e.home, "vms", "demo", "config.json"))
	must(t, err)
	if !strings.Contains(string(data), `"cpuCount":6`) || !strings.Contains(string(data), `"memorySize":8589934592`) {
		t.Errorf("config after xlarge: %s", data)
	}
}

// ---- UI driving helpers ----

func press(t *testing.T, m ui.Model, key string) ui.Model {
	t.Helper()
	var k tea.KeyPressMsg
	switch key {
	case "enter":
		k = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		k = tea.KeyPressMsg{Code: tea.KeyEscape}
	default:
		t.Fatalf("unsupported key %q", key)
	}
	next, cmd := m.Update(k)
	return drain(t, next.(ui.Model), cmd)
}

func drive(t *testing.T, m ui.Model, msg tea.Msg) ui.Model {
	t.Helper()
	next, cmd := m.Update(msg)
	return drain(t, next.(ui.Model), cmd)
}

// drain runs commands and feeds results back to the model. Spinner ticks are
// dropped: they only animate.
func drain(t *testing.T, m ui.Model, cmd tea.Cmd) ui.Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	deadline := time.Now().Add(30 * time.Second)
	switch msg := cmd().(type) {
	case nil:
		return m
	case tea.BatchMsg:
		for _, c := range msg {
			m = drain(t, m, c)
		}
		return m
	case tea.QuitMsg:
		return m
	default:
		if time.Now().After(deadline) {
			t.Fatal("UI command took too long")
		}
		if isTick(msg) {
			return m
		}
		next, c := m.Update(msg)
		return drain(t, next.(ui.Model), c)
	}
}

func isTick(msg tea.Msg) bool {
	_, ok := msg.(spinner.TickMsg)
	return ok
}

func view(m ui.Model) string {
	return m.View().Content
}
