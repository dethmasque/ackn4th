package gitcmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeadAndUncommitted(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	ws := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	os.WriteFile(filepath.Join(ws, "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(ws, "b.txt"), []byte("b"), 0o644)
	run("add", ".")
	run("commit", "-q", "-m", "init")
	if n, err := Uncommitted(context.Background(), ws); err != nil || n != 0 {
		t.Fatalf("clean: %d %v", n, err)
	}
	if c, err := Head(context.Background(), ws); err != nil || !IsCommit(c) || len(Short(c)) != 12 {
		t.Errorf("Head: %q %v", c, err)
	}
	os.WriteFile(filepath.Join(ws, "a.txt"), []byte("changed"), 0o644)
	os.MkdirAll(filepath.Join(ws, "new"), 0o755)
	os.WriteFile(filepath.Join(ws, "new", "c.txt"), []byte("c"), 0o644)
	run("mv", "b.txt", "renamed.txt")
	if n, err := Uncommitted(context.Background(), ws); err != nil || n != 3 {
		t.Fatalf("changed: %d %v, want 3 (a modified, b renamed, new/c.txt)", n, err)
	}
	if _, err := Uncommitted(context.Background(), t.TempDir()); err == nil {
		t.Error("not a repository should be an error")
	}
	if _, err := Head(context.Background(), t.TempDir()); err == nil {
		t.Error("Head outside a repository should be an error")
	}
	for _, u := range []string{"http://example.com/r.git", "file:///tmp/r", "ext::sh -c x", "git@github.com:a/b.git"} {
		if _, err := Clone(context.Background(), u, t.TempDir()); err == nil || !strings.Contains(err.Error(), "https:// only") {
			t.Errorf("Clone(%s): %v", u, err)
		}
	}
}
