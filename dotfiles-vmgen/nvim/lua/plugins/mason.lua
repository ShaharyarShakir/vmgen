
---@type LazySpec
return {
  {
    "WhoIsSethDaniel/mason-tool-installer.nvim",
    opts = {
      ensure_installed = {
        -- Lua
        "lua-language-server",
        "stylua",
        "selene",

        -- C / C++
        "clangd",
        "clang-format",

        -- Go
        "gopls",
        "golangci-lint",
        "golangci-lint-langserver",

        -- General
        "prettier",
        "tree-sitter-cli",
      },
    },
  },
}
