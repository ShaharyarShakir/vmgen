package toolchain

import "strings"

// Language servers a space can install on demand. They are ordinary mise tools, so they are
// downloaded once into the shared store and every space reuses them.
var lspByName = map[string]string{
	"gopls":                      "gopls",
	"rust-analyzer":              "rust-analyzer",
	"pyright":                    "pyright",
	"typescript-language-server": "typescript-language-server",
	"clangd":                     "clangd",
	"zls":                        "zls",
	"lua-language-server":        "lua-language-server",
}

// lspForLanguage maps a language or toolchain name to its usual language server.
var lspForLanguage = map[string]string{
	"go": "gopls", "golang": "gopls",
	"rust":   "rust-analyzer",
	"python": "pyright", "py": "pyright", "uv": "pyright",
	"node": "typescript-language-server", "nodejs": "typescript-language-server", "ts": "typescript-language-server", "typescript": "typescript-language-server", "js": "typescript-language-server",
	"c": "clangd", "cpp": "clangd", "c++": "clangd", "c/cpp": "clangd", "clang": "clangd",
	"zig": "zls",
	"lua": "lua-language-server",
}

// LSPTools turns the value of --lsp into tool names to install.
// Each item is a server name (gopls), a language (go) or "auto", which picks a server for every
// toolchain in tools. Unknown items are returned in unknown so the caller can say so.
func LSPTools(spec, tools string) (names, unknown []string) {
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, it := range strings.FieldsFunc(strings.ToLower(spec), func(r rune) bool { return r == ',' || r == ' ' }) {
		switch {
		case it == "auto":
			for _, t := range strings.Fields(tools) {
				t = strings.ToLower(strings.SplitN(t, "@", 2)[0])
				if s, ok := lspForLanguage[t]; ok {
					add(s)
				}
			}
		case lspByName[it] != "":
			add(lspByName[it])
		case lspForLanguage[it] != "":
			add(lspForLanguage[it])
		default:
			unknown = append(unknown, it)
		}
	}
	return
}
