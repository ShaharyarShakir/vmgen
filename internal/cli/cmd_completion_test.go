package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vmgen/internal/envs"
)

// completionHome is a $VMGEN_HOME with two stopped environments and one installed tool, and nothing on PATH
// (no qemu-img, no mise).
func completionHome(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for name, js := range map[string]string{
		"web": `{"name":"web","folder":"/p/web\u001b[31m","sets":["node","zig@0.13"],"tools":["node@22","zig@0.13"],"services":["redis"],"git":true}`,
		"api": `{"name":"api","folder":"/p/api"}`,
	} {
		dir := filepath.Join(envs.Dir(base), name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "env.json"), []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(base, ".tools", "installs", "terraform"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VMGEN_HOME", base)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	return base
}

func TestComplete(t *testing.T) {
	base := completionHome(t)
	for line, want := range map[string]string{
		"sna":                         "snap snap-rm snaps",
		"_":                           "",
		"env sta":                     "start stats",
		"shell ":                      "api web",
		"shell w":                     "web",
		"shell web ":                  "",
		"shell ./":                    dirs,
		"rm -y web ":                  "api",
		"rm ./":                       "",
		"cp ":                         files,
		"cp ./w":                      files,
		"cp a.txt we":                 "web:",
		"cp web:a":                    "",
		"remove a":                    "api",
		"code web ":                   dirs,
		"new ":                        dirs,
		"set web --with rus":          "rust",
		"set web --with node,rust,te": "node,rust,terraform",
		"set web --with node,nod":     "",
		"set web --with rust --w":     "--without",
		"set web --without ":          "git node node@22 redis zig@0.13",
		"new --service postgres,re":   "postgres,redis",
		"new --memory ":               "",
		"new --memory 4096 --cp":      "--cpus",
		"restore -y web ":             "", // no qemu-img here
		"run web ":                    "--",
		"run web -- shell ":           "",
		"run web ls -":                "",
		"tools rm ":                   "terraform",
		"tools r":                     "rm",
		"tools p":                     "prune",
		"cache ":                      "prune",
		"cache prune ":                "",
		"cache prune -":               "-y",
		"base ":                       "--refresh",
		"doctor --presets rus":        "rust",
		"completion ":                 "bash fish zsh",
		"nosuch ":                     "",
		"_proxy ":                     "",
		"shell $(id)":                 "",
		"set nosuch --without ":       "",
		"set ../web --without ":       "",
		"set web --with a\nb":         "",
	} {
		list, paths := complete(base, strings.Split(line, " "))
		var got []string
		for _, c := range list {
			got = append(got, c.word)
			if strings.ContainsAny(c.about, "\x1b\t\n") {
				t.Errorf("%q: control characters in %q", line, c.about)
			}
		}
		slices.Sort(got)
		if g := strings.Join(got, " ") + paths; g != want {
			t.Errorf("%q: got %q, want %q", line, g, want)
		}
	}
}

// Every command must be completed without an edit here: from the list above, or from the help.
func TestCompletionKnowsCommands(t *testing.T) {
	var offered []string
	for _, c := range commands() {
		offered = append(offered, c.word)
	}
	for n := range native {
		want := !strings.HasPrefix(n, "_") && aliases[n] == "" && n != "env"
		if slices.Contains(offered, n) != want {
			t.Errorf("%s: offered %v, want %v", n, !want, want)
		}
	}
	for n, s := range specs {
		if native[n] == nil || aliases[n] != "" {
			t.Errorf("specs has %q, which is not a command (or another name of one)", n)
		}
		if s.more && len(s.args) == 0 {
			t.Errorf("%s: more without args", n)
		}
	}
}

func TestSpecFromHelp(t *testing.T) {
	help := `usage: vmgen            dashboard
       vmgen info [NAME] [--json]   details; more
       vmgen clone [SRC] [DST] [--thin]
                         a copy of one (fast)
       vmgen stats | top     memory in use
       vmgen cp [-r] NAME:PATH PATH   files`
	for cmd, want := range map[string]struct {
		envs         bool
		flags, other string
		about        string
	}{
		"info":  {true, "--json", "", "details"},
		"clone": {true, "--thin", files, "a copy of one"},
		"top":   {false, "", "", "memory in use"},
		"cp":    {true, "-r", files, "files"},
		"none":  {},
	} {
		s, other := fromHelp(help, cmd)
		if (len(s.args) > 0) != want.envs || strings.Join(s.flags, " ") != want.flags || other != want.other || helpFor(help, cmd).about != want.about {
			t.Errorf("%s: %+v %q %q", cmd, s, other, helpFor(help, cmd).about)
		}
	}
}

func TestWrongEnvironmentsAndPanicsStaySilent(t *testing.T) {
	base := completionHome(t)
	if err := os.WriteFile(filepath.Join(envs.Dir(base), "web", "env.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	defer func() { os.Stdout = old }()
	os.Stdout, _ = os.Open(os.DevNull)
	for _, args := range [][]string{nil, {""}, {"set", "web", "--without", ""}, {"env"}, {"env", ""}, {"--"}, {"-", "-"}} {
		if err := cmdComplete(args); err != nil {
			t.Error(args, err)
		}
	}
}

// The bash script in a real bash, against a stand-in vmgen that repeats its words. It does not prove what
// readline does with the answer, nor anything about zsh and fish.
func TestBashScript(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	fake := "#!" + bash + "\nshift\nprintf '<%s>' \"$@\" >&3\nprintf '%s\\tabout it\\n' $ANSWER\n"
	if err := os.WriteFile(filepath.Join(dir, "vmgen"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ line, answer, args, reply string }{
		{"vmgen ", "ls new", "<>", "[ls][new]"},
		{"vmgen set web --with node,ru", "node,rust", "<set><web><--with><node,ru>", "[node,rust]"},
		{"vmgen set web --with github:o/r,no", "github:o/r,node", "<set><web><--with><github:o/r,no>", "[o/r,node]"}, // bash keeps "github:"
		{"A=1 vmgen shell ", "web", "<shell><>", "[web]"},
		{"vmgen shell $(touch bad) *", "", "<shell><$(touch><bad)><*>", ""},
	} {
		// the bash of a Nix build has no "complete"
		cmd := exec.Command(bash, "--norc", "-c", "complete() { :; }\n"+bashCompletion+`
COMP_LINE=$LINE COMP_POINT=${#LINE} COMP_WORDBREAKS=$' \t\n"'\''><=;|&(:'
_vmgen 3>args
[[ ${#COMPREPLY[@]} -eq 0 ]] || printf '[%s]' "${COMPREPLY[@]}"`)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "LINE="+c.line, "ANSWER="+c.answer)
		out, err := cmd.CombinedOutput()
		args, _ := os.ReadFile(filepath.Join(dir, "args"))
		if err != nil || string(args) != c.args || (c.answer != "" && string(out) != c.reply) {
			t.Errorf("%q: asked %s, got %s (%v)", c.line, args, out, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "bad")); err == nil {
		t.Error("a word on the command line was run")
	}
}
