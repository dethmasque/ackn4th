// Package gitcmd runs git for ackn4th: in workspaces, whose config may
// not be the person's own (a clone of someone else's repository), and to
// clone what's imported. One place for the flags that keep a repository
// from running anything on ackn4th's side of the sandbox.
package gitcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Safe are flags for git commands in a repository whose config isn't
// trusted: it can't start an fsmonitor or run hooks.
var Safe = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}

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
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return strings.TrimSpace(string(out)), nil
}

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// IsCommit reports whether s is a full commit ID (SHA-1 or SHA-256).
func IsCommit(s string) bool { return commitRE.MatchString(s) }

// Short is a commit ID's first 12 characters, as it's shown.
func Short(commit string) string { return commit[:min(12, len(commit))] }

// Head is the commit dir's repository is on.
func Head(ctx context.Context, dir string) (string, error) {
	c, err := Run(ctx, dir, append(Safe, "rev-parse", "--verify", "HEAD")...)
	if err == nil && !IsCommit(c) {
		err = fmt.Errorf("git rev-parse: unexpected %q", c)
	}
	return c, err
}

// Uncommitted counts the files in dir with changes git hasn't committed:
// modified, added, deleted or untracked (ignored files don't count).
func Uncommitted(ctx context.Context, dir string) (int, error) {
	out, err := Run(ctx, dir, append(Safe, "status", "--porcelain=v1", "-z", "--untracked-files=all")...)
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
// credential prompts, and returns the commit it's on.
func Clone(ctx context.Context, repo, dst string) (string, error) {
	if u, err := url.Parse(repo); err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("%s: clone over https:// only", repo)
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", ErrNoGit
	}
	cmd := exec.CommandContext(ctx, bin, append(Safe,
		"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "init.templateDir=",
		"clone", "--quiet", "--depth", "1", "--single-branch", "--no-recurse-submodules", "--", repo, dst)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_LFS_SKIP_SMUDGE=1", "GIT_ASKPASS=", "SSH_ASKPASS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git clone: %s", strings.TrimSpace(string(out)))
	}
	return Head(ctx, dst)
}
