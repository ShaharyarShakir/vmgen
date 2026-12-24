package cli

import (
	"slices"
	"testing"
)

func TestCpArguments(t *testing.T) {
	for _, c := range []struct {
		args []string
		want cpPlan
	}{
		{[]string{"a", "web:"}, cpPlan{machine: "web", srcs: []string{"a"}}},
		{[]string{"-r", "a", "./b:c", "web:x:y"}, cpPlan{machine: "web", srcs: []string{"a", "./b:c"}, dst: "x:y"}},
		{[]string{"web:/a", "web:b", "--force", "."}, cpPlan{machine: "web", out: true, force: true, srcs: []string{"/a", "b"}, dst: "."}},
		{[]string{"--", "-f", "web:-x"}, cpPlan{machine: "web", srcs: []string{"-f"}, dst: "-x"}},
	} {
		p, err := parseCp(c.args)
		if err != nil || p.machine != c.want.machine || p.out != c.want.out || p.force != c.want.force || p.dst != c.want.dst || !slices.Equal(p.srcs, c.want.srcs) {
			t.Errorf("%q: %+v %v", c.args, p, err)
		}
	}
	for _, bad := range [][]string{{}, {"a"}, {"a", "b"}, {"web:a", "api:b"}, {"web:a", "api:b", "."}, {"web:a", "b", "."},
		{"a", "web:b", "."}, {"a", "web:b", "web:"}, {"--what", "a", "web:"}, {"", "web:"}, {"Web:a", "."}} {
		if p, err := parseCp(bad); err == nil {
			t.Errorf("accepted %q: %+v", bad, p)
		}
	}
	if n, err := cpNames([]string{"/a/b", "/c"}); err != nil || !slices.Equal(n, []string{"b", "c"}) {
		t.Error(n, err)
	}
	for _, bad := range [][]string{{"/"}, {"/a/x", "/b/x"}} {
		if _, err := cpNames(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}
