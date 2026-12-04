package cli

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dethmasque/ackn4th/internal/config"
	"github.com/dethmasque/ackn4th/internal/fetch"
	"github.com/dethmasque/ackn4th/internal/role"
	"github.com/dethmasque/ackn4th/internal/skill"
	"github.com/dethmasque/ackn4th/internal/task"
	"github.com/dethmasque/ackn4th/internal/ui"
)

// skillLibrary is where the user's skills live: <config>/skills.
func skillLibrary() (skill.Library, error) {
	dir, err := config.Dir()
	if err != nil {
		return skill.Library{}, err
	}
	return skill.Library{Dir: filepath.Join(dir, "skills")}, nil
}

// skillUsers lists the roles that use skill name.
func skillUsers(reg *role.Registry, name string) []string {
	var out []string
	for _, r := range reg.All() {
		if slices.Contains(r.Skills, name) {
			out = append(out, r.Name)
		}
	}
	return out
}

const skillsLong = `Skills are instructions an agent follows on top of its defined role: a project's
release steps, a framework's conventions, how to write a changelog. They
live in a library in <config>/skills/, one Markdown file each, and do
nothing until you attach them:

  to a role    every agent playing it follows the skill, in every task,
               until you detach it (ackn4th skills attach <skill> <role>)
  to a task    every agent in that task follows it, whatever its role
               (start-task --skills, or ackn4th skills attach <skill>
               --task <task> for one that exists)

Skill files have the Agent Skills SKILL.md shape, so existing skills import
as they are, from a file or from a folder with its scripts and references. An imported skill is your copy: ackn4th never fetches it again,
so edit it freely, and import again to take a newer version.`

func skillsCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "skills [name]",
		GroupID: "info",
		Short:   "List, show, add, edit, import and attach skills",
		Long:    skillsLong,
		Example: `  ackn4th skills
  ackn4th skills import https://github.com/acme/skills/tree/main/release-notes
  ackn4th skills attach release-notes release_manager
  ackn4th skills attach owasp-audit --task "Rate limiting"
  ackn4th skills release-notes`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lib, err := skillLibrary()
			if err != nil {
				return err
			}
			reg, err := a.roles()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				sk, err := lib.Get(args[0])
				if err != nil {
					return err
				}
				a.showSkill(lib, sk, skillUsers(reg, sk.Name))
				return nil
			}
			a.listSkills(lib, reg)
			return nil
		},
	}
	cmd.AddCommand(skillImportCmd(a), skillAddCmd(a), skillEditCmd(a), skillRemoveCmd(a), skillAttachCmd(a, true), skillAttachCmd(a, false))
	return cmd
}

func (a *app) listSkills(lib skill.Library, reg *role.Registry) {
	t := a.term
	all, bad := lib.All()
	if len(all) == 0 && len(bad) == 0 {
		t.Box("SKILLS", []string{
			"no skills yet: " + t.Gray(lib.Dir),
			"import one with " + t.Lime("ackn4th skills import <file|folder|url>") + ", or write one with " + t.Lime("ackn4th skills add <name>"),
		})
		return
	}
	var rows [][]string
	for _, sk := range all {
		used := t.Gray("no role")
		if users := skillUsers(reg, sk.Name); len(users) > 0 {
			used = strings.Join(users, ", ")
		}
		rows = append(rows, []string{t.Lime(sk.Name), ui.Truncate(sk.Description, 48), used})
	}
	t.Table([]string{"SKILL", "DESCRIPTION", "ROLES"}, rows)
	for _, err := range bad {
		t.Println(t.Red("  ✗ skipped "), inline(t, err.Error()))
	}
	t.Println(t.Gray("  details: "), t.Lime("ackn4th skills <name>"), t.Gray("   yours: "+lib.Dir))
	t.Println(t.Gray("  change:  "), t.Lime("ackn4th skills add | edit | import | remove | attach | detach"))
}

func (a *app) showSkill(lib skill.Library, sk *skill.Skill, users []string) {
	t := a.term
	roles := t.Gray("none: attach it with ackn4th skills attach " + sk.Name + " <role>")
	if len(users) > 0 {
		roles = strings.Join(users, "  ")
	}
	kv := [][2]string{
		{"name", t.Lime(sk.Name)},
		{"roles", roles},
		{"file", t.Gray(ui.Printable(sk.Source))},
	}
	if sk.Imported != "" {
		imported := a.fingerprint(sk.Imported, sk.Commit)
		if now, err := lib.Digest(sk); err == nil && now != sk.Imported {
			imported += t.Amber(" · edited since") + t.Gray(" (now ") + a.fingerprint(now, "") + t.Gray(")")
		}
		kv = append(kv, [2]string{"imported", imported})
	}
	lines := t.KV(kv...)
	if sk.Description != "" {
		lines = append(lines, "")
		for _, l := range ui.Wrap(sk.Description, t.Width-8) {
			lines = append(lines, t.Bold(ui.Printable(l)))
		}
	}
	if n := len(sk.Files); n > 0 {
		lines = append(lines, "", t.Bold(fmt.Sprintf("%d more %s", n, plural(n, "file", "files")))+t.Gray(" in "+strings.TrimSuffix(sk.Source, ".md")+string(filepath.Separator)+" · agents get a copy at each start"))
		const shown = 20
		for i, f := range sk.Files {
			if i == shown {
				lines = append(lines, t.Gray(fmt.Sprintf("  … and %d more", n-shown)))
				break
			}
			lines = append(lines, "  "+ui.Printable(f))
		}
	}
	lines = append(lines, "", t.Bold("instructions"))
	for _, l := range ui.Wrap(sk.Prompt, t.Width-8) {
		lines = append(lines, t.Gray(ui.Printable(l)))
	}
	t.Box("SKILL "+strings.ToUpper(sk.Name), lines)
}

// skillArg returns the skill named in args, or asks which one.
func (a *app) skillArg(args []string, lib skill.Library, verb string) (string, error) {
	if len(args) >= 1 {
		if !lib.Has(args[0]) {
			_, err := lib.Get(args[0]) // says why
			return "", err
		}
		return args[0], nil
	}
	all, _ := lib.All()
	var opts []option
	for _, sk := range all {
		opts = append(opts, option{sk.Name, sk.Description})
	}
	if len(opts) == 0 {
		return "", skill.ErrEmpty
	}
	picked, err := a.choose(fmt.Errorf("name a skill, e.g. `ackn4th skills %s release-notes`", verb), "SKILLS", opts, false)
	if err != nil {
		return "", err
	}
	return picked[0], nil
}

func skillImportCmd(a *app) *cobra.Command {
	var opt importOpts
	cmd := &cobra.Command{
		Use:   "import <file|folder|url>...",
		Short: "Copy skills into your library from files, folders, archives or https URLs",
		Long: `Copy skills into <config>/skills/, from:

  a file          ./release-notes.md, or an https URL to one; a GitHub file
                  page (github.com/…/blob/…) is read from its raw form
  a folder        ./skills/release-notes/: its SKILL.md and the files beside
                  it (scripts/, references/, assets/, …)
  GitHub          a folder page (github.com/o/r/tree/<ref>/<path>) or a
                  whole repository (github.com/o/r), read from its tarball:
                  public repositories only, and no token is needed
  an archive      .tar.gz, .tgz, .tar or .zip, local or over https
  a git URL       https://….git (or git+https://…), cloned shallow; needs git

In a folder, archive or repository, the skill is the SKILL.md at the top,
or in the one folder that holds it (an archive's top folder). One holding
several skills is refused: name one with #<folder>, as in
https://example.com/skills.tar.gz#skills/release-notes. Files beside it
come too, at most ` + fmt.Sprint(skill.MaxFiles) + ` of them and ` + fmt.Sprint(skill.MaxFilesBytes>>20) + ` MiB; symlinks and .git are left out.

The library keeps a copy: ackn4th never fetches it again, so you can edit
it (ackn4th skills edit), and importing again replaces it, files and all,
with the newer version. A comment at the top of the copy records where it
came from, its fingerprint (a SHA-256 of its instructions and files) and
the git commit, when the source has one; ` + "`ackn4th skills <name>`" + ` shows them,
and whether you've edited the copy since.

Every skill is shown before it comes in: its instructions and every text
file, in full, flagging those agents may run (executables, scripts and
build files, a #! line); against your copy, a diff of the instructions
and of every file that changes, executable bits included. Credential
files (.env, keys) in a folder are left out. Then you're asked.

In scripts or CI, where nothing can be asked:

  1. Run the import once and read the review it prints. It ends with a
     fingerprint (sha256:…).
  2. Run it again with --expect <that fingerprint>. If the source has
     changed since you read it, the import fails instead of taking the
     new content.
  3. If you already have a skill with the same name, add --replace too.
     (The name comes from the skill's own name: line, not the file name.)

Importing something you already have, unchanged, does nothing.

A skill file is Markdown instructions, optionally after front matter, the
Agent Skills SKILL.md shape:

  ---
  name: release-notes # kebab-case; defaults to filename, or dirname if SKILL.md
  description: Writes release notes from merged PRs. # optional, one line
  ---
  The instructions the agent follows…

Without a name, the skill is named for its file, or for its folder when the
file is SKILL.md (skills/release-notes/SKILL.md is release-notes).

A skill is instructions your agents will follow, and its scripts are code
they may run (in the sandbox): read it first. Importing attaches it to
nothing; ` + "`ackn4th skills attach <skill> <role>`" + ` does.`,
		Example: `  ackn4th skills import ./release-notes.md
  ackn4th skills import ./skills/vuln-scan/
  ackn4th skills import https://github.com/acme/skills/tree/main/skills/vuln-scan
  ackn4th skills import https://example.com/skills.tar.gz#skills/vuln-scan
  ackn4th skills import ./vuln-scan.tar.gz --expect sha256:3f1a… --replace`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lib, err := skillLibrary()
			if err != nil {
				return err
			}
			failed := 0
			for _, src := range args {
				if err := a.importSkill(cmd, lib, src, opt); err != nil {
					a.term.Println(a.term.Red("✗ "), inline(a.term, err.Error()))
					failed++
				}
			}
			if failed < len(args) {
				a.term.Println(a.term.Gray("  a copy: edit it with "), a.term.Lime("ackn4th skills edit <name>"),
					a.term.Gray("; use it with "), a.term.Lime("ackn4th skills attach <name> <role>"))
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d imports failed", failed, len(args))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&opt.expect, "expect", "", "import without asking if the skill's fingerprint is this (sha256:…, as its review showed, or its first 16+ hex digits); fail otherwise")
	cmd.Flags().BoolVar(&opt.replace, "replace", false, "with --expect: replace a skill of the same name (a terminal asks instead)")
	return cmd
}

// importOpts are skills import's answers given ahead.
type importOpts struct {
	expect  string // the fingerprint the person reviewed
	replace bool   // replacing a skill of the same name is fine
}

// looksLikeSource reports whether arg is a path or URL rather than a
// skill name: names are kebab-case, so never contain these.
func looksLikeSource(arg string) bool { return strings.ContainsAny(arg, `/\.:`) }

// importSkill copies one skill from src (a file, a folder, an archive or
// a URL) into lib after showing it and asking, and reports it once it's
// in. What's saved is what was shown: nothing is fetched twice, and the
// library refuses anything whose fingerprint differs.
func (a *app) importSkill(cmd *cobra.Command, lib skill.Library, src string, opt importOpts) error {
	from := src // the copy's note: a local path, in full
	if !strings.Contains(src, "://") {
		if abs, err := filepath.Abs(src); err == nil {
			from = abs
		}
	}
	var in skill.Source
	if fetch.IsTree(src) {
		files, err := fetch.Tree(cmd.Context(), src, skill.FilesLimits)
		if err != nil {
			return err
		}
		if in, err = skill.FromFolder(files, from); err != nil {
			return err
		}
	} else {
		data, err := fetch.Get(cmd.Context(), src, skill.MaxSize, "skill file")
		if err != nil {
			return err
		}
		in = skill.Source{Data: data, From: from}
	}
	rv, err := lib.Review(in)
	if err != nil {
		return err
	}
	if rv.Unchanged() {
		a.term.Println(a.term.Gray("  "+rv.Skill.Name+" is unchanged: your copy already has this ("), a.fingerprint(rv.Digest, ""), a.term.Gray(")"))
		return nil
	}
	name := rv.Skill.Name
	expected := false
	if opt.expect != "" {
		if !fingerprintMatches(rv.Digest, opt.expect) {
			a.term.Box("IMPORT "+strings.ToUpper(name), a.skillReview(rv, lib, in))
			return fmt.Errorf("its fingerprint is %s, not %s: it isn't what you reviewed, so it isn't imported", rv.Digest, opt.expect)
		}
		expected = true
	}
	// The review always shows; a fingerprint given ahead answers it.
	a.term.Box("IMPORT "+strings.ToUpper(name), a.skillReview(rv, lib, in))
	// Named in full: skills add <path> comes here too, and has no --expect.
	again := "ackn4th skills import " + ui.ShellArg(src) + " --expect " + rv.Digest
	if rv.Exists {
		again += " --replace"
	}
	switch {
	case rv.Exists && expected && !opt.replace:
		return fmt.Errorf("a skill named %s is in your library: pass --replace too to replace it", name)
	case expected:
	default:
		q := "import it?"
		if rv.Exists {
			q = "replace your " + name + "?"
		}
		if err := a.confirm(nil, "read it, then import it with `"+again+"`", q); err != nil {
			return err
		}
	}
	in.Expect = rv.Digest
	sk, path, err := lib.Import(in, true, time.Now())
	if err != nil {
		return err
	}
	note := ""
	if n := len(sk.Files); n > 0 {
		note = fmt.Sprintf(", %d more %s in %s", n, plural(n, "file", "files"), lib.FilesDir(sk.Name))
	}
	if sk.Renamed != "" {
		note += ", renamed from " + ui.Printable(sk.Renamed) + ": skill names are kebab-case"
	}
	a.term.Println(a.term.Green("✓ "), "imported ", a.term.Lime(sk.Name), a.term.Gray(" ("+path+note+")"))
	if folder := skillFolder(src); folder != "" && len(in.Files) == 0 {
		a.term.Println(a.term.Gray("  only its SKILL.md: to bring the files beside it too, import its folder: "), a.term.Lime("ackn4th skills import "+ui.ShellArg(folder)))
	}
	return nil
}

// fingerprintMatches says whether want, a fingerprint as given to
// --expect (sha256:… or bare hex, whole or its first 16+ digits), names
// digest.
func fingerprintMatches(digest, want string) bool {
	want = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(want), "sha256:"))
	hex := strings.TrimPrefix(digest, "sha256:")
	return len(want) >= 16 && strings.HasPrefix(hex, want)
}

// skillFolder is the folder a SKILL.md was imported from, when it may hold
// more files: a local folder that does, or a GitHub file page's folder
// (which can't be checked without the API). "" otherwise.
func skillFolder(src string) string {
	if strings.Contains(src, "://") {
		if i := strings.IndexAny(src, "?#"); i >= 0 {
			src = src[:i]
		}
	}
	if !strings.EqualFold(path.Base(strings.ReplaceAll(src, `\`, "/")), "SKILL.md") {
		return ""
	}
	if strings.Contains(src, "://") {
		if rest, ok := strings.CutPrefix(src, "https://github.com/"); ok && strings.Contains(rest, "/blob/") {
			return "https://github.com/" + strings.Replace(path.Dir(rest), "/blob/", "/tree/", 1)
		}
		return ""
	}
	dir := filepath.Dir(src)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.EqualFold(e.Name(), "SKILL.md") && !strings.HasPrefix(e.Name(), ".") {
			return dir
		}
	}
	return ""
}

// skillReview shows what importing a skill brings, all of it: where it's
// from, its fingerprint (in full, for --expect), its instructions and
// every text file, or against the library's copy, what changes. Text from
// the source is shown with control characters made visible.
func (a *app) skillReview(rv *skill.Review, lib skill.Library, in skill.Source) []string {
	t := a.term
	sk := rv.Skill
	kv := [][2]string{{"from", ui.Printable(sk.Source)}, {"fingerprint", rv.Digest}}
	if rv.Commit != "" {
		kv = append(kv, [2]string{"commit", rv.Commit})
	}
	if fallback := cmp.Or(in.Name, skill.NameFromSource(in.From)); fallback != sk.Name && sk.Renamed == "" {
		kv = append(kv, [2]string{"name", t.Amber(sk.Name + ": its front matter's choice, not its file's (" + ui.Printable(fallback) + ")")})
	}
	if old := rv.Old; old != nil {
		yours := a.fingerprint(rv.OldDigest, old.Commit)
		if old.Imported != "" && old.Imported != rv.OldDigest {
			yours += t.Amber(" · edited since its import: replacing it drops your edits")
		}
		kv = append(kv, [2]string{"yours", yours})
	}
	lines := t.KV(kv...)
	if len(rv.Left) > 0 {
		lines = append(lines, "", t.Amber("left out: ")+ui.Printable(strings.Join(rv.Left, ", "))+t.Gray(" (credential files aren't imported)"))
	}
	if !rv.Exists || rv.Old == nil {
		if rv.Exists {
			lines = append(lines, "", t.Amber("replaces a skill file that can't be read: ")+lib.Path(sk.Name))
		}
		if sk.Description != "" {
			lines = append(lines, "", t.Bold("description"), "    "+ui.Printable(sk.Description))
		}
		lines = append(lines, "", t.Bold("instructions")+t.Gray(" what every agent it's attached to follows"))
		lines = append(lines, a.diffLines(nil, []byte(sk.Prompt+"\n"))...)
		return append(lines, a.skillFiles(rv)...)
	}
	old := rv.Old
	text := func(s *skill.Skill) []byte {
		return []byte(s.Description + "\n\n" + strings.TrimSpace(s.Prompt) + "\n")
	}
	if before, after := text(old), text(sk); string(before) == string(after) {
		lines = append(lines, "", t.Bold("instructions")+t.Gray(" unchanged"))
	} else {
		lines = append(lines, "", t.Bold("instructions")+t.Gray(" change"+diffStat(before, after)))
		lines = append(lines, a.diffLines(before, after)...)
	}
	if len(rv.Changes) > 0 {
		lines = append(lines, "", t.Bold("files"))
	}
	changed := 0
	for _, c := range rv.Changes {
		if c.Op != 'D' {
			changed++
		}
	}
	for _, c := range rv.Changes {
		tag := ""
		if c.Runnable {
			tag = t.Amber(" · agents may run it")
		}
		switch c.Exec {
		case 1:
			tag += t.Amber(" · now executable")
		case -1:
			tag += t.Gray(" · no longer executable")
		}
		p := ui.Printable(c.Path)
		switch c.Op {
		case 'A':
			lines = append(lines, t.Green("  + ")+p+t.Gray("  "+ui.Bytes(len(c.New)))+tag)
		case 'D':
			lines = append(lines, t.Red("  − ")+p+tag)
		default:
			lines = append(lines, t.Amber("  ~ ")+p+t.Gray(diffStat(c.Old, c.New))+tag)
		}
		// Every file that changes is shown, not just named: references
		// are instructions too.
		if c.Op != 'D' && string(c.Old) != string(c.New) {
			lines = append(lines, a.diffLines(c.Old, c.New)...)
		}
	}
	if n := len(rv.Files) - changed; n > 0 {
		lines = append(lines, t.Gray(fmt.Sprintf("  %d more %s unchanged", n, plural(n, "file", "files"))))
	}
	return lines
}

// skillFiles shows every file a skill brings, with its size, flagging
// the ones agents may run, and every text one in full: what isn't shown
// can't be reviewed.
func (a *app) skillFiles(rv *skill.Review) []string {
	t := a.term
	if len(rv.Files) == 0 {
		return []string{"", t.Bold("files") + t.Gray(" none besides SKILL.md")}
	}
	head := fmt.Sprintf(" %d besides SKILL.md", len(rv.Files))
	if n := len(rv.Runnable); n > 0 {
		head += fmt.Sprintf("; agents may run %d (in the sandbox): read %s first", n, plural(n, "it", "them"))
	}
	lines := []string{"", t.Bold("files") + t.Gray(head)}
	for _, f := range rv.Files {
		p, size := ui.Printable(f.Path), t.Gray("  "+ui.Bytes(len(f.Data)))
		l := "  " + p + size
		if slices.Contains(rv.Runnable, f.Path) {
			l = "  " + t.Amber(p) + size + t.Amber(" · agents may run it")
		}
		if f.Exec {
			l += t.Amber(" · executable")
		}
		lines = append(lines, l)
	}
	for _, f := range rv.Files {
		if !utf8.Valid(f.Data) || len(f.Data) == 0 {
			continue // binary: listed above
		}
		lines = append(lines, "", t.Bold(ui.Printable(f.Path)))
		lines = append(lines, a.diffLines(nil, f.Data)...)
	}
	return lines
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func skillAddCmd(a *app) *cobra.Command {
	var description, prompt, promptFile string
	var edit, force bool
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Write a new skill",
		Long: `Add a skill to your library. Give its instructions with --prompt or
--prompt-file, or write them in your editor from a template. Names are
kebab-case, e.g. release-notes.

Given a file or https URL instead of a name, add imports it, as
` + "`ackn4th skills import`" + ` does: a SKILL.md is named for its folder.`,
		Example: `  ackn4th skills add release-notes --description "Writes release notes" --prompt-file notes.md
  ackn4th skills add go-style`,
		Args: upTo(1, "<name>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			lib, err := skillLibrary()
			if err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else if name, err = a.ask(usageError{errors.New("missing the skill's name, e.g. release-notes")}, "skill name (kebab-case)", nil); err != nil {
				return err
			}
			if looksLikeSource(name) {
				// A path or URL, not a name: import it, named from its front
				// matter or its file (a SKILL.md's folder).
				if description != "" || prompt != "" || promptFile != "" {
					return fmt.Errorf("%q is a file or URL, not a skill name: import it with `ackn4th skills import %s`, then edit it", name, ui.ShellArg(name))
				}
				return a.importSkill(cmd, lib, name, importOpts{replace: force})
			}
			sk := skill.Template(name)
			if err := skill.Validate(sk); err != nil {
				return err
			}
			if lib.Has(name) && !force {
				if err := a.confirm(fmt.Errorf("%w: %s", skill.ErrExists, lib.Path(name)), "pass --force to replace it", "replace it?"); err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("description") {
				sk.Description = description
			}
			switch {
			case promptFile != "":
				if sk.Prompt, err = readPromptFile(promptFile); err != nil {
					return err
				}
			case prompt != "":
				sk.Prompt = prompt
			default:
				edit = true
			}
			if edit && !a.interactive() {
				return errors.New("give the skill's instructions with --prompt or --prompt-file")
			}
			before, _ := os.ReadFile(lib.Path(name))
			path, err := lib.Save(sk, true)
			if err != nil {
				return err
			}
			if edit {
				if sk, err = a.editSkill(lib, name, before); err != nil {
					return err
				}
			}
			a.term.Println(a.term.Green("✓ "), "added skill ", a.term.Lime(sk.Name), a.term.Gray(" ("+path+")"))
			a.term.Println(a.term.Gray("  use it with "), a.term.Lime("ackn4th skills attach "+sk.Name+" <role>"))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&description, "description", "", "one `line` on what the skill does and when to use it")
	f.StringVarP(&prompt, "prompt", "p", "", "the skill's instructions, as `text`")
	f.StringVar(&promptFile, "prompt-file", "", "read the instructions from a `file` ('-' for stdin)")
	f.BoolVar(&edit, "edit", false, "open the result in your editor before saving")
	f.BoolVar(&force, "force", false, "replace a skill with the same name (a path or URL is imported instead, which shows it and asks: see skills import)")
	return cmd
}

// editSkill opens a library skill in the editor until it's valid.
func (a *app) editSkill(lib skill.Library, name string, before []byte) (*skill.Skill, error) {
	var sk *skill.Skill
	path := lib.Path(name)
	err := a.editFile(path, before, func(data []byte) error {
		var err error
		sk, err = skill.Parse(data, path)
		if err == nil {
			err = skill.Validate(sk)
		}
		if err == nil && (sk.Name != name || sk.Renamed != "") {
			err = fmt.Errorf("the file must keep name: %s (to rename a skill, add it under the new name and remove this one)", name)
		}
		return err
	})
	return sk, err
}

func skillEditCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "edit <name>",
		Short: "Edit a skill in your editor",
		Long: `Open a skill's file in your editor ($VISUAL or $EDITOR; else nano or vi,
Notepad on Windows). It is checked when you close the editor; if it isn't
valid you can edit it again, or nothing changes. Roles using the skill get
the change from the next time a task starts or resumes.`,
		Args: upTo(1, "<name>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.interactive() {
				return errors.New("skills edit needs a terminal: in scripts, use `skills add <name> --prompt-file <file> --force`, or `skills import <source> --expect <fingerprint> --replace`")
			}
			lib, err := skillLibrary()
			if err != nil {
				return err
			}
			name, err := a.skillArg(args, lib, "edit")
			if err != nil {
				return err
			}
			before, err := os.ReadFile(lib.Path(name))
			if err != nil {
				return err
			}
			sk, err := a.editSkill(lib, name, before)
			if err != nil {
				return err
			}
			if after, _ := os.ReadFile(lib.Path(name)); string(after) == string(before) {
				a.term.Println(a.term.Gray("  no changes"))
				return nil
			}
			a.term.Println(a.term.Green("✓ "), "saved skill ", a.term.Lime(sk.Name), a.term.Gray(" · roles using it get the change from their next task start or resume"))
			return nil
		},
	}
}

func skillRemoveCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Delete a skill from your library, detaching it from your roles",
		Args:  upTo(1, "<name>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			lib, err := skillLibrary()
			if err != nil {
				return err
			}
			// A file too broken to read can still be removed by name.
			name := ""
			if len(args) == 1 && lib.Has(args[0]) {
				name = args[0]
			} else if name, err = a.skillArg(args, lib, "remove"); err != nil {
				return err
			}
			reg, err := a.roles()
			if err != nil {
				return err
			}
			users := skillUsers(reg, name)
			if !yes {
				q := "delete the skill " + name + "?"
				if len(users) > 0 {
					q = fmt.Sprintf("delete the skill %s and detach it from %s?", name, strings.Join(users, ", "))
				}
				if err := a.confirm(nil, "pass --yes to delete "+lib.Path(name), q); err != nil {
					return err
				}
			}
			for _, r := range users {
				if err := a.setRoleSkill(reg, r, name, false); err != nil {
					return err
				}
			}
			if err := lib.Remove(name); err != nil {
				return err
			}
			a.term.Println(a.term.Green("✓ "), "removed skill ", a.term.Lime(name))
			if len(users) > 0 {
				a.term.Println(a.term.Gray("  detached from " + strings.Join(users, ", ")))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "don't ask first")
	return cmd
}

func skillAttachCmd(a *app, attach bool) *cobra.Command {
	var taskRef string
	use, short, long := "attach <skill> <role>... | attach <skill> --task <task>", "Give a role or a task a skill",
		`Give roles a skill from your library: every agent playing one follows the
skill, in every task, until you detach it. It takes effect from the next
time a task starts or resumes.

Attaching to a built-in role saves your copy of it, which overrides the
built-in; `+"`ackn4th roles remove <role>`"+` brings the original back.

With --task, give one task the skill instead: every agent in it follows
the skill, whatever its role, from the task's next resume or follow-up.
A running task keeps the skills it started with, so stop it first. To give
a new task skills, use start-task --skills.`
	if !attach {
		use, short, long = "detach <skill> <role>... | detach <skill> --task <task>", "Take a skill off a role or a task",
			`Take a skill off roles, or with --task off one task. The skill stays in
your library.`
	}
	verb := strings.Fields(use)[0]
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Example: "  ackn4th skills " + verb + " release-notes release_manager\n" +
			"  ackn4th skills " + verb + " go-style backend_dev fullstack_dev\n" +
			"  ackn4th skills " + verb + " owasp-audit --task \"Rate limiting\"",
		Args: func(cmd *cobra.Command, args []string) error {
			if taskRef != "" {
				return cobra.ExactArgs(1)(cmd, args)
			}
			if len(args) < 2 {
				return usageError{fmt.Errorf("name a skill and the roles to %s it, e.g. `ackn4th skills %s release-notes release_manager`, or a task with --task", verb, verb)}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			lib, err := skillLibrary()
			if err != nil {
				return err
			}
			name := args[0]
			if attach {
				if _, err := lib.Get(name); err != nil {
					return err
				}
			}
			if taskRef != "" {
				tk, err := a.store.Find(taskRef)
				if err != nil {
					return err
				}
				return a.setTaskSkill(tk, name, attach)
			}
			reg, err := a.roles()
			if err != nil {
				return err
			}
			for _, r := range args[1:] {
				if err := a.setRoleSkill(reg, r, name, attach); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&taskRef, "task", "", "the `task` (its name or ID) to "+verb+" the skill instead of roles")
	return cmd
}

// setTaskSkill attaches skill name to tk, or detaches it. A running task
// is refused: its runner saves the task as it goes, and its agents keep
// the skills they started with.
func (a *app) setTaskSkill(tk *task.Task, name string, attach bool) error {
	a.store.Reconcile(tk)
	if tk.Status == task.Running {
		return fmt.Errorf("task %s is running, and its agents keep the skills they started with: stop it first (`ackn4th stop-task %s`), or wait for it to finish", tk.Label(), tk.ID)
	}
	if slices.Contains(tk.Skills, name) == attach {
		state := "already has"
		if !attach {
			state = "doesn't have"
		}
		a.term.Println(a.term.Gray("  task " + tk.Label() + " " + state + " the skill " + name))
		return nil
	}
	verb, to := "attached ", " to task "
	if attach {
		tk.Skills = append(tk.Skills, name)
	} else {
		verb, to = "detached ", " from task "
		tk.Skills = slices.DeleteFunc(tk.Skills, func(s string) bool { return s == name })
	}
	if err := a.store.Save(tk); err != nil {
		return err
	}
	when := " · its agents follow it from the task's next resume or follow-up"
	if !attach {
		when = " · from the task's next resume or follow-up"
	}
	if tk.Status == task.Pending {
		when = ""
	}
	a.term.Println(a.term.Green("✓ "), verb, a.term.Lime(name), to, a.term.Lime(tk.Label()), a.term.Gray(when))
	return nil
}

// taskSkills reads --skills: skill names, comma- or space-separated, each
// once and each in the library, except those in had: skills a task already
// names, which a run leaves out with a notice if the library lost them.
func taskSkills(values []string, had ...string) ([]string, error) {
	names := skill.SplitNames(values...)
	if len(names) == 0 {
		return nil, nil
	}
	lib, err := skillLibrary()
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if slices.Contains(had, n) {
			continue
		}
		if _, err := lib.Get(n); err != nil {
			return nil, fmt.Errorf("skills: %w", err)
		}
	}
	return names, nil
}

// setRoleSkill attaches skill name to the role called roleName, or detaches
// it, saving the role as the user's (a copy, for a built-in).
func (a *app) setRoleSkill(reg *role.Registry, roleName, name string, attach bool) error {
	r, err := reg.Get(roleName)
	if err != nil {
		return err
	}
	if strings.Contains(r.Name, "+") {
		return fmt.Errorf("%s is several roles: attach the skill to each one", r.Name)
	}
	if slices.Contains(r.Skills, name) == attach {
		state := "already has"
		if !attach {
			state = "doesn't have"
		}
		a.term.Println(a.term.Gray("  " + r.Name + " " + state + " the skill " + name))
		return nil
	}
	store, err := roleStore()
	if err != nil {
		return err
	}
	c := *r
	if attach {
		c.Skills = append(slices.Clone(r.Skills), name)
	} else {
		c.Skills = slices.DeleteFunc(slices.Clone(r.Skills), func(s string) bool { return s == name })
	}
	b, builtin := role.Builtin(r.Name)
	copied := builtin && !store.Custom(r.Name)
	verb, to := "attached ", " to "
	if !attach {
		verb, to = "detached ", " from "
	}
	// Detaching can leave a copy of a built-in that's the same as it: then
	// it isn't an override any more.
	if builtin && !attach {
		mine, err1 := role.Marshal(&c)
		orig, err2 := role.Marshal(b)
		if err1 == nil && err2 == nil && bytes.Equal(mine, orig) {
			if err := store.Remove(r.Name); err != nil {
				return err
			}
			a.term.Println(a.term.Green("✓ "), verb, a.term.Lime(name), to, a.term.Lime(r.Name), a.term.Gray(" · it's the built-in role again"))
			return nil
		}
	}
	path, err := store.Save(&c, true)
	if err != nil {
		return err
	}
	note := ""
	if copied {
		note = " · saved your copy of the built-in role, which overrides it"
	}
	a.term.Println(a.term.Green("✓ "), verb, a.term.Lime(name), to, a.term.Lime(r.Name), a.term.Gray(" ("+path+")"+note))
	return nil
}
