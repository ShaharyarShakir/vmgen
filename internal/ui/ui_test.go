package ui

import (
	"strings"
	"testing"
)

func TestPaintOffWhenPlain(t *testing.T) {
	old := colour
	defer func() { colour = old }()
	colour = false
	if paint("38;5;110", "x") != "x" {
		t.Error("no escape codes when colour is off")
	}
	colour = true
	if got := paint("38;5;110", "x"); !strings.HasPrefix(got, "\x1b[38;5;110m") || !strings.HasSuffix(got, "\x1b[0m") {
		t.Errorf("%q", got)
	}
}
