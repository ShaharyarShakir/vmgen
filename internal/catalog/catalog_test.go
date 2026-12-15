package catalog

import (
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// The index here is made up and served locally; these do not prove Debian's real one still looks like it.
func TestPackagesAreFetchedOnceAndSearched(t *testing.T) {
	served := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		z := gzip.NewWriter(w)
		z.Write([]byte("Package: ffmpeg\nVersion: 1\nDescription: tools for audio and video\n\nPackage: libffmpegthumbnailer4\nDescription: thumbnails\n"))
		z.Close()
	}))
	defer s.Close()
	old := index
	index = s.URL
	defer func() { index = old }()
	base := t.TempDir()
	for range 2 {
		got, err := Packages(base)
		if err != nil || len(got) != 2 || got[0] != (Item{Package, "ffmpeg", "tools for audio and video"}) {
			t.Fatal(got, err)
		}
	}
	if served != 1 {
		t.Error("fetched", served, "times")
	}
}

func TestFindRanks(t *testing.T) {
	items := []Item{{Package, "libredis-perl", "client"}, {Package, "redis", "database server"}, {Service, "redis", "Redis"},
		{Tool, "redis-cli", "x"}, {Package, "valkey", "a redis fork"}, {Package, "zsh", "shell"}}
	var got []string
	for _, i := range Find(items, "Redis", 10) {
		got = append(got, i.Kind+":"+i.Name)
	}
	want := []string{"service:redis", "package:redis", "tool:redis-cli", "package:libredis-perl", "package:valkey"}
	if !slices.Equal(got, want) {
		t.Error(got)
	}
	if len(Find(items, "database redis", 10)) != 1 || len(Find(items, "  ", 10)) != 0 || len(Find(items, "redis", 2)) != 2 {
		t.Error("all words, nothing for blank, and the limit")
	}
}

func TestArgs(t *testing.T) {
	got := Args([]Item{{Package, "jq", ""}, {Preset, "tauri", ""}, {Service, "redis", ""}, {Tool, "zig", ""}})
	if strings.Join(got, " ") != "--with tauri,zig --service redis --apt jq" {
		t.Error(got)
	}
	if n := parseRegistry("terraform aqua:hashicorp/terraform\nrust core:rust\n\n"); len(n) != 1 || n[0].Name != "terraform" {
		t.Error("a preset's name is not listed again as a tool:", n)
	}
}
