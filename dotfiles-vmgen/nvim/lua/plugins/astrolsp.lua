---@type LazySpec
return {
  "AstroNvim/astrolsp",
  opts = {
    features = {
      codelens = true,
      inlay_hints = true,
      semantic_tokens = true,
    },

    formatting = {
      format_on_save = {
        enabled = true,
        allow_filetypes = {
          "lua",
          "rust",
          "c",
          "cpp",
          "go",
          "javascript",
          "javascriptreact",
          "typescript",
          "typescriptreact",
        },
      },

      timeout_ms = 2000,
    },
  },
}
