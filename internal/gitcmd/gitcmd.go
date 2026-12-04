// Package gitcmd runs git for ackn4th: in workspaces, whose config may
// not be the person's own (a clone of someone else's repository) and
// whose files agents may have changed, and to clone what's imported.
//
// Flags can't make git in such a workspace safe: a repository's config
// and an in-tree .gitattributes choose programs (filters, for one) that
// git runs as it reads files. So InWorkspace runs git inside the sandbox,
// with the workspace read-only and no network. Safe's flags are the
// defence beneath that, for where there is no sandbox (and so nothing an
// agent ran could have planted a config).
package gitcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dethmasque/ackn4th/internal/sandbox"
)

// Safe are flags for git commands in a repository whose config isn't
// trusted: it can't start an fsmonitor or run hooks, and a folder laid
// out as a bare repository (HEAD, config, objects/ written by an agent's
// file tools) isn't taken for one.
var Safe = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "safe.bareRepository=explicit"}

// Hide lists paths git run by InWorkspace may not read: ackn4th's config
// and data directories. The CLI sets it at start.
var Hide []string

// ErrNoGit means git isn't installed.
var ErrNoGit = errors.New("git isn't installed")

// Run runs git in dir and returns its output, trimmed. Errors carry what
// git said.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", ErrNoGit
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", subcommand(args), msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// InWorkspace runs git with Safe's flags in dir, a workspace agents may
// have changed: confined by the sandbox, read-only and offline, so that
// whatever its config makes git run can't reach the person's files.
// Without a sandbox it runs git directly: agents there can't run
// commands, and their file tools can't write a .git at any depth.
func InWorkspace(ctx context.Context, dir string, args ...string) (string, error) {
	args = append(slices.Clone(Safe), args...)
	if sandbox.Available() != nil {
		return Run(ctx, dir, args...)
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", ErrNoGit
	}
	out, err := sandbox.Output(ctx, sandbox.Config{Workspace: dir, ReadOnly: true, Hide: Hide, WorkspaceSecrets: true}, append([]string{bin}, args...))
	if err != nil {
		return "", fmt.Errorf("git %s: %v", subcommand(args), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// subcommand is git's command in args, past any -c flags.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		return args[i]
	}
	return ""
}

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// IsCommit reports whether s is a full commit ID (SHA-1 or SHA-256).
func IsCommit(s string) bool { return commitRE.MatchString(s) }

// Short is a commit ID's first 12 characters, as it's shown.
func Short(commit string) string { return commit[:min(12, len(commit))] }

// Head is the commit dir's repository is on.
func Head(ctx context.Context, dir string) (string, error) {
	c, err := InWorkspace(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err == nil && !IsCommit(c) {
		err = fmt.Errorf("git rev-parse: unexpected %q", c)
	}
	return c, err
}

// Uncommitted counts the files in dir with changes git hasn't committed:
// modified, added, deleted or untracked (ignored files don't count).
func Uncommitted(ctx context.Context, dir string) (int, error) {
	out, err := InWorkspace(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=all")
	if err != nil {
		return 0, err
	}
	n := 0
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		n++
		if f[0] == 'R' || f[0] == 'C' {
			i++ // a rename or copy is followed by its old path
		}
	}
	return n, nil
}

// Clone clones an https repository's default branch into dst, shallow,
// over https only, without submodules, hooks, Git LFS downloads or
// credential prompts, and returns the commit it's on. It stops once dst
// holds more than max bytes.
func Clone(ctx context.Context, repo, dst string, max int64) (string, error) {
	if u, err := url.Parse(repo); err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("%s: clone over https:// only", repo)
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", ErrNoGit
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var tooBig atomic.Bool
	go func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-tick.C:
				if size(dst) > max {
					tooBig.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	cmd := exec.CommandContext(cctx, bin, append(slices.Clone(Safe),
		"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "init.templateDir=",
		"clone", "--quiet", "--depth", "1", "--single-branch", "--no-recurse-submodules", "--", repo, dst)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_LFS_SKIP_SMUDGE=1", "GIT_ASKPASS=", "SSH_ASKPASS=")
	out, err := cmd.CombinedOutput()
	if tooBig.Load() || size(dst) > max {
		return "", fmt.Errorf("git clone: the repository is larger than %d MiB", max>>20)
	}
	if err != nil {
		return "", fmt.Errorf("git clone: %s", strings.TrimSpace(string(out)))
	}
	return Run(ctx, dst, append(slices.Clone(Safe), "rev-parse", "--verify", "HEAD")...)
}

// size is how many bytes the files under dir hold.
func size(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
