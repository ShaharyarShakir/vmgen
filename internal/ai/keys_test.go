package ai

import (
	"os"
	"strings"
	"testing"
)

func TestKeys(t *testing.T) {
	base := t.TempDir()
	if ValidKey(base, "vmgen-session") || ValidKey(base, "") {
		t.Fatal("the old fixed key must not work")
	}
	k, err := NewKey(base, "dev-vm")
	if err != nil || !strings.HasPrefix(k, KeyPrefix) {
		t.Fatal(k, err)
	}
	if !ValidKey(base, k) {
		t.Fatal("new key rejected")
	}
	b, _ := os.ReadFile(keyFile(base))
	if strings.Contains(string(b), k) {
		t.Fatal("the key itself is stored")
	}
	k2, _ := NewKey(base, "ci")
	if err := RevokeKey(base, Keys(base)[0].ID); err != nil {
		t.Fatal(err)
	}
	if ValidKey(base, k) && ValidKey(base, k2) {
		t.Fatal("revoke did nothing")
	}
	if len(Keys(base)) != 1 {
		t.Fatal(Keys(base))
	}
	if _, err := NewKey(base, " "); err == nil {
		t.Fatal("empty label accepted")
	}
	if RevokeKey(base, "nope") == nil {
		t.Fatal("unknown id")
	}
}

func TestScrubHidesSecrets(t *testing.T) {
	got := Scrub(`Get "https://x/v1beta/models?key=AIzaSECRET123": dial tcp: timeout`, "AIzaSECRET123")
	if strings.Contains(got, "SECRET") {
		t.Fatal(got)
	}
	if Scrub("abc", "") != "abc" || Scrub("a b", "a") != "a b" {
		t.Error("short or empty secrets must not mangle text")
	}
}
