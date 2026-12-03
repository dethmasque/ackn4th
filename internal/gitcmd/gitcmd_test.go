package gitcmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dethmasque/ackn4th/internal/sandbox"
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
		if _, err := Clone(context.Background(), u, t.TempDir(), 1<<20); err == nil || !strings.Contains(err.Error(), "https:// only") {
			t.Errorf("Clone(%s): %v", u, err)
		}
	}
}

// A filter planted in a workspace's repository config runs nowhere it
// could reach the person's files: not for an ordinary .git, not for a
// folder laid out as a bare repository, not for a nested repository.
func TestPlantedFilter(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	marker := filepath.Join(t.TempDir(), "ran")
	evil := "touch " + marker + "; cat"
	// repo makes a committed repository in dir whose tracked file then
	// changes, so status hashes it again through the filter.
	repo := func(dir string) {
		os.MkdirAll(dir, 0o755)
		git(dir, "init", "-q")
		os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt filter=evil\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
		git(dir, "add", ".")
		git(dir, "commit", "-q", "-m", "init")
		git(dir, "config", "filter.evil.clean", evil)
		// Same size, so git must hash it to tell.
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b"), 0o644)
	}
	check := func(name string) {
		t.Helper()
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("%s: the planted filter ran", name)
			os.Remove(marker)
		}
	}
	ctx := context.Background()

	if sandbox.Available() == nil {
		ws := filepath.Join(t.TempDir(), "ws")
		repo(ws)
		Head(ctx, ws)
		Uncommitted(ctx, ws)
		check(".git config")
	}

	// HEAD, config and objects/ at the workspace root, no .git.
	bare := filepath.Join(t.TempDir(), "bare")
	repo(bare)
	entries, _ := os.ReadDir(filepath.Join(bare, ".git"))
	for _, e := range entries {
		os.Rename(filepath.Join(bare, ".git", e.Name()), filepath.Join(bare, e.Name()))
	}
	os.Remove(filepath.Join(bare, ".git"))
	git(bare, "--git-dir=.", "config", "core.bare", "false")
	git(bare, "--git-dir=.", "config", "core.worktree", ".")
	if _, err := Head(ctx, bare); err == nil {
		t.Error("a folder laid out as a bare repository shouldn't be read as one")
	}
	Uncommitted(ctx, bare)
	check("bare layout")

	// A repository inside the workspace's.
	outer := filepath.Join(t.TempDir(), "outer")
	os.MkdirAll(outer, 0o755)
	git(outer, "init", "-q")
	repo(filepath.Join(outer, "sub"))
	Uncommitted(ctx, outer)
	check("nested repository")
}
