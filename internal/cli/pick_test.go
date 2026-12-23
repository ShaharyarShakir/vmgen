package cli

import (
	"os"
	"path/filepath"
	"testing"

	"vmgen/internal/prompt"
)

// A fake picker stands in for the terminal one: these do not prove what the person sees, nor that the editor
// opens the folder.

type fakePicker struct {
	prompt.Plain
	answer string
	asked  *[]string
}

func (f fakePicker) FuzzyChoose(_ string, options []string) string {
	*f.asked = options
	return f.answer
}

func TestEditorTarget(t *testing.T) {
	base, project := t.TempDir(), t.TempDir()
	project, _ = filepath.EvalSymlinks(project)
	t.Setenv("VMGEN_HOME", base)
	for _, d := range []string{filepath.Join(project, "web"), filepath.Join(base, "envs", "app")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "envs", "app", "env.json"),
		[]byte(`{"name":"app","folder":"`+project+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := prompt.Default
	defer func() { prompt.Default = old }()

	prompt.Default = prompt.Plain{}
	if _, folder, err := editorTarget([]string{"app"}, "u"); err != nil || folder != project {
		t.Fatalf("a script gets the project: %q %v", folder, err)
	}
	if _, _, err := editorTarget(nil, "u"); err == nil {
		t.Fatal("a script must give the name")
	}
	if _, folder, err := editorTarget([]string{"app", "web"}, "u"); err != nil || folder != filepath.Join(project, "web") {
		t.Fatalf("%q %v", folder, err)
	}
	if _, _, err := editorTarget([]string{"app", "/etc"}, "u"); err == nil {
		t.Fatal("opened a folder outside the project")
	}

	var asked []string
	prompt.Default = fakePicker{answer: "web", asked: &asked}
	e, folder, err := editorTarget(nil, "u") // one environment: only the folder is asked
	if err != nil || e.Name != "app" || folder != filepath.Join(project, "web") || len(asked) != 2 || asked[0] != "." {
		t.Fatalf("%q %v %v", folder, asked, err)
	}
	prompt.Default = fakePicker{asked: &asked}
	if _, _, err := editorTarget([]string{"app"}, "u"); err == nil {
		t.Fatal("cancel must not open anything")
	}

	// a path instead of a name: the environment of that folder, and that folder
	t.Chdir(filepath.Join(project, "web"))
	for arg, want := range map[string]string{".": filepath.Join(project, "web"), "..": project} {
		if e, folder, err := editorTarget([]string{arg}, "u"); err != nil || e.Name != "app" || folder != want {
			t.Fatalf("%s: %q %v", arg, folder, err)
		}
	}
	if e, _, err := load([]string{"."}, "u"); err != nil || e.Name != "app" {
		t.Fatalf("load .: %v", err)
	}
	for _, bad := range []string{"../..", "./missing"} {
		if _, _, err := load([]string{bad}, "u"); err == nil {
			t.Fatalf("%s: want an error", bad)
		}
	}
}

func TestNewAsksForTheFolderOnlyWhenNoneIsGiven(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("VMGEN_HOME", filepath.Join(home, ".vms"))
	t.Setenv("PATH", "") // no zoxide, so no history of the real computer
	if err := os.MkdirAll(filepath.Join(home, "code", "app", ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := prompt.Default
	defer func() { prompt.Default = old }()
	var asked []string
	prompt.Default = fakePicker{answer: "~/code/app", asked: &asked}

	o, _, err := parseNew([]string{"web"})
	if err != nil || o.Name != "web" || o.Folder != filepath.Join(home, "code", "app") {
		t.Fatalf("%+v %v", o, err)
	}
	asked = nil
	if _, _, err := parseNew([]string{"."}); err != nil || asked != nil {
		t.Fatalf("a given folder was asked for: %v %v", asked, err)
	}
}
