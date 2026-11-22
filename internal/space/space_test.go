package space

import "testing"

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
