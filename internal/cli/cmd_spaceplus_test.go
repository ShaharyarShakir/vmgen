package cli

import "testing"

func TestCheckBackupIdentity(t *testing.T) {
	if err := checkBackupIdentity("hub", "sp-web"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"hub", "sp-web;rm -rf /"}, {"hub", "web"}, {"hub", "sp-"}, {"hub", "sp-../x"}, {"hub", "sp-a b"},
		{"hub", "sp-Web"}, {"hub;id", "sp-web"}, {"", "sp-web"}, {"hub\n", "sp-web"}, {"../hub", "sp-web"},
	} {
		if checkBackupIdentity(c[0], c[1]) == nil {
			t.Errorf("accepted hub=%q machine=%q", c[0], c[1])
		}
	}
}
