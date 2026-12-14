package unix_test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func portWaitScript(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "setup_template.sh"))
	if err != nil {
		t.Fatal(err)
	}
	const begin = "# BEGIN PORT WAIT\n"
	const end = "# END PORT WAIT\n"
	text := string(raw)
	i := strings.Index(text, begin)
	j := strings.Index(text, end)
	if i < 0 || j < 0 || j < i {
		t.Fatal("port-wait block missing from setup_template.sh")
	}
	body := text[i+len(begin) : j]
	if !strings.Contains(text, "wait_for_listen_port") || !strings.Contains(text, "nohup") {
		t.Fatal("installer does not start a gateway")
	}
	start := strings.Index(text, "wait_for_listen_port \"${_port}\"")
	launch := strings.Index(text, "nohup \"${BIN_DEST}\"")
	if start < 0 || launch < 0 || start > launch {
		t.Fatal("installer starts the gateway before the listen port is free")
	}
	return "set -euo pipefail\n" + body
}

func TestInstallerWaitsForListenPort(t *testing.T) {
	funcs := portWaitScript(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	script := funcs + fmt.Sprintf(`
if wait_for_listen_port %d 40; then
  echo FREE
else
  echo BUSY
  exit 1
fi
`, port)
	cmd := exec.Command("bash", "-s")
	cmd.Stdin = strings.NewReader(script)
	start := time.Now()
	go func() {
		time.Sleep(450 * time.Millisecond)
		_ = ln.Close()
	}()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("wait returned %v after %s: %s", err, elapsed, out)
	}
	if !strings.Contains(string(out), "FREE") {
		t.Fatalf("output %q", out)
	}
	if elapsed < 350*time.Millisecond {
		t.Fatalf("wait returned before the listener closed: %s", elapsed)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("wait took %s; expected it to return once the port was free", elapsed)
	}

	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	busyPort := held.Addr().(*net.TCPAddr).Port
	busy := funcs + fmt.Sprintf(`
if wait_for_listen_port %d 3; then
  echo FREE
  exit 1
fi
echo BUSY
`, busyPort)
	cmd = exec.Command("bash", "-s")
	cmd.Stdin = strings.NewReader(busy)
	bout, berr := cmd.CombinedOutput()
	if berr != nil {
		t.Fatalf("busy port should be reported, not a shell error: %v %s", berr, bout)
	}
	if !strings.Contains(string(bout), "BUSY") {
		t.Fatalf("output %q", bout)
	}
}

func TestInstallerWaitPidsGone(t *testing.T) {
	funcs := portWaitScript(t)
	script := funcs + `
sleep 30 &
pid=$!
wait_pids_gone "$pid"
if ps -p "$pid" >/dev/null 2>&1; then
  state="$(ps -p "$pid" -o stat= | tr -d '[:space:]')"
  case "$state" in
    Z*) ;;
    *) echo "STILL $state"; exit 1 ;;
  esac
fi
echo GONE
`
	cmd := exec.Command("bash", "-s")
	cmd.Stdin = strings.NewReader(script)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("wait_pids_gone: %v %s", err, out)
	}
	if !strings.Contains(string(out), "GONE") {
		t.Fatalf("output %q", out)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("a process that ignores nothing should not wait out the kill -9 deadline: %s", elapsed)
	}
}
