package detect

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vmgen/internal/envs"
)

func found(t *testing.T, files map[string]string) *Found {
	t.Helper()
	d := t.TempDir()
	for n, text := range files {
		p := filepath.Join(d, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := Folder(d)
	if err != nil {
		t.Fatal(err)
	}
	// whatever is found must be a file vmgen accepts
	if err := envs.WriteProject(d, &f.Project, []string{"a\nb: c"}); err != nil {
		t.Fatal(err)
	}
	if _, err := envs.ReadProject(d); err != nil {
		t.Fatalf("not a valid vmgen.yaml: %v", err)
	}
	return f
}

func TestTools(t *testing.T) {
	for _, c := range []struct {
		files map[string]string
		with  string
		setup string
	}{
		{nil, "", ""},
		{map[string]string{"package.json": `{}`}, "node@22", "[ -d node_modules ] || npm install"},
		{map[string]string{"package.json": `{"engines":{"node":">=18"}}`, "package-lock.json": "{}"}, "node@22", "[ -d node_modules ] || npm ci"},
		{map[string]string{"package.json": `{"engines":{"node":">=24"}}`}, "node@24", "[ -d node_modules ] || npm install"},
		{map[string]string{"package.json": `{"engines":{"node":"^20.1"}, "packageManager":"pnpm@11.9.0+sha512.bd"}`, ".nvmrc": "v20.11.1\n"},
			"node@20.11.1 pnpm@11.9.0", "[ -d node_modules ] || pnpm install"},
		{map[string]string{"package.json": `{}`, "bun.lock": ""}, "node@22 bun", "[ -d node_modules ] || bun install"},
		{map[string]string{"pyproject.toml": "requires-python = \">=3.13\"\n", "uv.lock": ""}, "python@3.13 uv", "[ -d .venv ] || uv sync"},
		{map[string]string{"pyproject.toml": "requires-python = \">=3.11\"\n"}, "python@3.12 uv", ""},
		{map[string]string{"requirements.txt": "", ".python-version": "3.10\n"}, "python@3.10 uv",
			"[ -d .venv ] || { uv venv && uv pip install -r requirements.txt; }"},
		{map[string]string{"Cargo.toml": "", "rust-toolchain.toml": "[toolchain]\nchannel = \"1.99.0\"\n"}, "rust@1.99.0", ""},
		{map[string]string{"Cargo.toml": "[dependencies]\ngpui = \"0.2\"\n"}, "gpui rust", ""},
		{map[string]string{"build.zig": "", "build.zig.zon": `    .minimum_zig_version = "0.13.0",`}, "zig@0.13.0", ""},
		{map[string]string{"go.mod": "", ".tool-versions": "golang 1.24.1\nnodejs 20.1.0\n"}, "go@1.24.1 node@20.1.0", ""},
		{map[string]string{"mise.toml": "[env]\nA = \"1\"\n[tools]\nnode = \"24\"\nzig = {version=\"1\"}\n[tasks]\ngo = \"1\"\n"}, "node@24", ""},
		{map[string]string{"pom.xml": "", "mvnw": ""}, "java", ""},
		// a preset that brings its own Node.js must not win over the project's
		{map[string]string{"package.json": `{"engines":{"node":"20"}}`, "pnpm-lock.yaml": "", "src-tauri/Cargo.toml": "", "src-tauri/tauri.conf.json": "{}"},
			"tauri node@20 pnpm rust", "[ -d node_modules ] || pnpm install"},
		{map[string]string{"go.mod": "", "web/package.json": "{}", "web/bun.lock": ""}, "go node@22 bun", "cd 'web' && [ -d node_modules ] || bun install"},
	} {
		f := found(t, c.files)
		if got := strings.Join(f.Project.With, " "); got != c.with {
			t.Errorf("%v: with %q, want %q", c.files, got, c.with)
		}
		if got := strings.Join(f.Project.Setup, "\n"); strings.ReplaceAll(got, "'", "") != strings.ReplaceAll(c.setup, "'", "") {
			t.Errorf("%v: setup %q, want %q", c.files, got, c.setup)
		}
	}
}

func TestACollectionIsNotOneProject(t *testing.T) {
	files := map[string]string{"go.mod": ""}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		files[n+"/package.json"] = "{}"
	}
	f := found(t, files)
	if !slices.Equal(f.Project.With, []string{"go"}) || len(f.Notes) != 1 {
		t.Fatal(f.Project.With, f.Notes)
	}
}

func TestCompose(t *testing.T) {
	f := found(t, map[string]string{"docker-compose.yml": `
services:
  app: {build: .}
  db: {image: "postgres:15"}
  cache: {image: docker.io/library/redis:7-alpine}
  mail: {image: "example/mailer:1"}
  odd: {image: "${IMAGE:-postgres}"}
`})
	if s := slices.Sorted(slices.Values(f.Project.Services)); !slices.Equal(s, []string{"postgres", "redis"}) {
		t.Fatal(s)
	}
	notes := strings.Join(f.Notes, "\n")
	for _, w := range []string{"postgres:15", "example/mailer", `"odd"`} {
		if !strings.Contains(notes, w) {
			t.Errorf("notes lack %s:\n%s", w, notes)
		}
	}
}

func TestComposeMoreServices(t *testing.T) {
	f := found(t, map[string]string{"compose.yaml": `
services:
  a: {image: "mysql:8.0"}
  b: {image: "rabbitmq:3-management"}
  c: {image: nats}
  d: {image: "axllent/mailpit:v1.20"}
  e: {image: "getmeili/meilisearch:v1.8"}
  f: {image: "quay.io/minio/minio:RELEASE.2025-04-22T22-12-26Z"}
  g: {image: "rustfs/rustfs:1.0.5"}
  h: {image: "mariadb:11"}
`})
	want := []string{"mysql", "rabbitmq", "nats", "mailpit", "meilisearch", "rustfs"}
	if !slices.Equal(f.Project.Services, want) {
		t.Fatal(f.Project.Services)
	}
	notes := strings.Join(f.Notes, "\n")
	for _, w := range []string{"mysql:8.0", "rabbitmq:3-management", "meilisearch:v1.8", "quay.io/minio/minio:RELEASE",
		"mariadb:11, which is left out: mysql and mariadb both use port 3306"} {
		if !strings.Contains(notes, w) {
			t.Errorf("notes lack %s:\n%s", w, notes)
		}
	}
}

func TestDevcontainer(t *testing.T) {
	f := found(t, map[string]string{
		"package.json": "{}", "package-lock.json": "{}",
		".devcontainer/Dockerfile": "FROM --platform=x mcr.microsoft.com/devcontainers/python:1-3.13-bookworm\nRUN apt-get update && apt-get install -y \\\n  libpq-dev jq && rm x\n",
		".devcontainer/devcontainer.json": `{
  // a comment, and "https://not.a/comment"
  "build": {"dockerfile": "Dockerfile",},
  "features": {"ghcr.io/devcontainers/features/node:1": {"version": "20"}, "ghcr.io/x/adb:1": {}, "ghcr.io/devcontainers/features/common-utils:2": {}},
  "forwardPorts": [3000, 40000, "db:5432"],
  "containerEnv": {"URL": "http://localhost//x", "ROOT": "${containerWorkspaceFolder}/a", "KEY": "${localEnv:KEY}", "SSH_AUTH_SOCK": "/x"},
  "customizations": {"vscode": {"extensions": ["golang.go", "-bad.one", "a b"]}},
  "onCreateCommand": ["echo", "it's"],
  "postCreateCommand": {"b": "make b", "a": "nohup serve --all &"},
  "postStartCommand": "make watch", /* the end */
  "initializeCommand": "rm -rf ~",
}`})
	p := f.Project
	if got := strings.Join(p.With, " "); got != "node@20 python@3.13" {
		t.Error("with:", got)
	}
	if len(p.Setup) != 2 || !strings.HasPrefix(p.Setup[0], "'echo' ") && !strings.HasPrefix(p.Setup[0], "echo ") || p.Setup[1] != "make b" {
		t.Errorf("setup: %q", p.Setup)
	}
	if !slices.Equal(p.Start, []string{"serve --all", "make watch"}) {
		t.Errorf("start: %q", p.Start)
	}
	if !slices.Equal(p.Ports, []int{40000}) || !slices.Equal(p.Extensions, []string{"golang.go"}) {
		t.Error(p.Ports, p.Extensions)
	}
	if len(p.Env) != 2 || p.Env["URL"] != "http://localhost//x" || p.Env["ROOT"] != "/workspace/a" {
		t.Error(p.Env)
	}
	notes := strings.Join(f.Notes, "\n")
	for _, w := range []string{"libpq-dev jq", "adb", "KEY", "--git", "initializeCommand"} {
		if !strings.Contains(notes, w) {
			t.Errorf("notes lack %s:\n%s", w, notes)
		}
	}
}

// A program inside a machine can put links in the project folder.
func TestLinksDoNotLeadOut(t *testing.T) {
	out, d := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(out, "package.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(out, "devcontainer.json"), []byte(`{"image":"go:1.22"}`), 0o644)
	os.Symlink(filepath.Join(out, "package.json"), filepath.Join(d, "package.json"))
	os.Symlink(out, filepath.Join(d, ".devcontainer"))
	os.Symlink(out, filepath.Join(d, "web"))
	f, err := Folder(d)
	if err != nil || len(f.Project.With) != 0 {
		t.Fatal(err, f.Project.With)
	}
}

func TestPlainJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"a": "x\"//y", // z` + "\n}": `{"a": "x\"//y"` + " \n}",
		`[1, 2, ]`:                     `[1, 2 ]`,
		`{"a":`:                        `{"a":`,
		`"open`:                        `"open`,
	} {
		if got := string(plainJSON(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
