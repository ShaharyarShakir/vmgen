package match

import (
	"slices"
	"testing"
)

func names(m []Match) []string {
	var out []string
	for _, x := range m {
		out = append(out, x.Str)
	}
	return out
}

func TestFind(t *testing.T) {
	items := []string{"ml/plots/trial", "course/mcp-full", "course/mcp-full/server", "lessons/13-mcp-basics", "a/learnmcp",
		"money/control/panel"}
	for query, want := range map[string][]string{
		// the folder's own name first, a word's start before its middle, and no scattered letters
		"MCP":       {"course/mcp-full", "lessons/13-mcp-basics", "a/learnmcp", "course/mcp-full/server"},
		"mcpfull":   {"course/mcp-full", "course/mcp-full/server"},
		"full serv": {"course/mcp-full/server"},
		"mnycntrl":  {"money/control/panel"},
		"zzz":       nil,
		"  ":        items,
	} {
		if got := names(Find(query, items)); !slices.Equal(got, want) {
			t.Errorf("%q gave %v, want %v", query, got, want)
		}
	}
	if at := Find("mcp", []string{"é/mcp"})[0].At; !slices.Equal(at, []int{2, 3, 4}) {
		t.Errorf("places %v", at)
	}
}
