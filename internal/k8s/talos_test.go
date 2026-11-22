package k8s

import (
	"strings"
	"testing"
)

func TestTalosHelpers(t *testing.T) {
	if u := TalosImageURL("v1.9.0"); !strings.HasSuffix(u, "/v1.9.0/metal-amd64.raw.xz") || !strings.Contains(u, VanillaSchematic) {
		t.Fatal(u)
	}
	if v, err := LatestTalos([]byte(`{"tag_name":"v1.11.2"}`)); err != nil || v != "v1.11.2" {
		t.Fatal(v, err)
	}
	if _, err := LatestTalos([]byte(`{"message":"rate limited"}`)); err == nil {
		t.Fatal("accepted garbage")
	}
	p := TalosNodePatch("10.77.3.11", "52:54:00:77:03:0b")
	for _, w := range []string{`hardwareAddr: "52:54:00:77:03:0b"`, "10.77.3.11/24", "interface: eth0"} {
		if !strings.Contains(p, w) {
			t.Errorf("patch lacks %q", w)
		}
	}
	if c := TalosCommonPatch(3); !strings.Contains(c, "10.77.3.0/24") || !strings.Contains(c, "KubeNodeConfig") {
		t.Error(c)
	}
	if cp := TalosControlPlanePatch(3, true); !strings.Contains(cp, "advertisedSubnets") || !strings.Contains(cp, "$patch: delete") {
		t.Error(cp)
	}
	if cp := TalosControlPlanePatch(3, false); strings.Contains(cp, "$patch: delete") {
		t.Error(cp)
	}
	if got := RewriteTalosKubeconfig("server: https://10.77.3.11:6443", "10.77.3.11", 16003); got != "server: https://127.0.0.1:16003" {
		t.Fatal(got)
	}
}
