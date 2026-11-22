package space

import (
	"os"
	"testing"
)

func TestSaveRejectsLineBreaks(t *testing.T) {
	base := t.TempDir()
	ok := &Space{Name: "a", Folder: "/home/u/my docs"}
	if err := ok.Save(base); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(base, "a"); err != nil || got.Folder != "/home/u/my docs" {
		t.Fatalf("%v %v", got, err)
	}
	for _, sp := range []*Space{
		{Name: "b", Folder: "/x\nhub=evil"},
		{Name: "c", Packages: "git\rcurl"},
		{Name: "../d"},
		{Name: ""},
	} {
		if sp.Save(base) == nil {
			t.Errorf("%+v was saved", sp)
		}
	}
}

func TestSaveNewIsExclusive(t *testing.T) {
	base := t.TempDir()
	a := &Space{Name: "x", Folder: "/first"}
	if err := a.SaveNew(base); err != nil {
		t.Fatal(err)
	}
	b := &Space{Name: "x", Folder: "/second"}
	if err := b.SaveNew(base); err != ErrExists {
		t.Fatalf("second SaveNew: %v, want ErrExists", err)
	}
	if got, _ := Load(base, "x"); got.Folder != "/first" {
		t.Fatalf("the loser overwrote the winner: %s", got.Folder)
	}
	if err := (&Space{Name: "bad\nname"}).SaveNew(base); err == nil {
		t.Fatal("line break in the name accepted")
	}
}

func TestEditorFieldAndOldRecords(t *testing.T) {
	base := t.TempDir()
	on := &Space{Name: "a", Editor: "code-server"}
	off := &Space{Name: "b", Editor: ""}
	on.Save(base)
	off.Save(base)
	if g, _ := Load(base, "a"); !g.HasEditor() {
		t.Error("editor on was lost")
	}
	if g, _ := Load(base, "b"); g.HasEditor() {
		t.Error("a space saved without the editor came back with it")
	}
	// a record from before the field existed keeps meaning "code-server"
	os.MkdirAll(Dir(base), 0o755)
	os.WriteFile(Dir(base)+"/old.env", []byte("folder=/x\nhub=hub\nmachine=sp-old\n"), 0o644)
	if g, _ := Load(base, "old"); !g.HasEditor() {
		t.Error("old records must keep their editor")
	}
}
