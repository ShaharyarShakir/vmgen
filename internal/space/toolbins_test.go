package space

import (
	"slices"
	"testing"
)

// Only the name list: not that mise creates these shims, nor that they run in a space.
func TestFoundryCommandsReachPath(t *testing.T) {
	if got := ToolBinaries("foundry@latest"); !slices.Equal(got, []string{"forge", "cast", "anvil", "chisel"}) {
		t.Fatalf("got %v", got)
	}
}
