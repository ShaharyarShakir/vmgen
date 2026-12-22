package cli

import (
	"slices"
	"testing"
)

func TestParseAllow(t *testing.T) {
	add, remove, err := parseAllow([]string{"5432,6379", "8000", "--remove", "3000"})
	if err != nil || !slices.Equal(add, []int{5432, 6379, 8000}) || !slices.Equal(remove, []int{3000}) {
		t.Fatal(add, remove, err)
	}
	for _, bad := range [][]string{{"db"}, {"--remove"}, {"5432;ls"}} {
		if _, _, err := parseAllow(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
