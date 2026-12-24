package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLanguages(t *testing.T) {
	const mix = "mix local.hex --force --if-missing && mix local.rebar --force --if-missing && mix deps.get"
	for _, c := range []struct {
		files             map[string]string
		with, setup, note string
	}{
		{map[string]string{"Gemfile": "source 'x'\n"}, "ruby", "bundle check || bundle install", ""},
		{map[string]string{"Gemfile": "ruby \"~> 3.3.0\"\n"}, "ruby ruby@3.3", "bundle check || bundle install", ""},
		{map[string]string{"Gemfile": "ruby '>= 2.7'\n"}, "ruby ruby@3.4", "bundle check || bundle install", ""},
		{map[string]string{"Gemfile": "ruby file: \".ruby-version\"\n", ".ruby-version": "ruby-3.3.6\n"}, "ruby ruby@3.3.6", "bundle check || bundle install", ""},
		{map[string]string{"Gemfile": "", ".ruby-version": "2.7.8\n"}, "ruby", "bundle check || bundle install", "Ruby 2.7.8"},
		{map[string]string{"Gemfile": "", ".ruby-version": "3.3;id\n"}, "ruby", "bundle check || bundle install", ""},
		{map[string]string{"composer.json": "{}"}, "php", "[ -d vendor ] || composer install", ""},
		{map[string]string{"composer.json": "{}", ".tool-versions": "php 8.2.1\n"}, "php", "[ -d vendor ] || composer install", "8.2.1"},
		{map[string]string{"mix.exs": "", ".tool-versions": "erlang 27.1\nelixir 1.17.3-otp-27\n"}, "elixir", mix, "Erlang 27.1"},
		{map[string]string{"deno.jsonc": "{}"}, "deno", "", ""},
		{map[string]string{"deno.json": "{}", "mise.toml": "[tools]\ndeno = \"2.1\"\n"}, "deno@2.1", "", ""},
		{map[string]string{"App.csproj": "<TargetFramework>net8.0</TargetFramework>"}, "dotnet dotnet@8.0", "", ""},
		{map[string]string{"App.csproj": "<TargetFramework>netstandard2.0</TargetFramework>"}, "dotnet", "", ""},
		{map[string]string{"App.sln": "", "src/App/App.csproj": "<TargetFrameworks>netstandard2.0;net9.0</TargetFrameworks>"}, "dotnet dotnet@9.0", "", ""},
		{map[string]string{"App.fsproj": "<TargetFramework>net8.0</TargetFramework>", "global.json": `{"sdk": {"rollForward": "x", "version": "9.0.100"}}`},
			"dotnet dotnet@9.0.100", "", ""},
	} {
		f := found(t, c.files)
		if got := strings.Join(f.Project.With, " "); got != c.with {
			t.Errorf("%v: with %q, want %q", c.files, got, c.with)
		}
		if got := strings.Join(f.Project.Setup, "\n"); got != c.setup {
			t.Errorf("%v: setup %q, want %q", c.files, got, c.setup)
		}
		if got := strings.Join(f.Notes, "\n"); !strings.Contains(got, c.note) || c.note == "" && got != "" {
			t.Errorf("%v: notes %q, want %q", c.files, got, c.note)
		}
	}
}

// A project file that is a link is not followed, also when only its ending is looked at.
func TestDotnetLink(t *testing.T) {
	out, d := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(out, "a"), []byte("<TargetFramework>net8.0</TargetFramework>"), 0o644)
	os.Symlink(filepath.Join(out, "a"), filepath.Join(d, "App.csproj"))
	if f, err := Folder(d); err != nil || len(f.Project.With) != 0 {
		t.Fatal(err, f.Project.With)
	}
}
