package dash

import (
	"os"
	"path/filepath"
	"testing"
)

// The project list is handed to the model; these do not run zoxide, search this computer or start an editor.

func TestEditorAsksWhichFolder(t *testing.T) {
	m := testModel(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "web", "api"), 0o700); err != nil {
		t.Fatal(err)
	}
	m.snap.envs[0].env.Folder = root
	press(m, "o")
	if m.chooser == nil || len(m.jobs) != 0 {
		t.Fatal("it did not ask")
	}
	typed(m, "api")
	press(m, "enter")
	if want := "vmgen code alpha " + filepath.Join(root, "web", "api"); m.chooser != nil || lastJob(m) != want {
		t.Fatalf("got %q", lastJob(m))
	}
	m.jobs[0].done = true
	press(m, "z", "enter") // the first line is the whole project
	if want := "vmgen zed alpha " + root; lastJob(m) != want {
		t.Fatalf("got %q", lastJob(m))
	}
	m.jobs[1].done = true
	press(m, "o", "esc")
	if m.chooser != nil || len(m.jobs) != 2 {
		t.Fatal("esc must open nothing")
	}
}

func TestEditorDoesNotAskWithoutFolders(t *testing.T) {
	m := testModel(t)
	m.snap.envs[0].env.Folder = t.TempDir()
	press(m, "o")
	if m.chooser != nil || lastJob(m) != "vmgen code alpha" {
		t.Fatalf("got %q", lastJob(m))
	}
}

func TestProjectFolderIsSearched(t *testing.T) {
	m := testModel(t)
	press(m, "n")
	m.form.fields[0].value = "~/here"
	typed(m, "lib") // typing starts the search
	if m.chooser == nil || m.chooser.query != "lib" {
		t.Fatal("no search")
	}
	m.Update(projectsMsg{m.chooser, []string{"~/code/app", "~/code/lib", "~/here"}})
	if len(m.chooser.items) != 3 || m.chooser.items[0] != "~/here" {
		t.Fatalf("items %v", m.chooser.items)
	}
	press(m, "enter")
	if m.chooser != nil || m.form.get("Folder") != "~/code/lib" || m.form.cursor != 1 {
		t.Fatalf("folder %q", m.form.get("Folder"))
	}
	m.form.cursor = 0
	press(m, "enter", "enter") // the folder already there is on top
	if m.form.get("Folder") != "~/code/lib" {
		t.Fatalf("folder %q", m.form.get("Folder"))
	}
	m.form.cursor = 0
	typed(m, "/srv/new")
	m.Update(projectsMsg{m.chooser, nil})
	press(m, "enter") // nothing matches: taken as written
	if m.form.get("Folder") != "/srv/new" {
		t.Fatalf("folder %q", m.form.get("Folder"))
	}
}
