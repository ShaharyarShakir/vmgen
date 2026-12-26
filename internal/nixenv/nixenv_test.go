package nixenv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeNix is a store with QEMU, bash and a compiler, and stand-ins for nix-shell and nix-store. It does not prove that
// real Nix leaves the links alone.
func fakeNix(t *testing.T, shell string) (cache, qemu, bash, gcc string) {
	t.Helper()
	dir := t.TempDir()
	old := storeDir
	storeDir = filepath.Join(dir, "store")
	t.Cleanup(func() { storeDir = old })
	write := func(f, text string) {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	qemu, bash, gcc = storeDir+"/a-qemu/bin", storeDir+"/b-bash/bin", storeDir+"/c-gcc/bin"
	write(qemu+"/qemu-img", "")
	write(bash+"/bash", "")
	write(gcc+"/gcc", "")
	bin := filepath.Join(dir, "bin")
	write(bin+"/nix-shell", "#!/bin/sh\necho run >> "+dir+"/shells\n"+shell)
	write(bin+"/nix-store", `#!/bin/sh
echo run >> `+dir+`/stores
link=$2; shift 3; n=1
for p; do ln -s "$p" "$link-$n"; n=$((n+1)); done
`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_PATH", strings.Join([]string{qemu, gcc, bash, "/usr/bin", qemu}, ":"))
	return filepath.Join(dir, "cache", "path-1"), qemu, bash, gcc
}

func runs(cache, what string) int {
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(cache)), what))
	return strings.Count(string(b), "run")
}

func roots(cache string) []string {
	var out []string
	links, _ := filepath.Glob(cache + ".roots/*")
	for _, l := range links {
		p, _ := os.Readlink(l)
		out = append(out, filepath.Base(p))
	}
	slices.Sort(out)
	return out
}

func yes() bool { return true }

func TestProgramsAreKept(t *testing.T) {
	cache, qemu, bash, _ := fakeNix(t, `printf %s "$FAKE_PATH"`)
	other := filepath.Join(filepath.Dir(cache), "path-0.roots")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		dirs, err := programs(cache, yes)
		if err != nil || !slices.Equal(dirs, []string{qemu, bash}) {
			t.Fatalf("got %v, %v", dirs, err)
		}
		if got := roots(cache); !slices.Equal(got, []string{"a-qemu", "b-bash"}) {
			t.Errorf("roots: %v", got)
		}
	}
	if runs(cache, "shells") != 1 || runs(cache, "stores") != 1 {
		t.Error("the second run asked Nix again")
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("the links of an older package list are still there")
	}
	// a collected program is fetched again
	if err := os.RemoveAll(bash); err != nil {
		t.Fatal(err)
	}
	if _, err := programs(cache, yes); err != nil || runs(cache, "shells") != 2 {
		t.Errorf("not fetched again: %v", err)
	}
}

// A cache written by an older vmgen has no links and names the compiler, which must not make it fetch again later.
func TestOlderCacheIsKeptToo(t *testing.T) {
	cache, qemu, bash, gcc := fakeNix(t, "exit 1")
	_ = os.MkdirAll(filepath.Dir(cache), 0o755)
	if err := os.WriteFile(cache, []byte(strings.Join([]string{qemu, gcc, bash}, ":")), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := programs(cache, yes); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(gcc)
	dirs, err := programs(cache, yes)
	if err != nil || !slices.Equal(dirs, []string{qemu, bash}) || len(roots(cache)) != 2 {
		t.Errorf("got %v, %v, roots %v", dirs, err, roots(cache))
	}
}

func TestNixFailureSaysWhatToDo(t *testing.T) {
	cache, _, _, _ := fakeNix(t, `echo "error: opening file '`+"$STORE"+`/x-shell.drv': No such file or directory" >&2; exit 1`)
	t.Setenv("STORE", storeDir)
	if _, err := programs(cache, yes); err == nil || !strings.Contains(err.Error(), "sudo nix-store --verify") {
		t.Errorf("stale database: %v", err)
	}
	if err := explain("error: unable to download"); strings.Contains(err.Error(), "--verify") {
		t.Errorf("another failure: %v", err)
	}
	if dirs, err := programs(cache, func() bool { return false }); dirs != nil || err != nil {
		t.Errorf("nothing missing: %v, %v", dirs, err)
	}
}
