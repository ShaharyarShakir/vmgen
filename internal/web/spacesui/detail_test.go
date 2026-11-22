package spacesui

import "testing"

func TestWorkspacePath(t *testing.T) {
	for in, want := range map[string]string{"": "/workspace", "/workspace": "/workspace", "/workspace/": "/workspace", "/workspace/src/app": "/workspace/src/app", "/workspace/it's": "/workspace/it's"} {
		if got, ok := workspacePath(in); !ok || got != want {
			t.Errorf("%q -> %q %v", in, got, ok)
		}
	}
	if got, ok := workspacePath("", "/workspace/b"); !ok || got != "/workspace/b" {
		t.Error("second candidate")
	}
	for _, bad := range []string{"--user-data-dir=/tmp/x", "-n", "/etc", "/workspace/../etc", "/workspacex", "workspace", "/workspace/a\nb", "/workspace/./a", "/workspace//a", "~/x"} {
		if got, ok := workspacePath(bad); ok {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}
