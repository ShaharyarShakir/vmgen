package toolchain

import (
	"reflect"
	"testing"
)

func TestLSPTools(t *testing.T) {
	n, u := LSPTools("gopls,python, nope", "")
	if !reflect.DeepEqual(n, []string{"gopls", "pyright"}) || !reflect.DeepEqual(u, []string{"nope"}) {
		t.Fatal(n, u)
	}
	n, _ = LSPTools("auto", "golang node@22 rust c unknown")
	if !reflect.DeepEqual(n, []string{"gopls", "typescript-language-server", "rust-analyzer", "clangd"}) {
		t.Fatal(n)
	}
	// "c" and "cpp" share one server
	if n, _ = LSPTools("c,cpp", ""); len(n) != 1 {
		t.Fatal(n)
	}
	if n, u = LSPTools("", ""); len(n) != 0 || len(u) != 0 {
		t.Fatal(n, u)
	}
}
