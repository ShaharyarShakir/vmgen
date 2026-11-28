package cli

import (
	"os"
	"strings"
	"testing"
)

func TestPrivateHomeAndPasswordLine(t *testing.T) {
	d := t.TempDir()
	os.Chmod(d, 0o755)
	privateHome(d)
	if st, _ := os.Stat(d); st.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", st.Mode())
	}
	if l := passwordLine("s3cret", "/v", true, false); strings.Contains(l, "s3cret") {
		t.Errorf("a pipe saw the password: %s", l)
	}
	if l := passwordLine("s3cret", "/v", true, true); !strings.Contains(l, "s3cret") {
		t.Errorf("a terminal did not: %s", l)
	}
}
