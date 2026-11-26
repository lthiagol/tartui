package tart

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeTart writes a stand-in for the tart binary. Every invocation appends its
// arguments to calls.log, "list" prints the given JSON, and "run" prints
// "started", as tart run prints to its log.
func fakeTart(t *testing.T, listJSON string) (bin, home, calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls.log")
	list := filepath.Join(dir, "list.json")
	if err := os.WriteFile(list, []byte(listJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
echo "$@" >> "` + calls + `"
case "$1" in
  list) cat "` + list + `" ;;
  get)  echo '{"OS":"darwin"}' ;;
  run)  echo started ;;
esac
`
	bin = filepath.Join(dir, "tart")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	home = filepath.Join(dir, "home")
	return bin, home, calls
}

func readCalls(t *testing.T, path string) []string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestListReadsStatesAndConfig(t *testing.T) {
	bin, home, _ := fakeTart(t, `[{"Name":"a","State":"running","Source":"local"},{"Name":"b","State":"stopped"},{"Name":"","State":"x"}]`)
	dir := filepath.Join(home, "vms", "a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"cpuCount":4,"memorySize":6442450944}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Client{Bin: bin, Home: home}
	vms, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(vms) != 2 {
		t.Fatalf("got %d VMs, want 2 (nameless entry dropped): %+v", len(vms), vms)
	}
	if vms[0].Name != "a" || vms[0].State != "running" || vms[0].CPUs != 4 || vms[0].MemBytes != 6442450944 {
		t.Errorf("a = %+v", vms[0])
	}
	if vms[1].CPUs != 0 {
		t.Errorf("b has no config and should have zero resources: %+v", vms[1])
	}
}

func TestListEmptyOutput(t *testing.T) {
	c := &Client{}
	vms, err := c.parseList([]byte("  \n"))
	if err != nil || len(vms) != 0 {
		t.Errorf("empty output: %v %v", vms, err)
	}
	if _, err := c.parseList([]byte("not json")); err == nil {
		t.Error("bad JSON should be an error")
	}
}

func TestSetStopSuspendArguments(t *testing.T) {
	bin, home, calls := fakeTart(t, "[]")
	c := &Client{Bin: bin, Home: home}
	if err := c.Set("vm", 4, 6144); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop("vm", 0); err != nil {
		t.Fatal(err)
	}
	if err := c.Suspend("vm"); err != nil {
		t.Fatal(err)
	}
	got := readCalls(t, calls)
	want := []string{"set vm --cpu 4 --memory 6144", "stop --timeout 0 vm", "suspend vm"}
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Fatalf("calls = %q, want %q", got, want)
		}
	}
}

func TestRunPassesFlagsAndWritesLog(t *testing.T) {
	bin, home, calls := fakeTart(t, "[]")
	c := &Client{Bin: bin, Home: home}
	logPath := filepath.Join(t.TempDir(), "logs", "vm.log")
	if err := c.Run("vm", RunOptions{Headless: true, BridgedIface: "en0"}, logPath); err != nil {
		t.Fatal(err)
	}
	// Run returns once tart is started. Its output reaches the log later, so
	// wait for it there.
	deadline := time.Now().Add(3 * time.Second)
	var log []byte
	for time.Now().Before(deadline) {
		log, _ = os.ReadFile(logPath)
		if strings.Contains(string(log), "started") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(string(log), "started") {
		t.Errorf("log = %q, want the output of tart run", log)
	}
	got := readCalls(t, calls)
	if got[0] != "run --no-graphics --net-bridged=en0 vm" {
		t.Errorf("run args = %q", got[0])
	}
}

// TestRunReapsItsChild pins F9: the launched tart run is waited for, so it
// does not stay a zombie until tartui exits. A zombie still answers kill 0.
func TestRunReapsItsChild(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	bin := filepath.Join(dir, "tart")
	script := "#!/bin/sh\necho $$ > \"" + pidFile + "\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Client{Bin: bin, Home: dir}
	if err := c.Run("vm", RunOptions{}, filepath.Join(dir, "vm.log")); err != nil {
		t.Fatal(err)
	}

	var pid int
	deadline := time.Now().Add(5 * time.Second)
	for pid == 0 && time.Now().Before(deadline) {
		if data, _ := os.ReadFile(pidFile); len(data) > 0 {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("fake tart did not run")
	}
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("pid %d still exists after tart run exited: it was not reaped", pid)
}
