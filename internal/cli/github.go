package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dethmasque/ackn4th/internal/config"
	"github.com/dethmasque/ackn4th/internal/dash"
	"github.com/dethmasque/ackn4th/internal/fetch"
	"github.com/dethmasque/ackn4th/internal/github"
	"github.com/dethmasque/ackn4th/internal/onboard"
	"github.com/dethmasque/ackn4th/internal/task"
	"github.com/dethmasque/ackn4th/internal/workspace"
)

// GitHub, through the GitHub CLI's own login: issues and pull requests the
// prompt links to go into the brief, --repo clones with gh's credentials,
// and --draft-pr (or open-pr) proposes the agents' changes.

// repoDir is where --repo works on repo: its clone in the default
// workspace root, and whether one is there already. It changes nothing,
// so the new-task form can show it as you type.
func (a *app) repoDir(repo string) (dir string, exists bool, err error) {
	_, name, err := github.ParseRepo(repo)
	if err != nil {
		return "", false, err
	}
	allowed, err := a.cfg.AllowedRoots()
	if err != nil {
		return "", false, err
	}
	dir = filepath.Join(allowed[0], name)
	_, err = os.Stat(filepath.Join(dir, ".git"))
	return dir, err == nil, nil
}

// repoWorkspace clones owner/name into the default workspace root, or
// reuses an existing clone there, puts it on branch (if given) and
// returns it. A clone of someone else's repository is then reviewed, as
// it is on that branch, before its first task and again when its guidance
// changes (see reviewRepo). yes says the person answered yes already
// (--yes); read is the fingerprint the form's box says they read.
func (a *app) repoWorkspace(ctx context.Context, repo, branch string, allowed []string, quiet, yes bool, read string) (string, error) {
	owner, name, err := github.ParseRepo(repo)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(allowed[0], name)
	say := func(s string) {
		if !quiet {
			a.term.Println(a.term.Gray("  " + s))
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		if !github.IsClone(ctx, dir, owner, name) {
			return "", fmt.Errorf("%s is a clone of another repository, not %s/%s: move it, or pass --workspace", dir, owner, name)
		}
		say("using the clone of " + owner + "/" + name + " at " + workspace.Tilde(dir))
	} else {
		if _, err := os.Stat(dir); err == nil {
			return "", fmt.Errorf("%s exists and isn't a git clone: move it, or pass --workspace", dir)
		}
		say("cloning " + owner + "/" + name + " with gh into " + workspace.Tilde(dir) + " …")
		cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := github.Clone(cctx, owner, name, dir); err != nil {
			return "", err
		}
	}
	resolved, err := workspace.Resolve(dir, allowed, true)
	if err != nil {
		return "", err
	}
	// The branch's guidance is what agents get, so it is what's read.
	if err := a.useBranch(ctx, resolved, branch, quiet); err != nil {
		return "", err
	}
	return resolved, a.reviewRepo(ctx, repo, branch, owner, resolved, quiet, yes, read)
}

// reviewedRepos is where reviewRepo remembers what the person read:
// ackn4th's data directory, which agents can't reach.
func reviewedRepos() (string, error) {
	dir, err := config.DataDir()
	return filepath.Join(dir, "reviewed-repos.json"), err
}

// repoReview is the guidance a clone's brief will quote, as last read.
type repoReview struct {
	Digest string            `json:"digest"`
	Files  map[string]string `json:"files"` // path → text, as quoted
}

// reviewRepo shows the guidance (AGENTS.md, CLAUDE.md, …) that every
// agent's brief quotes, to follow, from a clone of someone else's
// repository, and asks before going on: the first time, and whenever it
// changed since. Text in a repository is as much an instruction to agents
// as a skill is. The form (quiet) gets a ReviewRequired instead of a
// question.
func (a *app) reviewRepo(ctx context.Context, repo, branch, owner, dir string, quiet, yes bool, read string) error {
	ws, err := workspace.Open(dir, nil, 1<<20)
	if err != nil {
		return err
	}
	guidance := onboard.Guidance(ws)
	ws.Close()
	if len(guidance) == 0 {
		return nil
	}
	if login, err := github.Status(ctx); err == nil && strings.EqualFold(login, owner) {
		return nil // yours
	}
	store, err := reviewedRepos()
	if err != nil {
		return err
	}
	seen := map[string]repoReview{}
	if data, err := os.ReadFile(store); err == nil {
		json.Unmarshal(data, &seen)
	}
	now := repoReview{Digest: fetch.Digest(guidance), Files: map[string]string{}}
	var changed []string
	for _, g := range guidance {
		now.Files[g.Path] = string(g.Data)
		if old, ok := seen[dir].Files[g.Path]; !ok || old != string(g.Data) {
			changed = append(changed, g.Path)
		}
	}
	if seen[dir].Digest == now.Digest {
		return nil
	}
	why := fmt.Errorf("every agent's brief quotes %s from %s and tells it to follow them: read them in %s", strings.Join(changed, ", "), repo, workspace.Tilde(dir))
	// The form's tick holds only for what the person was shown: the
	// guidance may have changed on disk since.
	if quiet && read != now.Digest {
		return &dash.ReviewRequired{Repo: repo, Branch: branch, Files: changed, Digest: now.Digest, Err: why}
	}
	if !quiet {
		var lines []string
		for _, g := range guidance {
			old, had := seen[dir].Files[g.Path]
			switch {
			case !had:
				lines = append(lines, "", a.term.Bold(g.Path)+a.term.Gray(" new"))
			case old == string(g.Data):
				lines = append(lines, "", a.term.Bold(g.Path)+a.term.Gray(" unchanged since you read it"))
				continue
			default:
				lines = append(lines, "", a.term.Bold(g.Path)+a.term.Gray(" changed since you read it"+diffStat([]byte(old), g.Data)))
			}
			lines = append(lines, a.diffLines([]byte(old), g.Data)...)
		}
		lines = append([]string{a.term.Gray("every agent's brief quotes these, to follow: read them in full in " + workspace.Tilde(dir))}, lines...)
		if err := a.review("GUIDANCE FROM "+strings.ToUpper(repo), lines, true, "start the task with it?",
			fmt.Errorf("%w: then pass --yes", why), yes); err != nil {
			return err
		}
	}
	seen[dir] = now
	data, err := json.MarshalIndent(seen, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
		return err
	}
	return os.WriteFile(store, data, 0o600)
}

// useBranch puts the workspace on branch, when one is given, and says
// what it did.
func (a *app) useBranch(ctx context.Context, ws, branch string, quiet bool) error {
	if branch == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(ws, ".git")); err != nil {
		return fmt.Errorf("--branch: %s isn't a git repository", ws)
	}
	bctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	created, err := github.Checkout(bctx, ws, branch)
	if err != nil {
		return err
	}
	if !quiet {
		what := "on branch "
		if created {
			what = "created branch "
		}
		a.term.Println(a.term.Gray("  " + what + branch))
	}
	return nil
}

// fetchGitHub saves the issues and pull requests the prompt links to, for
// the brief. Without gh it says so and goes on: the agents then see only
// the links. A link gh can't read stops the task from starting.
func (a *app) fetchGitHub(ctx context.Context, tk *task.Task, quiet bool) error {
	refs := github.Refs(tk.Prompt)
	if len(refs) == 0 {
		return nil
	}
	t := a.term
	if _, err := github.Status(ctx); err != nil {
		if !quiet {
			t.Println(t.Amber("  ! "), inline(t, "the prompt links to GitHub, but "+strings.TrimPrefix(err.Error(), "github: ")+"; agents will see only the links, as they have no network"))
		}
		return nil
	}
	fctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	md, err := github.Context(fctx, refs)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.store.GitHubPath(tk.ID), []byte(md), 0o600); err != nil {
		return err
	}
	if !quiet {
		var names []string
		for _, r := range refs {
			names = append(names, fmt.Sprintf("%s/%s#%d", r.Owner, r.Repo, r.Number))
		}
		t.Println(t.Green("  ✓ "), t.Gray("read from GitHub into the brief: "+strings.Join(names, ", ")))
	}
	return nil
}

// openPR proposes the agents' changes as a draft pull request and records
// its URL on the task.
func (a *app) openPR(ctx context.Context, tk *task.Task, files []string) error {
	// The task's name, when it has one, is the title; else the prompt's
	// first line.
	title := tk.Name
	if title == "" {
		title = strings.TrimSpace(strings.SplitN(tk.Prompt, "\n", 2)[0])
	}
	if r := []rune(title); len(r) > 72 {
		title = string(r[:71]) + "…"
	}
	var body strings.Builder
	fmt.Fprintf(&body, "Drafted by [ackn4th](https://github.com/dethmasque/ackn4th) task %s (`%s`): AI agents wrote these changes. Review them before merging.\n\n", tk.Title(), tk.ID)
	fmt.Fprintf(&body, "## Prompt\n\n> %s\n", strings.ReplaceAll(strings.TrimSpace(tk.Prompt), "\n", "\n> "))
	if tk.Reason != "" {
		fmt.Fprintf(&body, "\n## Outcome\n\n%s\n", tk.Reason)
	}
	if open := tk.OpenTodos(); len(open) > 0 {
		body.WriteString("\n## Left for a person\n\n")
		for _, td := range open {
			fmt.Fprintf(&body, "- [ ] %s\n", td.Text)
		}
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	pr := github.PR{Branch: "ackn4th/" + tk.ID, Title: title, Body: body.String(), Files: files}
	if tk.Branch != "" {
		// Commit on the task's own branch and propose it for the default
		// one, unless that is the default branch itself.
		def, err := github.DefaultBranch(pctx, tk.Workspace)
		if err != nil {
			return err
		}
		if tk.Branch != def {
			pr.Branch, pr.Existing, pr.Base = tk.Branch, true, def
		}
	}
	url, err := github.DraftPR(pctx, tk.Workspace, pr)
	if err != nil {
		return err
	}
	tk.PR = url
	return nil
}

// completed is the runner's hook: a task started with --draft-pr opens its
// pull request when every agent is done.
func (a *app) completed(r *task.Runner) func(*task.Task) {
	return func(tk *task.Task) {
		if !tk.DraftPR || tk.PR != "" {
			return
		}
		if err := a.openPR(context.Background(), tk, r.ChangedFiles(tk.ID)); err != nil {
			tk.Reason = strings.TrimSpace(tk.Reason + " · the draft pull request wasn't opened: " + err.Error() + " (fix that, then `ackn4th open-pr " + tk.ID + "`)")
		}
	}
}

func openPRCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "open-pr <task>",
		GroupID: "tasks",
		Short:   "Propose a task's changes as a draft GitHub pull request",
		Long: `Commit the files the task's agents changed (only those: what else you
have staged stays staged, and their names are taken literally, never as
patterns), push them to origin and open a draft pull request, with the
prompt and outcome as its description. The repository's git hooks don't
run: agents could have written them.

  - a task started with --branch: the commit goes on that branch, proposed
    for the repository's default branch;
  - otherwise: on a new branch, ackn4th/<task-id>, proposed for the branch
    the workspace is on.

  - a task started with --branch: the commit goes on that branch, proposed
    for the repository's default branch;
  - otherwise: on a new branch, ackn4th/<task-id>, proposed for the branch
    the workspace is on.

It uses the GitHub CLI's login (` + "`gh auth login`" + `), so it works even
where plain git isn't signed in to GitHub. start-task --draft-pr does this
when the task completes.`,
		Example: `  ackn4th open-pr k3f9qz`,
		Args:    upTo(1, "<task>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			tk, err := a.taskArg(args, func(tk *task.Task) bool { return tk.PR == "" && tk.Status != task.Running })
			if err != nil {
				return err
			}
			a.store.Reconcile(tk)
			if tk.PR != "" {
				return fmt.Errorf("task %s already has a draft pull request: %s", tk.Label(), tk.PR)
			}
			if tk.Status == task.Running {
				return errors.New("the task is still running: stop it, or let it finish, first")
			}
			r, err := a.runner()
			if err != nil {
				return err
			}
			if err := a.openPR(cmd.Context(), tk, r.ChangedFiles(tk.ID)); err != nil {
				return err
			}
			if err := a.store.Save(tk); err != nil {
				return err
			}
			a.term.Println(a.term.Green("✓ "), "draft pull request: ", a.term.Lime(tk.PR))
			return nil
		},
	}
}
