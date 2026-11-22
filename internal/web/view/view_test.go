package view

import "testing"

func TestReadOnlyPath(t *testing.T) {
	t.Setenv("VMGEN_SETTINGS", t.TempDir()+"/s.json")
	if !ReadOnlyPath("/spaces") || !ReadOnlyPath("/spaces/web") || ReadOnlyPath("/machines") || ReadOnlyPath("/") {
		t.Fatal("only the spaces pages are monitoring-only")
	}
}
