package envs

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// These check the port logic with fakes. They do not run ssh, waypipe or a machine; `vmgen doctor` forwards
// one real port, and windows were checked by hand.

func TestListeningPorts(t *testing.T) {
	got := listeningPorts("ports 0.0.0.0:22 127.0.0.1:5173 [::]:3000 *:8080 [::1]:5173 " +
		"127.0.0.53%lo:5353 10.0.2.15:4000 127.0.0.1:45123 127.0.0.1:80 0.0.0.0:5355 junk ")
	if !slices.Equal(got, []int{3000, 5173, 8080}) {
		t.Fatalf("got %v", got)
	}
}

func TestForwarderFollowsWhatListens(t *testing.T) {
	var log []string
	f := &forwarder{fixed: []int{9000}, have: map[int]int{},
		free: func(p int) bool { return p != 3000 }, // taken here
		add: func(here, inside int) error {
			if inside == 7000 {
				return errors.New("no")
			}
			log = append(log, "add")
			return nil
		},
		drop: func(here, inside int) error { log = append(log, "drop"); return nil }}
	if !f.update([]int{3000, 5173, 9000, 7000}) || f.String() != "3000:3001\n5173:5173\n" {
		t.Fatalf("got %q", f.String())
	}
	if f.update([]int{3000, 5173}) {
		t.Fatal("changed with nothing new")
	}
	if !f.update([]int{5173}) || f.String() != "5173:5173\n" || strings.Join(log, " ") != "add add drop" {
		t.Fatalf("got %q %v", f.String(), log)
	}
}

func TestGUISetAsksForAMatchingWaypipe(t *testing.T) {
	all, err := expand([]string{"gui"})
	pkgs := all.Packages
	if err != nil {
		t.Fatal(err)
	}
	if !(&Env{Packages: pkgs}).GUI() || (&Env{}).GUI() {
		t.Fatalf("pkgs %v", pkgs)
	}
	if !waypipeVersion.MatchString("waypipe 0.9.2\n") || waypipeVersion.MatchString("waypipe 0.11.0\n") {
		t.Fatal("version check")
	}
	if v := withWindowVars(map[string]string{"WAYLAND_DISPLAY": "mine"}); v["WAYLAND_DISPLAY"] != "mine" {
		t.Fatal("a tool's own value must win")
	}
}
