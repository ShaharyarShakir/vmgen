package termui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vmgen/internal/nixenv"
)

// A fake ttyd records its arguments and listens on the port it is given, like the real one.
const fakeTTYD = `#!/usr/bin/env python3
import sys, socket, time
args = sys.argv[1:]
open(sys.argv[0] + ".args", "w").write("\n".join(args))
port = int(args[args.index("-p") + 1])
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", port)); s.listen(1); time.sleep(30)
`

func TestStartRunsTtydOnLoopbackWithTheCommand(t *testing.T) {
	nixenv.Ensure()
	dir := t.TempDir()
	fake := filepath.Join(dir, "ttyd")
	if err := os.WriteFile(fake, []byte(fakeTTYD), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	h := &handler{proc: map[string]*exec.Cmd{}}
	port, err := h.start("vm/a", "a", "/secret", []string{"ssh", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if port < 1024 {
		t.Fatalf("port %d", port)
	}
	time.Sleep(200 * time.Millisecond)
	b, _ := os.ReadFile(fake + ".args")
	a := string(b)
	for _, want := range []string{"-i\n127.0.0.1", "-m\n1", "-o", "-O", "-b\n/secret", "titleFixed=a", "\nssh\na"} {
		if !strings.Contains(a, want) {
			t.Errorf("ttyd args lack %q:\n%s", want, a)
		}
	}
	// a second terminal for the same thing replaces the first
	if _, err := h.start("vm/a", "a", "/secret", []string{"ssh", "a"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range h.proc {
		_ = c.Process.Kill()
	}
}

func TestStartWithoutTtydExplainsWhat(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	h := &handler{proc: map[string]*exec.Cmd{}}
	if _, err := h.start("vm/a", "a", "/secret", nil); err == nil || !strings.Contains(err.Error(), "ttyd is not installed") {
		t.Fatalf("got %v", err)
	}
}
