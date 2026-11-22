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
