package cli

import "testing"

func TestParseClone(t *testing.T) {
	src, folder, o, err := parseClone([]string{"web", "../fix", "-n", "fix", "--git"})
	if err != nil || src != "web" || folder != "../fix" || o.Name != "fix" || !o.Git {
		t.Errorf("%q %q %+v %v", src, folder, o, err)
	}
	for _, bad := range [][]string{nil, {"web"}, {"web", "a", "b"}, {"web", "a", "-n"}, {"web", "a", "--what"}} {
		if _, _, _, err := parseClone(bad); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}
